#!/usr/bin/env python3
"""Generate the 5Row LIVE voice pack (fixed lines) with ElevenLabs.

Every line in voicepack/lines.json is a template such as
"Chào {name}! Comment 5row để vào chơi nha." The fixed text between the
placeholders becomes one ElevenLabs clip each ("Chào", "Comment 5row để vào
chơi nha."); the agent plays the clips back-to-back with the dynamic parts:
{name}/{x}/{o}/{names} are read by a tiny offline TTS (Piper) at runtime and
{cell} ("H8") is assembled from the pre-generated letter.* and num.* clips.

Secrets: the ONLY values read from the env file are ELEVENLABS_API_KEY,
ELEVENLABS_VOICE_ID_NAM, ELEVENLABS_VOICE_ID_NU and ELEVENLABS_MODEL_ID.
They are never printed or written anywhere.

  python3 tools/gen_voicepack.py --dry-run          # char count + cost, no API call
  python3 tools/gen_voicepack.py                    # generate missing clips (resume)
  python3 tools/gen_voicepack.py --write-md         # rewrite voicepack/LINES.md + SOUND.md
  python3 tools/gen_voicepack.py --install DIR      # copy pack to DIR/voicepack/

Output: voicepack/pack/<voice>/<id>[.<k>].mp3 (loudness-normalised to -16 LUFS
with ffmpeg) and voicepack/pack/manifest.json (sha256 per file). voicepack/pack
is committed and embedded in the exe (package voicepack); the untouched API
audio is kept in the git-ignored voicepack/.raw/ so re-normalising never pays.
"""
import argparse
import hashlib
import json
import os
import re
import shutil
import subprocess
import sys
import threading
import concurrent.futures
import time
import urllib.error
import urllib.request

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
VP = os.path.join(ROOT, "voicepack")
DEFAULT_ENV = os.environ.get("ELEVENLABS_ENV_FILE", ".env.elevenlabs")
KEYS = ("ELEVENLABS_API_KEY", "ELEVENLABS_VOICE_ID_NAM", "ELEVENLABS_VOICE_ID_NU", "ELEVENLABS_MODEL_ID")
VOICES = ("nam", "nu")
DEFAULT_MODEL = "eleven_multilingual_v2"
LUFS = -16.0

SLOT = re.compile(r"\{(name|names|x|o|cell)\}")
WORD = re.compile(r"\w", re.UNICODE)
BRAND = re.compile(r"(?i)\b5\s?row(\.online)?\b")
LEAD_PUNCT = " ,.;:!?-–—"
SLOT_VI = {"name": "[tên]", "names": "[các tên]", "x": "[tên X]", "o": "[tên O]", "cell": "[ô cờ]"}
SIT_VI = {
    "welcome": "Chào người mới vào live", "promo": "Nhắc chơi / quảng bá (định kỳ)", "queued": "Đã vào hàng chờ",
    "next_up": "Hạng 1 vào ván tiếp theo", "match_start": "Trận mới", "vs_ai": "Đấu với máy (chỉ khi chờ 60 giây không có người thứ hai)",
    "champion_stays": "Người thắng giữ ghế", "your_turn": "Tới lượt (X = giọng nữ, O = giọng nam)",
    "move_played": "Vừa đánh (đọc ô cờ)", "invalid_move": "Tọa độ sai", "cell_taken": "Ô đã có quân",
    "not_your_turn": "Chưa tới lượt", "timeout_warn": "Sắp hết giờ", "timeout_loss": "Thua vì hết giờ",
    "win": "Thắng", "lose": "Thua (động viên)", "draw": "Hòa", "thanks_like": "Cảm ơn thả tim (gộp nhiều tên)",
    "thanks_share": "Cảm ơn chia sẻ (gộp nhiều tên)", "thanks_gift": "Cảm ơn tặng quà", "follow": "Cảm ơn follow",
    "rank_up": "Khen tăng hạng", "rank_top": "Vừa lên hạng 1", "waiting": "Bàn trống — mời khách vào chơi (khi không có ai đánh)",
    "game_cancelled": "Ván bị hủy", "goodbye": "Nghỉ / tạm biệt", "coord_letter": "Chữ cột A–O (cả 2 giọng)",
    "coord_number": "Số hàng 1–19 (cả 2 giọng)", "name_generic": "Thay cho tên không đọc được (cả 2 giọng)",
    "name_ai": "Tên máy (cả 2 giọng)", "join": "Nối danh sách tên (cả 2 giọng)",
}


def pronounce(text):
    """Same rewrite as audio.Pronounce in the agent: the brand read in English."""
    return BRAND.sub(lambda m: "five row chấm online" if m.group(1) else "five row", text)


def split(text):
    """Template -> [("clip", fragment) | ("slot", name)]. Fragments without a
    word (",", "!") are dropped; leading punctuation is trimmed."""
    out, pos = [], 0
    for m in SLOT.finditer(text):
        frag = text[pos:m.start()].strip().lstrip(LEAD_PUNCT).strip()
        if WORD.search(frag):
            out.append(("clip", frag))
        out.append(("slot", m.group(1)))
        pos = m.end()
    tail = text[pos:].strip().lstrip(LEAD_PUNCT).strip()
    if WORD.search(tail):
        out.append(("clip", tail))
    return out


def load_lines(path):
    with open(path, encoding="utf-8") as f:
        lines = json.load(f)
    seen = set()
    for ln in lines:
        for k in ("id", "situation", "voice", "text"):
            if not ln.get(k):
                sys.exit(f"lines.json: entry without {k}: {ln}")
        if ln["voice"] not in VOICES:
            sys.exit(f"lines.json: {ln['id']}: voice must be nam|nu")
        key = (ln["voice"], ln["id"])
        if key in seen:
            sys.exit(f"lines.json: duplicate {key}")
        seen.add(key)
        if "say" in ln and SLOT.findall(ln["say"]) != SLOT.findall(ln["text"]):
            sys.exit(f"lines.json: {ln['id']}: 'say' must have the same placeholders as 'text'")
    return lines


def plan(lines):
    """Per line: the sequence with clip file names and the exact text sent."""
    out = []
    for ln in lines:
        disp = [t for kind, t in split(ln["text"]) if kind == "clip"]
        spoken = split(ln.get("say") or ln["text"])
        n = sum(1 for k, _ in spoken if k == "clip")
        seq, k = [], 0
        for kind, val in spoken:
            if kind == "slot":
                seq.append({"slot": val})
                continue
            k += 1
            name = f"{ln['id']}.mp3" if n == 1 else f"{ln['id']}.{k}.mp3"
            seq.append({"file": f"{ln['voice']}/{name}", "text": disp[k - 1] if k - 1 < len(disp) else val,
                        "say": pronounce(val)})
        out.append({**ln, "seq": seq})
    return out


def clips(planned):
    for ln in planned:
        for s in ln["seq"]:
            if "file" in s:
                yield ln, s


def read_env(path):
    """Read only the four ElevenLabs variables from a KEY=VALUE file."""
    vals = {}
    if not os.path.isfile(path):
        return vals
    with open(path, encoding="utf-8") as f:
        for raw in f:
            line = raw.strip()
            if not line or line.startswith("#") or "=" not in line:
                continue
            if line.startswith("export "):
                line = line[7:].lstrip()
            k, v = line.split("=", 1)
            k, v = k.strip(), v.strip()
            if k not in KEYS:
                continue
            if len(v) >= 2 and v[0] == v[-1] and v[0] in "\"'":
                v = v[1:-1]
            elif " #" in v:
                v = v.split(" #", 1)[0].rstrip()
            vals[k] = v
    return vals


def credits_per_char(model):
    m = (model or DEFAULT_MODEL).lower()
    return 0.5 if ("flash" in m or "turbo" in m) else 1.0


def sha256(path):
    h = hashlib.sha256()
    with open(path, "rb") as f:
        for b in iter(lambda: f.read(1 << 16), b""):
            h.update(b)
    return h.hexdigest()


def done(out_dir, rel):
    p = os.path.join(out_dir, rel)
    return os.path.isfile(p) and os.path.getsize(p) > 0


# --- ElevenLabs ---------------------------------------------------------------

class Fatal(Exception):
    pass


def synth(env, voice, text, args):
    voice_id = env["ELEVENLABS_VOICE_ID_NAM" if voice == "nam" else "ELEVENLABS_VOICE_ID_NU"]
    model = env.get("ELEVENLABS_MODEL_ID") or DEFAULT_MODEL
    body = {"text": text, "model_id": model,
            "voice_settings": {"stability": args.stability, "similarity_boost": args.similarity,
                               "style": args.style, "use_speaker_boost": True, "speed": args.speed}}
    if "v3" in model:
        # eleven_v3 takes stability 0.0 (creative) / 0.5 (natural) / 1.0 (robust) only
        st = min((0.0, 0.5, 1.0), key=lambda v: abs(v - args.stability))
        body["voice_settings"] = {"stability": st}
    if "flash" in model or "turbo" in model:
        body["language_code"] = "vi"
    req = urllib.request.Request(
        f"https://api.elevenlabs.io/v1/text-to-speech/{voice_id}?output_format=mp3_44100_128",
        data=json.dumps(body).encode(), method="POST",
        headers={"xi-api-key": env["ELEVENLABS_API_KEY"], "Content-Type": "application/json", "Accept": "audio/mpeg"})
    for attempt in range(5):
        try:
            with urllib.request.urlopen(req, timeout=60) as r:
                data = r.read()
                if len(data) < 500:
                    raise Fatal("ElevenLabs returned an empty/short audio file")
                return data
        except urllib.error.HTTPError as e:
            msg = e.read(300).decode("utf-8", "replace")
            for secret in (voice_id, env["ELEVENLABS_API_KEY"]):  # never echo ids/keys
                if secret:
                    msg = msg.replace(secret, "<redacted>")
            if e.code in (429, 500, 502, 503, 504) and attempt < 4:
                time.sleep(2 * (attempt + 1) ** 2)
                continue
            # 401 bad key, 402/quota, 422 bad voice/model: stop, never retry blindly
            raise Fatal(f"ElevenLabs HTTP {e.code}: {msg}")
        except urllib.error.URLError as e:
            if attempt < 4:
                time.sleep(3)
                continue
            raise Fatal(f"network: {e.reason}")
    raise Fatal("ElevenLabs: too many retries")


def normalise(src, dst):
    """Trim edge silence and normalise to -16 LUFS (two-pass loudnorm)."""
    trim = ("silenceremove=start_periods=1:start_threshold=-45dB:start_silence=0.03,areverse,"
            "silenceremove=start_periods=1:start_threshold=-45dB:start_silence=0.06,areverse")
    ln = f"loudnorm=I={LUFS}:TP=-1.5:LRA=11"
    flt = f"{trim},{ln}"
    try:
        p = subprocess.run(["ffmpeg", "-hide_banner", "-nostats", "-i", src, "-af", f"{trim},{ln}:print_format=json",
                            "-f", "null", "-"], capture_output=True, text=True, timeout=60)
        j = json.loads(p.stderr[p.stderr.rindex("{"):p.stderr.rindex("}") + 1])
        if all(j.get(k) not in (None, "-inf", "inf") for k in ("input_i", "input_tp", "input_lra", "input_thresh")):
            flt = (f"{trim},{ln}:measured_I={j['input_i']}:measured_TP={j['input_tp']}:measured_LRA={j['input_lra']}"
                   f":measured_thresh={j['input_thresh']}:offset={j['target_offset']}:linear=true")
    except (ValueError, KeyError, subprocess.SubprocessError):
        pass  # very short clip: single-pass loudnorm
    tmp = dst + ".tmp.mp3"
    subprocess.run(["ffmpeg", "-hide_banner", "-loglevel", "error", "-y", "-i", src, "-af", flt + ",apad=pad_dur=0.05",
                    "-ar", "44100", "-ac", "1", "-b:a", "128k", tmp], check=True, timeout=120)
    os.replace(tmp, dst)


# --- outputs --------------------------------------------------------------------

def write_manifest(planned, out_dir, path, model):
    lines, skipped = [], 0
    for ln in planned:
        seq, ok = [], True
        for s in ln["seq"]:
            if "slot" in s:
                seq.append({"slot": s["slot"]})
                continue
            if not done(out_dir, s["file"]):
                ok = False
                break
            seq.append({"file": s["file"], "text": s["text"], "sha256": sha256(os.path.join(out_dir, s["file"]))})
        if ok:
            lines.append({"id": ln["id"], "situation": ln["situation"], "voice": ln["voice"], "text": ln["text"], "seq": seq})
        else:
            skipped += 1
    m = {"version": 1, "model": model, "lufs": LUFS, "generated": time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime()),
         "lines": lines}
    with open(path + ".tmp", "w", encoding="utf-8") as f:
        json.dump(m, f, ensure_ascii=False, indent=1)
    os.replace(path + ".tmp", path)
    return len(lines), skipped


def count(planned, out_dir):
    st = {v: {"clips": 0, "chars": 0, "todo_clips": 0, "todo_chars": 0, "lines": 0} for v in VOICES}
    for ln in planned:
        st[ln["voice"]]["lines"] += 1
    for ln, s in clips(planned):
        c = len(s["say"])
        v = st[ln["voice"]]
        v["clips"] += 1
        v["chars"] += c
        if not done(out_dir, s["file"]):
            v["todo_clips"] += 1
            v["todo_chars"] += c
    return st


def write_md(planned, st, path, model):
    """The readable catalog (Vietnamese), for review before generating."""
    order, groups = [], {}
    for ln in planned:
        if ln["situation"] not in groups:
            order.append(ln["situation"])
            groups[ln["situation"]] = []
        groups[ln["situation"]].append(ln)
    total = st["nam"]["chars"] + st["nu"]["chars"]
    cr = total * credits_per_char(model)
    o = ["# 5Row LIVE — danh sách câu thoại (voice pack)", "",
         "Tạo tự động từ `voicepack/lines.json` bằng `python3 tools/gen_voicepack.py --write-md` — sửa câu trong file JSON, không sửa file này.", "",
         "- **Giọng**: `nu` = giọng nữ ElevenLabs, `nam` = giọng nam ElevenLabs. Câu nói về người cầm **X** dùng giọng nữ,",
         "  người cầm **O** dùng giọng nam; câu chung chia đều hai giọng.",
         "- **Phần cố định** (trong “ngoặc kép”) = clip ElevenLabs tạo sẵn **một lần duy nhất** rồi dùng mãi; lúc live",
         "  KHÔNG gọi ElevenLabs nữa (không phát sinh chi phí). Tên người xem KHÔNG dùng ElevenLabs.",
         "- **Luật vào trận**: ai xếp **hạng 1** (điểm từ thả tim / chia sẻ / quà / follow) được đánh ván tiếp theo;",
         "  trong lượt của mình thì comment tọa độ (vd. H8) để đánh.",
         "- **Phần động**: `[tên]` `[tên X]` `[tên O]` `[các tên]` = tên người xem, đọc bằng TTS offline nhỏ chạy trên máy (Piper, miễn phí) lúc live;",
         "  tên không đọc được / tục → clip “bạn mới”. `[ô cờ]` (vd. H8) = ghép clip chữ (A–O) + clip số (1–19) tạo sẵn.",
         "- Mỗi tình huống có nhiều biến thể, chọn ngẫu nhiên và không lặp lại câu vừa nói.",
         "- Chữ “5row” được gửi cho ElevenLabs là “five row”, “5row.online” là “five row chấm online”.", "",
         "## Tổng số ký tự (ElevenLabs tính tiền theo ký tự)", "",
         "| giọng | số câu | số clip | ký tự |", "|---|---:|---:|---:|"]
    for v in VOICES:
        o.append(f"| {v} | {st[v]['lines']} | {st[v]['clips']} | {st[v]['chars']} |")
    o += [f"| **tổng** | {st['nam']['lines'] + st['nu']['lines']} | {st['nam']['clips'] + st['nu']['clips']} | **{total}** |", "",
          f"Ước tính: model `{model}` = {credits_per_char(model):g} credit/ký tự → **~{cr:.0f} credits** cho cả bộ "
          f"(~${cr / 1000 * 0.30:.2f} nếu tính $0.30/1k credits; nằm gọn trong gói Starter 30k credits/tháng). "
          "Model `eleven_flash_v2_5` / `eleven_turbo_v2_5` chỉ tốn 0.5 credit/ký tự. Tạo lại từng câu sẽ tốn thêm.", ""]
    for sit in order:
        rows = groups[sit]
        o += [f"## {SIT_VI.get(sit, sit)} — `{sit}` ({len(rows)})", "", "| id | giọng | câu | ghép khi phát |", "|---|---|---|---|"]
        for ln in rows:
            said = " + ".join(SLOT_VI[s["slot"]] if "slot" in s else f"“{s['say']}”" for s in ln["seq"])
            o.append(f"| {ln['id']} | {ln['voice']} | {ln['text'].replace('|', '/')} | {said.replace('|', '/')} |")
        o.append("")
    with open(path, "w", encoding="utf-8") as f:
        f.write("\n".join(o))


def install(out_dir, manifest, dest):
    tgt = os.path.join(dest, "voicepack")
    with open(manifest, encoding="utf-8") as f:
        m = json.load(f)
    n = 0
    for ln in m["lines"]:
        for s in ln["seq"]:
            if "file" in s:
                os.makedirs(os.path.join(tgt, os.path.dirname(s["file"])), exist_ok=True)
                shutil.copy2(os.path.join(out_dir, s["file"]), os.path.join(tgt, s["file"]))
                n += 1
    shutil.copy2(manifest, os.path.join(tgt, "manifest.json"))
    print(f"installed {len(m['lines'])} lines / {n} files into {tgt}")


def main():
    ap = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    ap.add_argument("env", nargs="?", default=DEFAULT_ENV, help=f"env file (default {DEFAULT_ENV})")
    ap.add_argument("--lines", default=os.path.join(VP, "lines.json"))
    ap.add_argument("--out", default=os.path.join(VP, "pack"), help="normalised clips (embedded in the exe)")
    ap.add_argument("--raw", default=os.path.join(VP, ".raw"), help="untouched API audio (resume, git-ignored)")
    ap.add_argument("--manifest", default=os.path.join(VP, "pack", "manifest.json"))
    ap.add_argument("--dry-run", action="store_true", help="count characters and estimate cost; no API call")
    ap.add_argument("--write-md", action="store_true", help="rewrite voicepack/LINES.md and SOUND.md, then exit")
    ap.add_argument("--install", metavar="AUDIO_DIR", help="copy manifest + clips into AUDIO_DIR/voicepack and exit")
    ap.add_argument("--voice", choices=VOICES, help="only this voice")
    ap.add_argument("--limit", type=int, default=0, help="generate at most N clips this run (try a few first)")
    ap.add_argument("--jobs", type=int, default=2, help="parallel API requests (1-2)")
    ap.add_argument("--usd-per-1k", type=float, default=0.30, help="price per 1000 credits for the estimate")
    ap.add_argument("--stability", type=float, default=0.45)
    ap.add_argument("--similarity", type=float, default=0.8)
    ap.add_argument("--style", type=float, default=0.25)
    ap.add_argument("--speed", type=float, default=1.0)
    args = ap.parse_args()

    planned = plan(load_lines(args.lines))
    if args.install:
        install(args.out, args.manifest, args.install)
        return
    st = count(planned, args.out)
    if args.write_md:
        for p in (os.path.join(VP, "LINES.md"), os.path.join(ROOT, "SOUND.md")):
            write_md(planned, st, p, DEFAULT_MODEL)
        print("wrote voicepack/LINES.md and SOUND.md")
        return

    env = read_env(args.env)
    model = env.get("ELEVENLABS_MODEL_ID") or DEFAULT_MODEL
    if args.dry_run:
        cpc = credits_per_char(model)
        print(f"env file: {args.env} ({'found' if os.path.isfile(args.env) else 'MISSING'})")
        for k in KEYS:  # presence only, never the value
            print(f"  {k}: {'set' if env.get(k) else 'missing'}")
        print(f"model: {model if env.get('ELEVENLABS_MODEL_ID') else DEFAULT_MODEL + ' (default)'} -> {cpc:g} credit/char")
        print(f"ffmpeg: {'ok' if shutil.which('ffmpeg') else 'MISSING (needed for -16 LUFS)'}")
        tot = {"clips": 0, "chars": 0, "todo_clips": 0, "todo_chars": 0}
        for v in VOICES:
            if args.voice and v != args.voice:
                continue
            s = st[v]
            print(f"voice {v:3}: {s['lines']} lines, {s['clips']} clips, {s['chars']} chars; to generate: {s['todo_clips']} clips, {s['todo_chars']} chars")
            for k in tot:
                tot[k] += s[k]
        cr = tot["todo_chars"] * cpc
        print(f"total: {tot['clips']} clips, {tot['chars']} chars; to generate now: {tot['todo_clips']} clips, {tot['todo_chars']} chars = {cr:.0f} credits")
        print(f"estimate: ~${cr / 1000 * args.usd_per_1k:.2f} at ${args.usd_per_1k}/1k credits "
              f"(fits a {'Free 10k' if cr <= 10000 else 'Starter 30k' if cr <= 30000 else 'Creator 100k'} monthly quota; "
              "check your plan's current price). Re-takes of single clips cost extra.")
        return

    missing = [k for k in KEYS[:3] if not env.get(k)]
    if missing:
        sys.exit(f"missing in {args.env}: {', '.join(missing)}")
    if not shutil.which("ffmpeg"):
        sys.exit("ffmpeg not found (needed for loudness normalisation)")
    raw_dir = args.raw
    todo = []
    for ln, s in clips(planned):
        if args.voice and ln["voice"] != args.voice:
            continue
        if done(args.out, s["file"]):
            continue
        todo.append((ln, s))
    paid = [0, 0]  # clips, characters sent this run
    lock = threading.Lock()
    stop = threading.Event()

    def work(item):
        ln, s = item
        if stop.is_set():
            return
        raw = os.path.join(raw_dir, s["file"])
        dst = os.path.join(args.out, s["file"])
        os.makedirs(os.path.dirname(raw), exist_ok=True)
        os.makedirs(os.path.dirname(dst), exist_ok=True)
        if not (os.path.isfile(raw) and os.path.getsize(raw) > 0):  # resume: never pay twice
            with lock:
                if args.limit and paid[0] >= args.limit:
                    return
                paid[0] += 1
                n = paid[0]
            data = synth(env, ln["voice"], s["say"], args)
            with open(raw + ".tmp", "wb") as f:
                f.write(data)
            os.replace(raw + ".tmp", raw)
            with lock:
                paid[1] += len(s["say"])
                print(f"[{n}/{len(todo)}] {s['file']}  “{s['say']}”", flush=True)
        normalise(raw, dst)

    jobs = max(1, min(2, args.jobs))
    failed = 0
    try:
        with concurrent.futures.ThreadPoolExecutor(jobs) as ex:
            futs = [ex.submit(work, it) for it in todo]
            for f in concurrent.futures.as_completed(futs):
                try:
                    f.result()
                except Fatal as e:
                    if not stop.is_set():
                        print(f"stopped: {e}", file=sys.stderr)
                    stop.set()
                    failed += 1
                except subprocess.SubprocessError as e:
                    print(f"ffmpeg failed: {e}", file=sys.stderr)
                    failed += 1
    except KeyboardInterrupt:
        stop.set()
        print("interrupted", file=sys.stderr)
    print(f"this run: {paid[1]} characters sent to ElevenLabs, {failed} failures")
    n, skipped = write_manifest(planned, args.out, args.manifest, model)
    print(f"manifest: {n} complete lines, {skipped} incomplete -> {args.manifest}")


if __name__ == "__main__":
    main()
