# Security

## Threat model

The agent runs on a Windows machine, usually a cloud VPS, that we treat as **untrusted**. It is reachable
over RDP, runs third-party desktop software (TikFinity, TikTok LIVE Studio or OBS, a browser), and can be
lost, copied, or taken over. The design limits what a compromise of that machine can cost:

| Asset on the VPS | Where | Protection | Blast radius if stolen |
|---|---|---|---|
| **5Row agent token** (`ttla_…`) | `%APPDATA%\5row_tiktok_live\agent_token.dpapi` | Windows DPAPI, current-user scope. Never in `config.json`, never logged, never returned by the local API (the UI shows only `••••last4`). | Agent API only (see below). Revocable at once from Admin. |
| ElevenLabs API key (optional) | `elevenlabs_api_key.dpapi`, or an `-env-file` | DPAPI (the env file is plain text: protect it with NTFS permissions) | ElevenLabs credits of that account. Rotate it in the ElevenLabs dashboard. |
| TikTok login | inside TikFinity and LIVE Studio | those apps | The TikTok account. Not handled by this agent. |
| Settings | `config.json` | none needed (no secrets) | none |

DPAPI protects the token against someone who copies the disk or the file, and against other Windows
users on the machine. It does **not** protect it against malware or an attacker running *as the same
Windows user*, or as an administrator: they can decrypt it. Plan for that with revocation (below).

### Token scope

The agent token is a bearer token for the **agent API only**, `https://api.5row.online/v1/tiktok/agent/*`:

`POST heartbeat`, `POST events`, `GET leaderboard`, `POST matches`, `GET matches/current`,
`POST matches/{id}/moves`, `POST matches/{id}/end`, `POST matches/{id}/release`.

- It cannot call any admin route (`/v1/admin/*` needs an admin session), cannot read or change user
  accounts, and cannot touch ELO, replays, or rankings. TikTok LIVE matches live only in Redis: no
  match row, no replay, no ELO, no profile effect.
- The server stores only the SHA-256 of the token and shows the token **once** at creation or rotation.
- Calls are rate limited (600/min per client IP, burst 120).
- A **sandbox** agent's matches are marked `test` and are not listed in the public lobby.
- Someone with the token can, until it is revoked: start and play TikTok LIVE matches as that agent
  (shown publicly on 5row.online if the agent is not sandbox), and post interaction events, which change
  that agent's session leaderboard (points are clamped per event by the server).

### Local surface

- The UI/overlay server listens on **loopback only**. The program refuses a non-loopback `-addr`, and
  it answers only loopback `Host` headers (DNS-rebinding guard).
- Every state-changing local call needs the header `X-5row: 1`, which a web page from another origin
  cannot send without a CORS preflight that the agent never allows.
- There is **no password on the local UI**. Any program or user already running on the VPS can drive
  the agent (start/stop, change settings, replace the token). It cannot read the stored token back.
  This is acceptable only because the machine runs nothing else of value.
- Outbound connections: the 5Row API (`apiBaseUrl`), TikFinity on `127.0.0.1` (`tikfinityUrl`), and
  `api.elevenlabs.io` when ElevenLabs is configured. Nothing listens on the network.
- Viewer comment text is never spoken. Usernames are cleaned and filtered (`badWords`) before TTS and
  display.

## If the VPS is lost, or you suspect the token leaked

Do these in order. Steps 1 and 2 take effect immediately.

1. **Revoke the agent token.** In 5Row Admin (`https://5row.online/admin/tiktok`, "TikTok LIVE"), find
   the agent and press **Thu hồi** (Revoke). This calls `POST /v1/admin/tiktok/agents/{id}/revoke`. The
   server sets `revoked_at`, and authentication only accepts agents with no `revoked_at`, so the old
   token fails with 401 from the next request. Revoking also cancels the agent's running match, clears
   its session scores, and queues a `stop` command.
   - **Đổi token** (Rotate, `POST …/{id}/rotate`) issues a new token and kills the old one at once. It also
     **un-revokes** the agent. Use it when you move to a new trusted machine, not as a reaction to theft
     before you have a clean machine. For a lost VPS, prefer Revoke, then create a new agent later.
   - **Dừng phiên** (Stop, `POST …/{id}/stop`) only ends the current match, clears scores, and tells the
     agent to stop. The token **stays valid**. It is not a revocation.
   - The **can match** switch (`PATCH …/{id}` `{"canMatch": false}`) blocks new matches but keeps the
     token valid.
   - If you cannot reach the Admin UI, the master switch in TikTok LIVE settings (`enabled: false`,
     `PUT /v1/admin/tiktok/settings`) stops all agents from starting matches.
2. **Rotate the ElevenLabs key** in the ElevenLabs dashboard, if one was stored on the VPS.
3. **Secure the TikTok account**: change the password and log out other sessions in the TikTok app.
   TikFinity and LIVE Studio hold its login.
4. Change the RDP/Windows password of the VPS user, or destroy the VM.
5. On a new machine, create a new agent in Admin (sandbox first), install the release (check the
   SHA-256), and paste the new token.

Uninstalling the agent (`uninstall.ps1`) or deleting `agent_token.dpapi` does **not** revoke anything on
the server. Always revoke from Admin.

## Release integrity

- Releases are built by GitHub Actions from a tag (`.github/workflows/release.yml`). The workflow uses
  no secrets, only the job's own `GITHUB_TOKEN`, with `contents: write` in the release job alone, and
  actions pinned to commit SHAs.
- The build is reproducible (`./build.sh`: `-trimpath`, empty build id, fixed zip timestamps and order).
  Anyone can rebuild a tag with the Go version from `go.mod` and compare against `checksums.sha256`.
- `install.ps1` refuses to install an exe whose SHA-256 does not match `checksums.sha256`. It needs no
  admin rights, never changes Defender, Firewall, or execution-policy settings, and never downloads or
  runs anything else (with `-WithPiper` it also runs the bundled `python.exe`, see below).
- The optional Piper zip (`--with-piper`) adds third-party code: the Python 3.12.10 embeddable package
  and PyPI wheels (piper-tts, onnxruntime, numpy, protobuf, flatbuffers, packaging, pathvalidate) plus
  the voice model. Each input is pinned by SHA-256 in `tools/piper-lock.txt` and checked at build time
  (wheel files also against their own `RECORD`); the Python package's MD5 matched python.org and its
  GPG signature (Steve Dower, `FC624643487034E5`) was checked when the lock was written. In the zip,
  `piper/files.sha256` lists every file and is itself in `checksums.sha256`. `install.ps1 -WithPiper`
  copies only listed files, checks each copy, downloads nothing and runs no pip. It runs the bundled
  `python.exe` twice: one test sentence and `set_config.py`, which changes only the three `piper*` keys
  of `config.json` (backup `config.json.before-piper`).
- At runtime the agent starts `python.exe -I -X utf8 -m piper_tts` once per new name, as the same user,
  with the name on stdin (never on the command line). `-I` means `PYTHONPATH`, user site-packages and
  the current folder are ignored; the embeddable's `python312._pth` limits imports to the install folder.
  Piper makes no network connections. Anyone who can write to `%LOCALAPPDATA%\5RowLiveAgent\piper\` can
  run code as this user, the same as for the exe.
- The exe is **not code-signed** yet, so Windows SmartScreen may warn. Check the hash instead of
  clicking through blindly.

## Reporting a vulnerability

Please use GitHub's **private vulnerability reporting** ("Security" tab → "Report a vulnerability") for
this repository. Don't open a public issue for security problems, and never paste tokens or keys into an
issue.
