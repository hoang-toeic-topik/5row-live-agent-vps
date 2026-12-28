# 5row-live-agent

Local TikTok LIVE agent for [5Row.online](https://5row.online). It is one Go program
(`5row-live-agent.exe`) that:

- reads viewer events (comments, likes, gifts, shares, follows) from **TikFinity Desktop** through its
  local WebSocket, or from the built-in **Simulator**;
- keeps the join queue and drives temporary matches on the 5Row backend (`/v1/tiktok/agent/*`,
  authenticated with an **agent token**);
- serves the **operator UI** at `http://127.0.0.1:19190/` and the **portrait overlay** at
  `http://127.0.0.1:19190/overlay` (1080×1920), which TikTok LIVE Studio or OBS captures;
- speaks short lines (welcome, thanks, your turn, winner) through one audio queue that plays inside the
  overlay page. It uses ElevenLabs when a key is set, otherwise Windows SAPI.

It is plain Go with one dependency (`github.com/coder/websocket`) and no CGO. The UI is a local web page
served by the program, so there is no WebView/Electron. The program never listens on a network
interface: `-addr` must be a loopback address.

Security model, token scope and what to do if the machine is lost: [SECURITY.md](SECURITY.md).
Hướng dẫn tiếng Việt: [cuối trang](#tiếng-việt-tóm-tắt).

---

## What must run on the VPS

**Is the single exe enough? No.** The exe is the game logic, the overlay web server and the voice. It
does not read TikTok by itself and it does not stream. On the same Windows machine, in the same logged-in
desktop session, you also need:

| # | What | Why (checked against the code) |
|---|---|---|
| 1 | **TikFinity Desktop**, running, signed in to the TikTok account, with its **WebSocket event API** on (default `ws://127.0.0.1:21213/`) | The agent has no TikTok connection of its own. In Real mode it dials `tikfinityUrl` (`internal/tikfinity/client.go`) and reconnects with backoff (1 s up to 30 s) while TikFinity is down. With TikFinity missing, the agent runs but sees no viewers, and the heartbeat reports `tikfinity: down`. |
| 2 | **TikTok LIVE Studio** (or **OBS**, if the account has third-party streaming access / a stream key), signed in | The agent never streams. LIVE Studio/OBS sends the picture and sound to TikTok. |
| 3 | A **browser engine that renders the overlay**: the LIVE Studio/OBS *browser (link) source*, **or** a Chrome/Edge window (`--app=http://127.0.0.1:19190/overlay`) captured as a *window source* | At start the agent **opens the overlay itself** in its own Chrome/Edge app window (`--app=…/overlay --autoplay-policy=no-user-gesture-required`, separate profile in `<configDir>\overlay-browser`), so sound plays **without a click**. Turn it off with `-no-overlay-window` or config `overlayWindow: false`. Separately, unless `-no-browser` is given, it opens the **operator UI** in the default browser. The overlay needs WebGL (three.js 3D players; it falls back to plain name tags without it) and `<audio>`. If your LIVE Studio build has no browser source, use the Chrome/Edge window. |
| 4 | **A Windows audio output device**. On a VPS with no sound card: the *Windows Audio* service running and a virtual device such as **VB-Audio Virtual Cable** | All agent sound (TTS and music) plays **inside the overlay page**. The TTS engines only write files (ElevenLabs mp3, or SAPI `SetOutputToWaveFile`), and the overlay page plays them. A browser with no audio endpoint may not play or deliver sound at all, so the capture has nothing to pick up. Capture the sound **once**: either the browser source's own audio, or the "CABLE Output" device. Never both, or viewers hear everything twice. |
| 5 | An **interactive logon** (an RDP session that stays logged in, or auto-logon) | LIVE Studio, TikFinity and the overlay browser are desktop apps. Programs started over SSH or in session 0 die or have no desktop. That is why the autostart task in `install.ps1` runs *at logon, interactive*. |
| 6 | Outbound HTTPS to `api.5row.online` (and `api.elevenlabs.io` if ElevenLabs is used) | Backend calls (`internal/api`) and TTS (`internal/audio/tts.go`). No inbound port is needed. |
| 7 | A **GPU or working software rendering** for LIVE Studio | Not an agent requirement, but known: TikTok LIVE Studio crashed on a GPU-less cloud VM (only "Microsoft Basic Display Adapter"). Check LIVE Studio on the VPS *before* planning a 24/7 setup there. OBS runs fine with software x264. |

Optional: a webcam. With `camSlot`/`camLive` on (the default), the overlay asks the browser for the
camera in the bottom-right slot. On a VPS without one, the slot stays see-through.

### One-time setup on the Windows VPS (in this order)

1. **Log in interactively** (RDP) as the Windows user who will run the stream. Use this same user for
   every step below: the token is encrypted per user.
2. **Audio**: make sure the *Windows Audio* service (`Audiosrv`) is running and set to Automatic. If
   the VPS has no sound device, install VB-Audio Virtual Cable from its official site and make
   "CABLE Input" the default playback device.
3. **Agent**: download the release zip and `checksums.sha256` from the GitHub Release, then check the zip:
   ```powershell
   (Get-FileHash .\5row-live-agent-<version>-windows-amd64.zip -Algorithm SHA256).Hash
   Get-Content .\checksums.sha256     # the two values must match (case does not matter)
   ```
   Extract the zip. In the extracted folder run:
   ```powershell
   powershell -NoProfile -ExecutionPolicy Bypass -File .\install.ps1 -Autostart -Start
   ```
   This checks the exe hash again, installs to `%LOCALAPPDATA%\5RowLiveAgent`, and adds the logon task.
   `-ExecutionPolicy Bypass` applies to this one PowerShell process only. Windows SmartScreen may warn
   because the exe is not code-signed; the SHA-256 check is what proves the file is the released one.
   For the offline voice that reads viewer names, use the `...-windows-amd64-piper.zip` release instead
   and add `-WithPiper` (see [Piper bundle](#piper-bundle-offline-voice-for-viewer-names)).
4. **Agent token**: in 5Row Admin → **TikTok LIVE**, create an agent. Use *sandbox* first for testing; it
   shows the token **once**. Open `http://127.0.0.1:19190/` on the VPS → **Connection** → paste the
   token → Save → **Test Connection**. In Admin, make sure TikTok LIVE is enabled in settings and the
   agent's "can match" switch is on.
5. **Simulator check** (optional, recommended): **Start Simulator** in the operator UI and watch the
   overlay play a few matches. A sandbox token is needed for the simulator to talk to the real
   backend ("Allow simulator on a remote backend").
6. **TikFinity**: install TikFinity Desktop, sign in with the TikTok account, enter the @handle, and
   enable the **WebSocket / Event API** (port 21213 by default). If your version uses another port,
   put it in the operator UI → Connection → TikFinity WebSocket URL. TikFinity should show "Event API client
   connected" once the agent runs in Real mode.
7. **Overlay + audio in LIVE Studio (or OBS)**:
   - the agent opens the overlay window **"5Row Overlay"** by itself (Chrome, else Edge; 608×1080,
     autoplay allowed, so voice and music start without a click). If it was closed, it reopens within a
     minute, or press **Mở overlay (tự phát tiếng)** in the operator UI;
   - in LIVE Studio add a **window capture** of "5Row Overlay" and use the **desktop / application audio**
     (or "CABLE Output"), **once**;
   - a LIVE Studio/OBS **browser/link source** `http://127.0.0.1:19190/overlay` at 1080×1920 also works,
     but then start the agent with `-no-overlay-window`, or the sound plays twice.
   - Don't keep a second non-preview overlay tab open: each one plays the sound. The operator UI's
     preview (`/overlay?preview=1`) is always silent.
   - If an overlay shows a yellow "Bấm vào đây để bật âm thanh" bar, that browser blocked autoplay
     (a normal tab, not the agent's window). Click it once, or use the agent's overlay window.
8. **Go live**: operator UI → Stop Simulator → Reset Session → **Start Agent (Real)** with the
   production token, then **Go LIVE** in LIVE Studio. Check from a phone: like/share to reach #1 on the
   leaderboard, comment anything when called, then a cell like `H8` to play.
9. **Autostart check**: sign out and back in (or reboot with auto-logon). The agent starts about 30 s
   after logon with `-no-browser`. Open `http://127.0.0.1:19190/` to confirm. TikFinity and LIVE Studio
   have their own autostart settings.

### Upgrade, uninstall

- **Upgrade**: extract the new zip and run `install.ps1` again. It stops the running copy from the
  install folder, replaces the files, and keeps the settings and token in `%APPDATA%\5row_tiktok_live`.
- **Uninstall**:
  `powershell -NoProfile -ExecutionPolicy Bypass -File "$env:LOCALAPPDATA\5RowLiveAgent\uninstall.ps1"`.
  It removes the task or Startup shortcut and the install folder, then **asks** before it deletes the
  data folder (config, encrypted token, TTS cache). `-KeepData` / `-RemoveData` skip the question.
  Uninstalling does **not** revoke the token on the server; see [SECURITY.md](SECURITY.md).

What `install.ps1` does **not** do: it needs no admin rights, it never touches Defender, Firewall,
execution policy, or UAC, and it never downloads anything or runs anything except the agent (and, with
`-WithPiper`, the bundled `python.exe` for one test sentence and the config update). If Task Scheduler
refuses a logon task without admin rights, it falls back to a shortcut in the user's Startup folder.
Options: `-InstallDir`, `-DelaySeconds`, `-ConfigDir`, `-EnvFile` (passed to the agent), `-Start`,
`-WithPiper` (with `-SkipPiperTest`, `-NoPiperConfig`).

### Files on Windows

| Path | Contents |
|---|---|
| `%LOCALAPPDATA%\5RowLiveAgent\` | `5row-live-agent.exe`, `uninstall.ps1`, docs, `checksums.sha256` |
| `%LOCALAPPDATA%\5RowLiveAgent\piper\` | only with `-WithPiper`: Python 3.12 embeddable + piper-tts, the voice, `NOTICE.txt`, `licenses\` |
| `%APPDATA%\5row_tiktok_live\config.json` | settings (no secrets); see `config.example.json` |
| `%APPDATA%\5row_tiktok_live\agent_token.dpapi` | agent token, encrypted with Windows DPAPI (current user) |
| `%APPDATA%\5row_tiktok_live\elevenlabs_api_key.dpapi` | ElevenLabs key if saved in the UI (DPAPI) |
| `%APPDATA%\5row_tiktok_live\tts-cache\`, `audio\` | generated speech, optional sound clips |

The program has no log file. Logs go to the console and to the operator UI's **Log** panel (the last
300 lines). The exe can be renamed or moved: nothing depends on its file name, and the data folder is
always `<UserConfigDir>\5row_tiktok_live` unless you pass `-config-dir`.

---

## Command line

| Flag | Meaning |
|---|---|
| `-addr 127.0.0.1:19190` | UI/overlay address (only loopback addresses are accepted) |
| `-no-browser` | don't open the operator UI in the default browser |
| `-no-overlay-window` | don't open the overlay window (Chrome/Edge app window with sound autoplay; also config `overlayWindow`) |
| `-config-dir DIR` | data dir (default `<UserConfigDir>/5row_tiktok_live`) |
| `-env-file FILE` | dotenv with `ELEVENLABS_API_KEY`, `ELEVENLABS_VOICE_ID`, `ELEVENLABS_MODEL_ID`, `ELEVENLABS_LANGUAGE_CODE` |
| `-fake-backend` | start an in-memory fake backend on `127.0.0.1:19191` and use it (nothing leaves the machine) |
| `-sim` | start simulator mode immediately |
| `-version` | print the version and exit |

Every POST/PUT to the local API needs the header `X-5row: 1`, and only loopback `Host` headers are
answered (DNS-rebinding guard). This stops other web pages in the same browser from driving the agent.

## Build (Ubuntu / any Linux with Go)

```bash
./build.sh            # go vet + go test + Windows exe + Linux binary + release zip + checksums
./build.sh --no-test  # skip vet/test
tools/fetch_piper.sh && ./build.sh --with-piper   # also the Piper zip (see below)
```

Output in `dist/` (git-ignored):

- `5row-live-agent.exe`: Windows amd64 (`CGO_ENABLED=0`, `-trimpath`, `-ldflags "-s -w -buildid= -X main.version=<git describe>"`)
- `5row-live-agent-linux-amd64`: for local development and smoke tests
- `5row-live-agent-<version>-windows-amd64.zip`: exe, `install.ps1`, `uninstall.ps1`,
  `config.example.json`, `README.md`, `SECURITY.md`, the three.js license, and `checksums.sha256` for
  the files inside
- `5row-live-agent-<version>-windows-amd64-piper.zip` (`--with-piper`, about 165 MB): the same plus
  `piper/` and `THIRD-PARTY-piper-NOTICE.txt`
- `checksums.sha256`: SHA-256 of the zip(s) and of the exe

The build is reproducible: the same commit and the same Go version (from `go.mod`) give byte-identical
files. CI checks this by building twice. Releases come from
[`.github/workflows/release.yml`](.github/workflows/release.yml): push a tag `v*` and the workflow
tests, builds, and attaches the zip and `checksums.sha256` to a GitHub Release. It uses no secrets, only
the workflow's own token with `contents: write` in the release job, and actions pinned to commit SHAs.

`config.example.json` is generated from `config.Default()`, and a test keeps them equal. Regenerate it
with `go test ./internal/config -run TestConfigExample -update`.

### Piper bundle (offline voice for viewer names)

Viewer names inside the pre-recorded voice-pack lines are read by
[Piper](https://github.com/OHF-Voice/piper1-gpl) (`piper-tts` 1.9.2, GPL-3.0-or-later) with the voice
`vi_VN-vais1000-medium` (trained on VAIS-1000, CC BY 4.0). It runs on the VPS's CPU, offline, about 1.5 s
and 150 MB RAM per new name (names are cached). The normal zip does not contain it.

- `tools/piper-lock.txt` pins every input: the Python 3.12.10 embeddable package (python.org), the
  win_amd64/cp312 wheels of `piper-tts` and its dependencies (`onnxruntime`, `numpy`, `protobuf`,
  `flatbuffers`, `packaging`, `pathvalidate`; PyPI), the piper sdist (GPL source), and the voice
  (Hugging Face `rhasspy/piper-voices`), each with size, SHA-256 and URL.
  `tools/fetch_piper.sh` downloads missing ones into `PIPER_DIR` (default `../piper-vi`) and checks
  them. None of these files is committed.
- `./build.sh --with-piper` runs `tools/piper_bundle.py`, which checks the lock again, unpacks the
  embeddable Python, adds `Lib\site-packages` + `import site` to `python312._pth`, and unpacks the
  wheels into `Lib\site-packages` the way pip would, checking each file against the wheel's `RECORD`.
  No pip, no internet, no compiler. `piper/files.sha256` lists all files; its hash is in the zip's
  `checksums.sha256`.
- On the VPS: extract the `-piper.zip` and run
  `powershell -NoProfile -ExecutionPolicy Bypass -File .\install.ps1 -WithPiper -Autostart -Start`.
  It copies only the listed files to `%LOCALAPPDATA%\5RowLiveAgent\piper\` and checks every hash, runs
  one test sentence, then sets `piperPath` (`...\piper\python\python.exe`), `piperArgs`
  (`["-I","-X","utf8","-m","piper_tts"]`) and `piperModel` in `config.json`. `-X utf8` makes Python
  read the name on stdin as UTF-8 whatever the Windows code page; `-I` keeps environment variables and
  the current folder out of Python's import path.
- onnxruntime needs the **Microsoft Visual C++ 2015-2022 Redistributable (x64) 14.40 or newer**, which
  Python does not bring. An older runtime is not enough: with 14.29 (common on fresh servers) Piper
  crashes with exit code -1073741819 (0xC0000005). `install.ps1` reads the installed version from the
  registry, warns if it is missing or older than 14.40, and leaves `config.json` alone if the test
  sentence fails. Install the latest one (admin) from <https://aka.ms/vs/17/release/vc_redist.x64.exe>
  and run `install.ps1 -WithPiper` again.
- If Piper is missing or fails, names fall back to the Windows voice, then to a generic clip.
- Licenses: `piper/NOTICE.txt` (also `THIRD-PARTY-piper-NOTICE.txt`), `piper/licenses/`, and the GPL
  source `piper/source/piper_tts-1.9.2.tar.gz` in the zip. The agent exe does not link Piper; it starts
  it as a separate program.

## Development quick start (no backend, no TikTok)

```bash
go test ./...
go run . -fake-backend          # the operator UI opens; click "Start Simulator", then "Run auto scenario"
# overlay: http://127.0.0.1:19190/overlay
curl -s -H 'X-5row: 1' 127.0.0.1:19190/api/status | jq .components
curl -sN 127.0.0.1:19190/overlay/events     # SSE: state / toast / audio / ping
curl -s -XPOST -H 'X-5row: 1' 127.0.0.1:19190/api/sim/start
curl -s -XPOST -H 'X-5row: 1' -d '{"action":"start"}' 127.0.0.1:19190/api/sim/scenario
```

## Modes and controls

- **Simulator** and **Real** can't run at the same time; frames from the inactive source are dropped.
  Simulator sessions are named `sim-…` and real ones `live-…`.
- **Start/Stop Simulator** and **Start/Stop Agent** switch modes. Stopping ends the current match,
  releases it, and clears the queue.
- **Reset Session**: a new session id with an empty queue and leaderboard; ends the match.
- **Emergency Stop**: ends the match, mutes audio (saved), stops all sources, goes idle.
- A heartbeat reply with `command:"stop"` (Admin → Stop session) stops the agent the same way, except
  muting.
- **Test Audio** speaks a test line through the overlay. **Mute** is saved in the config.

## Game flow

- **Rank #1 plays next.** The leaderboard ("Bảng xếp hạng vào trận tiếp theo", overlay state
  `leaderboard`) ranks the viewers who are *present* by the points they earned since they last
  played (likes, shares, gifts, follows, comments; table `points`). TikTok sends no reliable "left"
  event, so a viewer is present while their last interaction is younger than `presenceMinutes`
  (default 5); stale viewers drop off and come back with their points on their next interaction.
- No join command is needed. #1 is called by voice and on the overlay (`invite`) and has
  `inviteSeconds` (default 20) to comment anything; otherwise they are hidden until they comment
  again and the next one is called. `5row` (`!play`, `ss`, …) is optional: it only marks the viewer
  as ready, so they skip that wait. Entering a match spends the points (`boardResetOnPlay`).
- **Winner stays**: a human winner keeps the seat; the #1 challenger moves first.
- With one human ready and AI allowed (locally and by the server), the agent waits `aiWaitSeconds`
  (default 60) for a second human, then starts a labelled match against **5Row AI** and says
  `templates.vsAI`. With nobody at all no game is started (never AI vs AI); `templates.idleInvite`
  plays every `idleInviteEverySec` (default 60).
- Like/share thanks are batched: one on-screen batch (`thanks`) at most every `thanksBatchSec` (5),
  each viewer at most once per `thanksViewerCooldownSec` (30) per kind, one spoken line at most every
  `thanksSpeakCooldownSec` (45, 0 = never). Every `rankPraiseEverySec` (75) the latest climber is
  praised (`templates.rankUp` / `rankUpFirst`, overlay `praise`).
- A comment that is only a cell (`H8`, `h 8`, `K-10`, `111` = A11, `8 10` = H10) from one of the two
  seated players is sent as a move. The backend checks turn and cell. Cells from spectators are never
  sent.
- The agent polls the current match every 700 ms and sends a heartbeat every 5 s with honest component
  states (`tikfinity`, `overlay`, `audio`, `tiktokLive`: `ok` / `down` / `unknown`).
- Events are batched to the backend once a second, idempotently (event id = TikFinity `msgId`, or
  `user:giftId:groupId` for gift streaks), with a capped buffer and retry.

Points are interaction points only, never money: `points.like` per like, `giftPerDia` per diamond,
`share`, `follow`, `comment`, `join`. The backend clamps them per event and owns the leaderboard.

## Audio / TTS

- One priority queue with no overlap: the next clip starts only after the overlay reports `ended`, or
  after a safety timeout (15 s, longer for long lines: about 5 s + 1 s per 8 characters, max 90 s). There is a gap between clips, per-key cooldowns (welcome, thanks per
  user, queue), a size limit, and lines older than `audioMaxAgeSec` are dropped, so expired audio is
  never replayed.
- Usernames are cleaned before they are spoken: separators become spaces, length is capped, and any
  name matching the `badWords` list is spoken as "bạn" and shown as `***`. Viewer comment text is never
  spoken.
- Static clips: put files in `audioDir` (default `<config dir>/audio`) and map events in
  `audioClips` (`start`, `move`, `gift`, `win`). Missing files are skipped silently.
- TTS provider order (`tts: auto`):
  1. **ElevenLabs**. The key comes from env `ELEVENLABS_API_KEY` (or `-env-file`) or from the key saved
     in the UI (DPAPI on Windows). Voice comes from `ELEVENLABS_VOICE_ID` or the `voice` setting, and
     model from `ELEVENLABS_MODEL_ID`. Generated mp3s are cached on disk in `<config dir>/tts-cache` by
     a hash of text, voice, and rate, so repeated lines cost nothing.
  2. **System**: Windows SAPI through PowerShell `System.Speech` (the text is passed on stdin), or
     `espeak-ng`/`espeak -v vi` on Linux. These write WAV files into the same cache.
  3. **Log only** when nothing else is available.

  Every engine produces a file that the overlay plays, so the "capture once" rule still holds.
- Optional per-side ElevenLabs voices: `voiceX` (X is drawn as the girl) and `voiceO` (O, the boy) are
  used for the "your turn" and "winner" lines of that side; empty means `voice`. Everything else
  (welcome, thanks, match start, promo, draw) uses `voice`. SAPI/espeak ignore them (one vi voice).

## Voice pack (ElevenLabs once, Piper for names)

All fixed lines are generated with ElevenLabs **once**, in two voices: `nu` (female, lines about X)
and `nam` (male, lines about O; neutral lines alternate). During a LIVE the agent does not call
ElevenLabs for them. The catalog is `voicepack/lines.json`, and `SOUND.md` / `voicepack/LINES.md` are
readable versions of it.

- Generate: `python3 tools/gen_voicepack.py --dry-run` prints the character count and a cost estimate
  without calling the API. Without `--dry-run` it generates only the missing clips (resume, so it never
  pays twice), normalises them to −16 LUFS with ffmpeg, and writes `voicepack/pack/manifest.json` with a
  sha256 per file. It reads only `ELEVENLABS_API_KEY`, `ELEVENLABS_VOICE_ID_NAM`,
  `ELEVENLABS_VOICE_ID_NU` and `ELEVENLABS_MODEL_ID`, from the env file given as its argument (default
  `../.env.elevenlabs`), and never prints them or the voice ids. `--limit 5` tries a few clips first;
  `--jobs 2` (default) sends two requests at a time.
- The generated pack (`voicepack/pack/`: 258 mp3s, about 6 MB, generated with eleven_v3, 5405 characters)
  is committed and **embedded in the exe** (package `voicepack`), so the release ships nothing extra.
  The raw API audio is kept in the git-ignored `voicepack/.raw/`. To try a new pack without
  rebuilding, run `python3 tools/gen_voicepack.py --install <audioDir>`: a pack in
  `<audioDir>/voicepack/` overrides the embedded one (restart the agent afterwards).
- At runtime the agent checks the sha256 of every clip and skips lines whose file is missing or
  different. For each event it picks a random variant, never the one it just used, and sends the
  overlay one cue with a list of URLs (`/media/vp/<voice>/<file>`), which the overlay
  plays back to back. Cells such as `H8` are built from `letter.H` + `num.8` clips. If the pack has
  no usable line, it falls back to the TTS templates above.
- `{name}` is read by **Piper**, a small offline TTS. Set `piperPath` / `piperModel`, or put
  `piper.exe` and a `vi_VN-*.onnx` (with its `.onnx.json`) into `<audioDir>/piper/`. For
  piper1-gpl, set `piperPath` to `python.exe` and `piperArgs` to `["-I","-X","utf8","-m","piper_tts"]` (the release bundle's `piper/python/python.exe` is found automatically next to the exe or in `<audioDir>/piper`).
  `piperSpeakerNam` / `piperSpeakerNu` select speakers in a multi-speaker model. Fallbacks, in order:
  Windows SAPI, then the pack's "bạn mới" clip. Names are cleaned first: no emoji, symbols or URLs,
  light leetspeak handling, at most 20 characters. Names that are offensive or can't be pronounced
  use "bạn mới". Name WAVs are cached in `tts-cache`.
- `voicepack: false` turns the pack off. `POST /api/audio/line {"situation":"win","side":"x"}` plays
  one situation with sample names, for testing.

## Background music

- The audio overlay plays a quiet loop under the voice: `music` (on/off, also the **Nhạc nền** button),
  `musicVolume` (0–100, default 40), `musicDuck` (volume while a line plays, % of `musicVolume`,
  default 25). **Mute** and **Emergency Stop** silence the music too. Changes apply live.
- The built-in `web/assets/nhac-nen.mp3` (4:29, stereo 44.1 kHz, turned down to about −26 LUFS so it stays
  under the voice) is the "no copyright" background track supplied by the channel owner; see
  `web/assets/MUSIC-LICENSE.txt`. `tools/gen_bgm.py` can still synthesise the CC0 đàn tranh loop
  (`python3 tools/gen_bgm.py web/assets/dan-tranh-loop.mp3`) as an alternative.
- To use your own **licensed** track, copy it into `audioDir` and set `musicFile` to its file name.
  Missing files fall back to the built-in loop. Don't commit third-party music to this repo.

## Config

The settings file is `<UserConfigDir>/5row_tiktok_live/config.json`
(`%AppData%\5row_tiktok_live\config.json` on Windows). It holds API URL, TikFinity URL, points,
templates (`{username}`, `{gift}`, `{pos}`, `{x}`, `{o}`), turn-seconds display fallback, cooldowns,
queue limit, AI wait, audio dir/clips, TTS mode, voice, volume, rate, mute, and bad words. It contains no
secrets. Secrets are kept separately: `agent_token.dpapi` and `elevenlabs_api_key.dpapi` on Windows.
On Linux/macOS they are 0600 plain files named `*.secret`. **TODO**: use libsecret/Keychain there;
Linux is for development only.

## Code layout

```
main.go                    flags, fake backend, HTTP server, browser launch
internal/app               wiring, controller (queue → matches → moves → release), heartbeat, events, local API
internal/tikfinity         frame parsing, gift streaks, dedup, WS client with backoff
internal/sim               TikFinity-shaped frame generator + auto scenario
internal/game              cell parsing, join keywords, point rules, queue
internal/api               backend client (contract v1)
internal/audio             priority queue, filters, ElevenLabs / SAPI / espeak
internal/overlay           SSE hub, overlay client health
internal/secret            DPAPI (Windows) / 0600 file (others, development only)
internal/fakebackend       in-memory backend for tests and -fake-backend
web/                       index.html (operator UI), overlay.html (1080×1920), assets/
scripts/                   install.ps1, uninstall.ps1 (shipped in the release zip)
```

`go test ./...` covers TikFinity parsing, gift streaks and dedup, the queue, cell parsing, point rules,
audio priority, cooldown, mute and stale drop, `config.example.json`, and a full simulator pipeline
against the fake backend (`internal/app/pipeline_test.go`).

---

## Tiếng Việt (tóm tắt)

**Chỉ 1 file exe có đủ không? Không.** `5row-live-agent.exe` chỉ lo luật chơi, overlay và giọng đọc.
Trên cùng máy Windows, trong cùng phiên đăng nhập (RDP), còn phải có:

1. **TikFinity Desktop** đang chạy, đã đăng nhập tài khoản TikTok, đã bật **WebSocket/Event API**
   (cổng 21213). Agent không tự đọc được TikTok.
2. **TikTok LIVE Studio** (hoặc OBS nếu tài khoản có quyền stream bằng phần mềm) để phát live. Agent
   không tự phát.
3. **Một trình duyệt hiển thị overlay**: nguồn *trình duyệt/link* của LIVE Studio/OBS, hoặc cửa sổ
   Chrome/Edge. Khi chạy, agent **tự mở overlay** trong cửa sổ riêng "5Row Overlay" (Chrome, không có
   thì Edge, profile riêng) với `--autoplay-policy=no-user-gesture-required`, nên **tự phát tiếng, không
   cần bấm**. Trong LIVE Studio chọn **chụp cửa sổ** "5Row Overlay" và lấy tiếng desktop/ứng dụng.
   Lỡ đóng thì agent tự mở lại sau tối đa 1 phút, hoặc bấm **Mở overlay (tự phát tiếng)**. Tắt bằng
   `-no-overlay-window` (khi dùng nguồn trình duyệt/link của LIVE Studio, để tránh phát tiếng 2 lần).
4. **Thiết bị âm thanh**: dịch vụ *Windows Audio* phải chạy; VPS không có card âm thanh thì cài
   **VB-Cable**. Toàn bộ tiếng (giọng đọc + nhạc) phát **trong trang overlay**. Chỉ thu tiếng **một lần**
   (hoặc tiếng của nguồn trình duyệt, hoặc "CABLE Output"), nếu không người xem sẽ nghe hai lần.
5. **Phiên đăng nhập desktop thật** (RDP vẫn đăng nhập hoặc auto-logon). Chạy qua SSH sẽ bị tắt.
6. Mạng ra ngoài tới `api.5row.online` (và `api.elevenlabs.io` nếu dùng ElevenLabs).
7. LIVE Studio cần GPU: trên VM đám mây không có GPU nó từng bị crash, nên phải thử trước.

**Cài đặt lần đầu (theo thứ tự):** đăng nhập RDP → bật Windows Audio / cài VB-Cable → tải zip và
`checksums.sha256`, so mã SHA-256 → giải nén, chạy
`powershell -NoProfile -ExecutionPolicy Bypass -File .\install.ps1 -Autostart -Start` → tạo token trong
5Row Admin → TikTok LIVE, dán vào `http://127.0.0.1:19190/` mục **Connection** → thử Simulator → cài và
đăng nhập TikFinity, bật Event API → thêm overlay 1080×1920 vào LIVE Studio, thu tiếng một lần → **Start
Agent (Real)** → **Go LIVE** → đăng xuất/đăng nhập lại để kiểm tra tự khởi động.

**Giọng đọc tên người xem (Piper, offline):** dùng bản `...-windows-amd64-piper.zip` và thêm
`-WithPiper` khi chạy `install.ps1`. Script tự kiểm tra SHA-256 từng file, đọc thử một câu rồi ghi
`piperPath` / `piperArgs` / `piperModel` vào `config.json`. Cần *Microsoft Visual C++ Redistributable x64*
bản **14.40 trở lên** (bản 14.29 cũ làm Piper crash, exit -1073741819). Nếu script báo thiếu hoặc cũ, cài
bản mới từ <https://aka.ms/vs/17/release/vc_redist.x64.exe> (cần quyền admin) rồi chạy lại. Không cần internet.

**Gỡ cài đặt:** chạy `uninstall.ps1` trong `%LOCALAPPDATA%\5RowLiveAgent`. Script hỏi trước khi xóa
thư mục dữ liệu (cấu hình, token đã mã hóa). **Mất VPS hoặc nghi lộ token:** vào 5Row Admin → TikTok
LIVE → **Thu hồi** agent đó (xem [SECURITY.md](SECURITY.md)).
