#!/usr/bin/env python3
"""Builds the piper/ folder of the Windows Piper bundle (run by build.sh --with-piper).

    python3 -I tools/piper_bundle.py --piper-dir ../piper-vi --out dist/<pkg>/piper

Everything is offline and only reads files listed in tools/piper-lock.txt (size and
sha256 checked first). The result is a ready-to-copy folder; install.ps1 does not
unzip, download or run pip:

    piper/python/                 Python 3.12 embeddable (python.exe, python312.zip, ...)
    piper/python/python312._pth   + Lib\\site-packages and "import site"
    piper/python/Lib/site-packages/  the wheels, extracted as pip would (purelib/platlib)
    piper/vi_VN-vais1000-medium.onnx(.json), MODEL_CARD
    piper/NOTICE.txt, piper/licenses/<dist>/..., piper/SOURCES.txt
    piper/source/piper_tts-<ver>.tar.gz   GPL corresponding source (not installed)
    piper/set_config.py           writes piperPath/piperArgs/piperModel into config.json
    piper/files.sha256            sha256 of every file above (install.ps1 checks them)

A wheel is a zip; installing it means copying its files into site-packages
(<name>.data/purelib|platlib/* also go there). Every file is checked against the
wheel's own RECORD hash. <name>.data/data|scripts|headers are not needed here
(piper's only holds CMakeLists.txt and COPYING; COPYING is kept under licenses/).
"""
import argparse
import base64
import hashlib
import os
import re
import shutil
import sys
import zipfile

PY_ZIP = "win/python/python-3.12.10-embed-amd64.zip"
PTH_NAME = "python312._pth"
PTH_ORIG = "python312.zip\n.\n\n# Uncomment to run site.main() automatically\n#import site\n"
PTH_NEW = "python312.zip\n.\nLib\\site-packages\n\n# site-packages enabled by the 5Row Piper bundle\nimport site\n"
MODEL_FILES = ["vi_VN-vais1000-medium.onnx", "vi_VN-vais1000-medium.onnx.json", "MODEL_CARD"]
OK_TAGS = re.compile(r"-(py3-none-any|cp312-cp312-win_amd64|cp3(?:[0-9]|1[0-2])-abi3-win_amd64)\.whl$")
HERE = os.path.dirname(os.path.abspath(__file__))


def die(msg):
    sys.exit("piper_bundle: " + msg)


def sha256_file(path):
    h = hashlib.sha256()
    with open(path, "rb") as f:
        for chunk in iter(lambda: f.read(1 << 20), b""):
            h.update(chunk)
    return h.hexdigest()


def read_lock(path):
    out = []
    with open(path, encoding="utf-8") as f:
        for line in f:
            line = line.strip()
            if not line or line.startswith("#"):
                continue
            sha, size, rel, url = line.split()
            if rel.startswith("/") or ".." in rel.split("/"):
                die("bad path in lock: " + rel)
            out.append((sha, int(size), rel, url))
    return out


def safe_rel(name):
    """Zip member name -> safe relative POSIX path, or die (zip-slip, drive, backslash)."""
    if "\\" in name or name.startswith("/") or ":" in name or "\0" in name:
        die("unsafe path in archive: %r" % name)
    parts = [p for p in name.split("/") if p not in ("", ".")]
    if any(p == ".." for p in parts) or not parts:
        die("unsafe path in archive: %r" % name)
    return "/".join(parts)


class Tree:
    """Files written under root, checked for case-insensitive clashes (Windows)."""

    def __init__(self, root):
        self.root = root
        self.seen = {}

    def write(self, rel, data):
        key = rel.lower()
        if key in self.seen:
            if self.seen[key] != (rel, hashlib.sha256(data).hexdigest()):
                die("two different files map to %s (case-insensitive)" % rel)
            return
        self.seen[key] = (rel, hashlib.sha256(data).hexdigest())
        dst = os.path.join(self.root, *rel.split("/"))
        os.makedirs(os.path.dirname(dst), exist_ok=True)
        with open(dst, "wb") as f:
            f.write(data)

    def copy(self, src, rel):
        with open(src, "rb") as f:
            self.write(rel, f.read())


def record_hashes(zf, dist_info):
    rec = zf.read(dist_info + "/RECORD").decode("utf-8")
    hashes = {}
    for row in rec.splitlines():
        if not row.strip():
            continue
        # RECORD is CSV: path,sha256=<urlsafe b64>,size (paths here have no commas)
        path, h, _size = row.rsplit(",", 2)
        if path.startswith('"'):
            die("quoted RECORD rows not supported: " + row)
        if h:
            algo, _, val = h.partition("=")
            if algo != "sha256":
                die("unexpected RECORD hash %s" % h)
            hashes[path] = val
    return hashes


def install_wheel(path, tree, site, lic_tree, stats):
    name = os.path.basename(path)
    if not OK_TAGS.search(name):
        die("wheel is not for CPython 3.12 win_amd64: " + name)
    dist, ver = name.split("-")[:2]
    with zipfile.ZipFile(path) as zf:
        dist_info = "%s-%s.dist-info" % (dist, ver)
        data_dir = "%s-%s.data" % (dist, ver)
        names = zf.namelist()
        if dist_info + "/RECORD" not in names:
            die("no RECORD in " + name)
        wheel_meta = zf.read(dist_info + "/WHEEL").decode()
        if not re.search(r"^Wheel-Version: 1\.", wheel_meta, re.M):
            die("unsupported Wheel-Version in " + name)
        hashes = record_hashes(zf, dist_info)
        for info in zf.infolist():
            if info.is_dir():
                continue
            rel = safe_rel(info.filename)
            data = zf.read(info)
            want = hashes.get(rel)
            if want is None:
                if rel not in (dist_info + "/RECORD",) and not rel.startswith(dist_info + "/RECORD."):
                    die("%s: %s has no RECORD hash" % (name, rel))
            else:
                got = base64.urlsafe_b64encode(hashlib.sha256(data).digest()).rstrip(b"=").decode()
                if got != want:
                    die("%s: RECORD hash mismatch for %s" % (name, rel))
            top, _, rest = rel.partition("/")
            if top == data_dir:
                scheme, _, sub = rest.partition("/")
                if scheme in ("purelib", "platlib"):
                    tree.write(site + "/" + sub, data)
                    stats["files"] += 1
                else:
                    if os.path.basename(sub) in ("COPYING", "LICENSE", "NOTICE"):
                        lic_tree.write(dist + "/" + os.path.basename(sub), data)
                    stats["skipped"].append(name + ": " + rel)
                continue
            tree.write(site + "/" + rel, data)
            stats["files"] += 1
            if rel.startswith(dist_info + "/licenses/") or rel == dist_info + "/LICENSE":
                lic_tree.write(dist + "/" + rel[len(dist_info) + 1 :], data)
            elif dist == "onnxruntime" and rel in ("onnxruntime/LICENSE", "onnxruntime/ThirdPartyNotices.txt"):
                lic_tree.write(dist + "/" + os.path.basename(rel), data)


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--piper-dir", required=True)
    ap.add_argument("--out", required=True, help="the piper/ folder to create (must not exist)")
    ap.add_argument("--lock", default=os.path.join(HERE, "piper-lock.txt"))
    a = ap.parse_args()

    pdir, out = os.path.abspath(a.piper_dir), os.path.abspath(a.out)
    if os.path.exists(out):
        die(out + " already exists")
    lock = read_lock(a.lock)
    for sha, size, rel, _url in lock:
        p = os.path.join(pdir, rel)
        if not os.path.isfile(p):
            die("missing %s (run tools/fetch_piper.sh)" % p)
        if os.path.getsize(p) != size or sha256_file(p) != sha:
            die("size/sha256 mismatch for %s, not packaging it" % p)
    rels = [r for _s, _z, r, _u in lock]
    for need in [PY_ZIP] + MODEL_FILES:
        if need not in rels:
            die("lock has no " + need)
    wheels = sorted(r for r in rels if r.endswith(".whl"))
    if not any(os.path.basename(w).startswith("piper_tts-") for w in wheels):
        die("lock has no piper_tts wheel")

    os.makedirs(out)
    tree = Tree(out)
    lic = Tree(os.path.join(out, "licenses"))
    stats = {"files": 0, "skipped": []}

    # 1. Python embeddable
    with zipfile.ZipFile(os.path.join(pdir, PY_ZIP)) as zf:
        for info in zf.infolist():
            if info.is_dir():
                continue
            rel = safe_rel(info.filename)
            data = zf.read(info)
            if rel == PTH_NAME:
                if data.decode("utf-8").replace("\r\n", "\n") != PTH_ORIG:
                    die("unexpected %s in the embeddable zip: %r" % (PTH_NAME, data))
                data = PTH_NEW.replace("\n", "\r\n").encode()
            if rel == "LICENSE.txt":
                lic.write("python/LICENSE.txt", data)
            tree.write("python/" + rel, data)
    if "python/python.exe" not in tree.seen:
        die("python.exe missing from the embeddable zip")

    # 2. wheels -> python/Lib/site-packages
    for w in wheels:
        install_wheel(os.path.join(pdir, w), tree, "python/Lib/site-packages", lic, stats)

    # 3. voice, notices, helper, sources
    for m in MODEL_FILES:
        tree.copy(os.path.join(pdir, m), m)
    with open(os.path.join(HERE, "piper-NOTICE.txt"), "rb") as f:
        tree.write("NOTICE.txt", f.read().replace(b"\r\n", b"\n").replace(b"\n", b"\r\n"))
    tree.copy(os.path.join(HERE, "piper_set_config.py"), "set_config.py")
    for _s, _z, rel, _u in lock:
        if rel.startswith("win/source/"):
            tree.copy(os.path.join(pdir, rel), "source/" + os.path.basename(rel))
    src_lines = ["# Original files of this bundle (all verified by sha256 at build time)",
                 "# sha256 size name url"]
    src_lines += ["%s %d %s %s" % (s, z, os.path.basename(r), u) for s, z, r, u in lock]
    if stats["skipped"]:
        src_lines.append("# wheel .data files not installed (not used at runtime):")
        src_lines += ["#   " + s for s in stats["skipped"]]
    tree.write("SOURCES.txt", ("\r\n".join(src_lines) + "\r\n").encode())

    # 4. manifest of every file (forward slashes, sorted, sha256sum format)
    rows = []
    for key in sorted(tree.seen):
        rel = tree.seen[key][0]
        rows.append("%s  %s" % (sha256_file(os.path.join(out, *rel.split("/"))), rel))
    for key in sorted(lic.seen):
        rel = "licenses/" + lic.seen[key][0]
        rows.append("%s  %s" % (sha256_file(os.path.join(out, *rel.split("/"))), rel))
    rows.sort(key=lambda r: r.split("  ", 1)[1])
    with open(os.path.join(out, "files.sha256"), "w", encoding="utf-8", newline="\n") as f:
        f.write("\n".join(rows) + "\n")

    longest = max((r.split("  ", 1)[1] for r in rows), key=len)
    print("piper_bundle: %d files (%d from wheels), longest path %d chars: %s"
          % (len(rows), stats["files"], len(longest), longest))
    if len(longest) > 180:
        die("path too long for Windows MAX_PATH with a normal install dir: " + longest)


if __name__ == "__main__":
    main()
