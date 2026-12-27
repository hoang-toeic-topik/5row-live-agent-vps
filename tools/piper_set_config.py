"""Sets the Piper keys in the agent's config.json (called by install.ps1 -WithPiper).

    python.exe -I -S set_config.py <config.json> <python.exe> <model.onnx>

Only piperPath, piperArgs and piperModel change; every other key and value is kept
as it is (same order, numbers stay integers). The old file is kept as
config.json.before-piper. A missing config.json is created with just these keys
(the agent fills in its defaults). Invalid JSON is left untouched (exit 2).
UTF-8 without BOM, written to a temp file and renamed.
"""
import json
import os
import sys

ARGS = ["-I", "-X", "utf8", "-m", "piper_tts"]


def main():
    if len(sys.argv) != 4:
        sys.exit("usage: set_config.py <config.json> <python.exe> <model.onnx>")
    cfg, py, model = sys.argv[1:]
    data = {}
    raw = None
    if os.path.exists(cfg):
        with open(cfg, "rb") as f:
            raw = f.read()
        try:
            data = json.loads(raw.decode("utf-8-sig"))
        except ValueError as e:
            print("config.json is not valid JSON, not changed: %s" % e)
            sys.exit(2)
        if not isinstance(data, dict):
            print("config.json is not a JSON object, not changed")
            sys.exit(2)
    data["piperPath"] = py
    data["piperArgs"] = ARGS
    data["piperModel"] = model
    os.makedirs(os.path.dirname(os.path.abspath(cfg)), exist_ok=True)
    if raw is not None:
        with open(cfg + ".before-piper", "wb") as f:
            f.write(raw)
    tmp = cfg + ".tmp-piper"
    with open(tmp, "w", encoding="utf-8", newline="\n") as f:
        json.dump(data, f, ensure_ascii=False, indent=2)
    with open(tmp, encoding="utf-8") as f:
        json.load(f)  # re-read before replacing
    os.replace(tmp, cfg)
    print("config: piperPath=%s piperModel=%s piperArgs=%s" % (py, model, " ".join(ARGS)))


if __name__ == "__main__":
    main()
