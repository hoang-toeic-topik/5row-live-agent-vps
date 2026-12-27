#!/usr/bin/env python3
"""Generate web/assets/nhac-nen-dan-tranh.mp3: a quiet, seamless pentatonic plucked-string loop.

Everything is synthesised here (Karplus-Strong plucked strings, a generated
reverb impulse), so the result has no third-party rights: CC0 / public domain.
Style: slow guzheng / đàn tranh-like D-major pentatonic (D E F# A B), 66 BPM,
20 bars (~73 s). The tail of the last notes and of the reverb is folded back
onto the start, so the file loops without a click.

Needs only the Python standard library and ffmpeg (libmp3lame).
Usage: python3 tools/gen_bgm.py [out.mp3]    (seed is fixed: same output every run)
"""
import math
import os
import random
import struct
import subprocess
import sys
import tempfile
import wave

SR = 44100
BPM = 66
BARS = 20
BEAT = 60.0 / BPM
LOOP = int(round(BARS * 4 * BEAT * SR))
TAIL = int(4.0 * SR)
SCALE = [0, 2, 4, 7, 9]  # D major pentatonic offsets from D
D4 = 62

rng = random.Random(5)


def midi_hz(m):
    return 440.0 * 2 ** ((m - 69) / 12.0)


def degree_midi(idx):
    """Scale-degree index (0 = D4) -> MIDI note; negative/large wrap octaves."""
    octave, step = divmod(idx, len(SCALE))
    return D4 + 12 * octave + SCALE[step]


def pluck(freq, secs, vel, bright):
    """Karplus-Strong string with fractional tuning, soft finger excitation."""
    n = int(secs * SR)
    period = SR / freq
    delay = period - 0.5  # the two-point average adds half a sample
    di = int(delay)
    frac = delay - di
    t60 = secs
    g = 10 ** (-3.0 / (t60 * freq))
    # excitation: low-passed noise, one period long
    p = int(period) + 2
    exc = []
    lp = 0.0
    a = 0.25 + 0.5 * bright
    for _ in range(p):
        lp += a * (rng.uniform(-1, 1) - lp)
        exc.append(lp)
    m = sum(exc) / len(exc)
    exc = [(x - m) * vel for x in exc]
    y = exc + [0.0] * (n - p) if n > p else exc[:n]
    prev = 0.0
    for i in range(p, n):
        j = i - di
        s = y[j] * (1 - frac) + y[j - 1] * frac
        v = g * 0.5 * (s + prev)
        prev = s
        y[i] = v
    # short fade so nothing is cut abruptly
    f = min(n, int(0.08 * SR))
    for k in range(f):
        y[n - 1 - k] *= k / f
    return y


L = [0.0] * (LOOP + TAIL)
R = [0.0] * (LOOP + TAIL)


def add(start_sec, freq, secs, vel, pan, bright=0.5):
    s = pluck(freq, secs, vel, bright)
    o = int(start_sec * SR)
    gl = math.cos((pan + 1) * math.pi / 4)
    gr = math.sin((pan + 1) * math.pi / 4)
    for i, v in enumerate(s):
        k = o + i
        if k >= LOOP + TAIL:
            break
        L[k] += v * gl
        R[k] += v * gr


# Bass/harmony: roots cycle D - B - E - A (all in the scale), A leads back to D.
ROOTS = [-5, -2, -4, -1]  # degree indexes one octave down: D3, B3, E3, A3 (relative to D4 = 0)
for bar in range(BARS):
    t = bar * 4 * BEAT
    r = ROOTS[bar % 4]
    root = degree_midi(r - 5)  # another octave down for the low string
    add(t, midi_hz(root), 4.5, 0.30, -0.35, 0.3)
    add(t + 2 * BEAT, midi_hz(root + 7), 3.5, 0.20, -0.25, 0.3)
    # gentle broken chord on beats 2 and 4 (every other bar) like a zither accompaniment
    if bar % 2 == 1:
        for k, d in enumerate((0, 2, 4)):
            add(t + 1 * BEAT + k * BEAT / 3, midi_hz(degree_midi(r + d)), 2.5, 0.18, -0.15, 0.4)

# Melody: phrases of 2 bars, random walk on the scale, ending on a chord tone.
RHYTHMS = [
    [1, 1, 2],
    [2, 1, 1],
    [1.5, 0.5, 2],
    [1, 0.5, 0.5, 2],
    [3, 1],
    [2, 2],
]
idx = 5  # D5
for phrase in range(BARS // 2):
    bar0 = phrase * 2
    if phrase in (2, 6):  # rest: let the strings breathe
        continue
    for b in range(2):
        bar = bar0 + b
        t = bar * 4 * BEAT
        rhythm = rng.choice(RHYTHMS)
        for i, dur in enumerate(rhythm):
            last = b == 1 and i == len(rhythm) - 1
            if last:
                # land on the next bar's root or fifth
                nxt = ROOTS[(bar + 1) % 4] + 5
                idx = min((nxt, nxt + 3, nxt + 5), key=lambda c: abs(c - idx))
            else:
                idx += rng.choice((-2, -1, -1, 1, 1, 2))
            idx = max(3, min(11, idx))
            vel = 0.42 + rng.uniform(-0.05, 0.05)
            add(t, midi_hz(degree_midi(idx)), 2.6 if dur >= 2 else 1.8, vel, 0.25, 0.65)
            if dur >= 2 and rng.random() < 0.35:  # tremolo-ish repeat, quieter
                add(t + dur * BEAT / 2, midi_hz(degree_midi(idx)), 1.6, vel * 0.45, 0.25, 0.6)
            t += dur * BEAT
    # glissando flourish before some phrases (the đàn tranh signature)
    if phrase in (0, 4, 8):
        start = (bar0 + 2) * 4 * BEAT - 0.55
        for k in range(7):
            add(start + k * 0.07, midi_hz(degree_midi(4 + k)), 1.4, 0.16 + 0.02 * k, 0.4, 0.7)

# fold the tail onto the start: seamless loop
for i in range(TAIL):
    L[i] += L[LOOP + i]
    R[i] += R[LOOP + i]
L = L[:LOOP]
R = R[:LOOP]


def write_wav(path, chans):
    peak = max(1e-9, max(abs(v) for c in chans for v in c))
    sc = 0.7 / peak
    with wave.open(path, "wb") as w:
        w.setnchannels(len(chans))
        w.setsampwidth(2)
        w.setframerate(SR)
        frames = bytearray()
        for i in range(len(chans[0])):
            for c in chans:
                frames += struct.pack("<h", int(max(-1, min(1, c[i] * sc)) * 32767))
        w.writeframes(bytes(frames))


def impulse(secs, seed):
    r = random.Random(seed)
    n = int(secs * SR)
    out = []
    lp = 0.0
    for i in range(n):
        lp += 0.35 * (r.uniform(-1, 1) - lp)  # darker tail
        out.append(0.05 * lp * math.exp(-6.9 * i / n))
    out[0] = 1.0  # keep some dry signal in the IR
    return out


def run(args):
    subprocess.run(["ffmpeg", "-hide_banner", "-loglevel", "error", "-y"] + args, check=True)


def main():
    here = os.path.dirname(os.path.abspath(__file__))
    out = sys.argv[1] if len(sys.argv) > 1 else os.path.join(here, "..", "web", "assets", "nhac-nen-dan-tranh.mp3")
    with tempfile.TemporaryDirectory() as td:
        dry = os.path.join(td, "dry.wav")
        ir = os.path.join(td, "ir.wav")
        wet = os.path.join(td, "wet.wav")
        write_wav(dry, [L, R])
        write_wav(ir, [impulse(2.6, 1), impulse(2.6, 2)])
        # Reverb on three copies, keep the middle one: the reverb tail wraps too.
        run([
            "-stream_loop", "2", "-i", dry, "-i", ir, "-filter_complex",
            "[0:a][1:a]afir[r];[r]atrim=start_sample=%d:end_sample=%d,"
            "lowpass=f=7000,highpass=f=70[o]" % (LOOP, 2 * LOOP),
            "-map", "[o]", wet,
        ])
        # linear gain to about -23 LUFS (no dynamic processing: keeps the loop seamless)
        p = subprocess.run(["ffmpeg", "-hide_banner", "-nostats", "-i", wet, "-af", "ebur128", "-f", "null", "-"],
                           capture_output=True, text=True)
        lufs = -23.0
        for line in p.stderr.splitlines()[::-1]:
            line = line.strip()
            if line.startswith("I:"):
                lufs = float(line.split()[1])
                break
        gain = -23.0 - lufs
        run(["-i", wet, "-af", "volume=%.2fdB,alimiter=limit=0.89:level=false" % gain,
             "-c:a", "libmp3lame", "-b:a", "112k", "-ar", "44100",
             "-metadata", "title=5Row đàn tranh loop (generated)",
             "-metadata", "comment=Synthesised by tools/gen_bgm.py, CC0 / public domain", out])
    print("wrote", os.path.abspath(out), "(%.1f s loop, measured %.1f LUFS before gain)" % (LOOP / SR, lufs))


if __name__ == "__main__":
    main()
