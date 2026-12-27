package audio

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"math/rand"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

type tLine struct {
	id, sit, voice string
	seq            []string // "clip text" or "{slot}"
}

// writePack builds a pack like tools/gen_voicepack.py does (dummy mp3 bytes).
func writePack(t *testing.T, lines []tLine) string {
	t.Helper()
	dir := t.TempDir()
	var m vpManifest
	m.Version = 1
	for _, l := range lines {
		ln := vpLine{ID: l.id, Situation: l.sit, Voice: l.voice, Text: strings.Join(l.seq, " ")}
		k := 0
		for _, s := range l.seq {
			if strings.HasPrefix(s, "{") {
				ln.Seq = append(ln.Seq, vpSeg{Slot: strings.Trim(s, "{}")})
				continue
			}
			k++
			rel := l.voice + "/" + l.id + "." + string(rune('0'+k)) + ".mp3"
			data := []byte("ID3 fake " + rel)
			p := filepath.Join(dir, filepath.FromSlash(rel))
			if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(p, data, 0o644); err != nil {
				t.Fatal(err)
			}
			h := sha256.Sum256(data)
			ln.Seq = append(ln.Seq, vpSeg{File: rel, Text: s, SHA256: hex.EncodeToString(h[:])})
		}
		m.Lines = append(m.Lines, ln)
	}
	b, _ := json.Marshal(m)
	if err := os.WriteFile(filepath.Join(dir, "manifest.json"), b, 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

func shared() []tLine {
	var out []tLine
	for _, v := range []string{VoiceNam, VoiceNu} {
		out = append(out,
			tLine{"name.generic", "name_generic", v, []string{"bạn mới"}},
			tLine{"name.ai", "name_ai", v, []string{"5Row AI"}},
			tLine{"join.and", "join", v, []string{"và"}},
			tLine{"join.others", "join", v, []string{"và mọi người"}},
			tLine{"letter.H", "coord_letter", v, []string{"Hát"}},
			tLine{"num.8", "coord_number", v, []string{"tám"}},
			tLine{"num.10", "coord_number", v, []string{"mười"}},
		)
	}
	return out
}

func testPack(t *testing.T) *Voicepack {
	t.Helper()
	lines := append(shared(),
		tLine{"welcome.01", SitWelcome, VoiceNu, []string{"Chào", "{name}", "vào live nha"}},
		tLine{"turn.01", SitYourTurn, VoiceNu, []string{"{name}", "ơi, tới lượt bạn"}},
		tLine{"turn.02", SitYourTurn, VoiceNu, []string{"Tới lượt X"}},
		tLine{"turn.03", SitYourTurn, VoiceNam, []string{"Mời", "{name}", "ra quân"}},
		tLine{"move.01", SitMovePlayed, VoiceNam, []string{"O đánh", "{cell}"}},
		tLine{"like.01", SitThanksLike, VoiceNu, []string{"Cảm ơn", "{names}", "đã thả tim"}},
		tLine{"like.02", SitThanksLike, VoiceNam, []string{"Cảm ơn cả nhà đã thả tim"}},
		tLine{"start.01", SitMatchStart, VoiceNam, []string{"{x}", "cầm X,", "{o}", "cầm O"}},
		tLine{"promo.01", SitPromo, VoiceNu, []string{"một"}},
		tLine{"promo.02", SitPromo, VoiceNam, []string{"hai"}},
		tLine{"promo.03", SitPromo, VoiceNu, []string{"ba"}},
	)
	vp, err := LoadVoicepack(writePack(t, lines))
	if err != nil {
		t.Fatal(err)
	}
	vp.rnd = rand.New(rand.NewSource(1))
	vp.BadWords = []string{"đm", "fuck"}
	return vp
}

func describe(parts []Part) string {
	var s []string
	for _, p := range parts {
		switch {
		case p.Name != "":
			s = append(s, "<"+p.Name+">")
		default:
			s = append(s, filepath.Base(p.Clip))
		}
	}
	return strings.Join(s, " ")
}

func TestBuildSequence(t *testing.T) {
	vp := testPack(t)
	cases := []struct {
		sit, side string
		vars      Vars
		want      string
	}{
		{SitWelcome, "", Vars{Name: Who{Name: "Minh_Anh🔥"}}, "welcome.01.1.mp3 <Minh Anh> welcome.01.2.mp3"},
		{SitWelcome, "", Vars{Name: Who{Name: "🔥🔥🔥"}}, "welcome.01.1.mp3 name.generic.1.mp3 welcome.01.2.mp3"},
		{SitWelcome, "", Vars{Name: Who{Name: "đm thằng"}}, "welcome.01.1.mp3 name.generic.1.mp3 welcome.01.2.mp3"},
		{SitYourTurn, "o", Vars{Name: Who{Name: "Tuấn"}}, "turn.03.1.mp3 <Tuấn> turn.03.2.mp3"},
		{SitMovePlayed, "o", Vars{Cell: "H10"}, "move.01.1.mp3 letter.H.1.mp3 num.10.1.mp3"},
		{SitMatchStart, "", Vars{X: Who{Name: "Lan"}, O: Who{Name: "5Row AI", AI: true}}, "<Lan> start.01.1.mp3 name.ai.1.mp3 start.01.2.mp3"},
		{SitThanksLike, "x", Vars{Names: []Who{{Name: "Lan"}, {Name: "Hùng"}}}, "like.01.1.mp3 <Lan> join.and.1.mp3 <Hùng> like.01.2.mp3"},
		{SitThanksLike, "x", Vars{Names: []Who{{Name: "Lan"}, {Name: "Hùng"}, {Name: "Mai"}, {Name: "Tú"}}},
			"like.01.1.mp3 <Lan> <Hùng> <Mai> join.others.1.mp3 like.01.2.mp3"},
	}
	for _, c := range cases {
		parts, ok := vp.Build(c.sit, c.side, c.vars)
		if !ok {
			t.Errorf("%s: not built", c.sit)
			continue
		}
		if got := describe(parts); got != c.want {
			t.Errorf("%s %+v:\n got %s\nwant %s", c.sit, c.vars, got, c.want)
		}
	}
	// the female "your turn" lines are used for X
	for i := 0; i < 20; i++ {
		parts, _ := vp.Build(SitYourTurn, "x", Vars{Name: Who{Name: "Lan"}})
		if parts[0].Voice != VoiceNu {
			t.Fatalf("X line in voice %s", parts[0].Voice)
		}
	}
	// no names -> only the generic like line qualifies
	if parts, ok := vp.Build(SitThanksLike, "", Vars{}); !ok || describe(parts) != "like.02.mp3" && describe(parts) != "like.02.1.mp3" {
		t.Errorf("generic like: %v %v", ok, describe(parts))
	}
	// a cell without clips / unknown situations fail -> TTS fallback
	if _, ok := vp.Build(SitMovePlayed, "o", Vars{Cell: "Z99"}); ok {
		t.Error("bad cell built")
	}
	if _, ok := vp.Build(SitMovePlayed, "o", Vars{Cell: "A1"}); ok {
		t.Error("cell without clips built")
	}
	if _, ok := vp.Build("nope", "", Vars{}); ok {
		t.Error("unknown situation built")
	}
	var nilPack *Voicepack
	if _, ok := nilPack.Build(SitPromo, "", Vars{}); ok {
		t.Error("nil pack built")
	}
}

func TestNoImmediateRepeat(t *testing.T) {
	vp := testPack(t)
	last, seen := "", map[string]int{}
	for i := 0; i < 300; i++ {
		parts, ok := vp.Build(SitPromo, "", Vars{})
		if !ok {
			t.Fatal("promo not built")
		}
		id := parts[0].Clip
		if id == last {
			t.Fatalf("variant %s repeated at %d", id, i)
		}
		last = id
		seen[id]++
	}
	if len(seen) != 3 {
		t.Fatalf("not all variants used: %v", seen)
	}
	// one variant only: repeating is fine
	for i := 0; i < 3; i++ {
		if _, ok := vp.Build(SitWelcome, "", Vars{Name: Who{Name: "Lan"}}); !ok {
			t.Fatal("single variant not repeatable")
		}
	}
}

func TestLoadSkipsBrokenLines(t *testing.T) {
	dir := writePack(t, append(shared(),
		tLine{"promo.01", SitPromo, VoiceNu, []string{"một"}},
		tLine{"promo.02", SitPromo, VoiceNam, []string{"hai"}},
	))
	if err := os.Remove(filepath.Join(dir, "nu", "promo.01.1.mp3")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "nam", "promo.02.1.mp3"), []byte("tampered"), 0o644); err != nil {
		t.Fatal(err)
	}
	vp, err := LoadVoicepack(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := vp.Build(SitPromo, "", Vars{}); ok {
		t.Fatal("missing / tampered clips must not be used")
	}
	if _, err := LoadVoicepack(t.TempDir()); err == nil {
		t.Fatal("no manifest must be an error")
	}
	if validRel("../x.mp3") || validRel("nu/../x.mp3") || validRel("nu/.x.mp3") || !validRel("nam/a.1.mp3") {
		t.Fatal("validRel")
	}
}

func TestSanitizeName(t *testing.T) {
	bad := []string{"đm", "vcl", "fuck"}
	ok := map[string]string{
		"Minh_Anh🔥":                "Minh Anh",
		"h4ck3r":                   "hacker",
		"minh2005":                 "minh 2005",
		"user8836281":              "user",
		"Hoaaaaa ✨✨":               "Hoa",
		"Nguyễn Thị Hồng Nhung 99": "Nguyễn Thị Hồng",
		"check www.spam.com now":   "check now",
		"Trần.Văn-Bình":            "Trần Văn Bình",
	}
	for in, want := range ok {
		got, good := SanitizeName(in, bad)
		if !good || got != want {
			t.Errorf("%q -> %q,%v want %q", in, got, good, want)
		}
		if n := len([]rune(got)); n > maxNameRunes {
			t.Errorf("%q too long (%d)", got, n)
		}
	}
	for _, in := range []string{"", "🔥🔥", "123456789", "李小龙", "xxzqrtkpl", "đm mày", "f.u.c.k", "VCL123", "a"} {
		if got, good := SanitizeName(in, bad); good {
			t.Errorf("%q should use the generic clip, got %q", in, got)
		}
	}
}

type seqTTS struct {
	mu    sync.Mutex
	fail  bool
	texts []string
	opts  []Options
}

func (*seqTTS) Name() string    { return "fakepiper" }
func (*seqTTS) Available() bool { return true }
func (f *seqTTS) Synth(_ context.Context, text string, opt Options, _ string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.texts = append(f.texts, text)
	f.opts = append(f.opts, opt)
	if f.fail {
		return "", errors.New("piper down")
	}
	return "name.wav", nil
}

func runManager(t *testing.T, packDir string, names, sys TTS) (*Manager, chan Cue) {
	t.Helper()
	m := NewManager(Settings{QueueMax: 5, MaxAge: time.Minute, TTSMode: "system", CacheDir: t.TempDir(),
		NameSpeakers: map[string]string{VoiceNu: "3"}})
	m.Names, m.System = names, sys
	cues := make(chan Cue, 8)
	m.Play = func(c Cue) int { cues <- c; go m.Done(c.ID); return 1 }
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go m.Run(ctx)
	return m, cues
}

func next(t *testing.T, cues chan Cue) Cue {
	t.Helper()
	select {
	case c := <-cues:
		return c
	case <-time.After(3 * time.Second):
		t.Fatal("no cue")
	}
	return Cue{}
}

// A pack line becomes one cue with the clip URLs and the Piper name in order;
// a failing name TTS uses the generic clip; a clip missing on disk at play
// time falls back to TTS for the whole line.
func TestManagerPlaysSequenceAndFallsBack(t *testing.T) {
	vp := testPack(t)
	piper, sys := &seqTTS{}, &fakeTTS{}
	m, cues := runManager(t, vp.Dir, piper, sys)
	m.SetPack(vp)

	parts, _ := vp.Build(SitWelcome, "", Vars{Name: Who{Name: "Lan"}})
	m.Enqueue(Item{Parts: parts, Text: "Chào Lan", Priority: PrioHigh}, 0)
	c := next(t, cues)
	want := "/media/vp/nu/welcome.01.1.mp3 /media/tts/name.wav /media/vp/nu/welcome.01.2.mp3"
	if strings.Join(c.URLs, " ") != want || c.URL != c.URLs[0] {
		t.Fatalf("urls %v", c.URLs)
	}
	if piper.texts[0] != "Lan" || piper.opts[0].Voice != "3" {
		t.Fatalf("piper got %v %v", piper.texts, piper.opts)
	}
	if len(sys.voices) != 0 {
		t.Fatal("system TTS used although Piper worked")
	}

	piper.fail = true
	m.Enqueue(Item{Parts: parts, Text: "Chào Lan", Priority: PrioHigh}, 0)
	c = next(t, cues)
	if c.URLs[1] != "/media/tts/x.wav" { // Piper failed -> SAPI/espeak (fake)
		t.Fatalf("system fallback: %v", c.URLs)
	}
	m.Configure(Settings{QueueMax: 5, MaxAge: time.Minute, TTSMode: "off", CacheDir: t.TempDir()})
	m.Enqueue(Item{Parts: parts, Text: "Chào Lan", Priority: PrioHigh}, 0)
	c = next(t, cues)
	if c.URLs[1] != "/media/vp/nu/name.generic.1.mp3" {
		t.Fatalf("generic fallback: %v", c.URLs)
	}

	m.Configure(Settings{QueueMax: 5, MaxAge: time.Minute, TTSMode: "system", CacheDir: t.TempDir()})
	if err := os.Remove(filepath.Join(vp.Dir, "nu", "welcome.01.2.mp3")); err != nil {
		t.Fatal(err)
	}
	m.Enqueue(Item{Parts: parts, Text: "Chào Lan", Priority: PrioHigh}, 0)
	c = next(t, cues)
	if len(c.URLs) != 0 || c.URL != "/media/tts/x.wav" || c.Text != "Chào Lan" {
		t.Fatalf("TTS fallback: %+v", c)
	}
	if st := m.Status(); st.PackLines == 0 || st.NameTTS != "fakepiper" {
		t.Fatalf("status %+v", st)
	}
}

func TestSeqTimeout(t *testing.T) {
	if seqTimeout(2) != 15*time.Second || seqTimeout(10) != 30*time.Second || seqTimeout(100) != 90*time.Second {
		t.Fatal(seqTimeout(2), seqTimeout(10), seqTimeout(100))
	}
}

// Piper: text on stdin, -m/-f/-s flags, cached per text.
func TestPiperExec(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell script stand-in")
	}
	dir := t.TempDir()
	log := filepath.Join(dir, "calls")
	bin := filepath.Join(dir, "piper")
	script := "#!/bin/sh\nout=\nwhile [ $# -gt 0 ]; do case $1 in -f) out=$2;; esac; echo \"$1\" >> " + log + "; shift; done\n" +
		"cat >> " + log + "\nprintf 'RIFF%0200d' 0 > \"$out\"\n"
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	model := filepath.Join(dir, "vi_VN-test-low.onnx")
	os.WriteFile(model, []byte("x"), 0o644)
	os.WriteFile(model+".json", []byte("{}"), 0o644)
	if b, a, m := FindPiper(dir); b != bin || m != model || len(a) != 0 {
		t.Fatalf("FindPiper %q %q %q", b, a, m)
	}
	// The release bundle layout: dir/python/python.exe with the UTF-8 module args.
	bdir := t.TempDir()
	os.MkdirAll(filepath.Join(bdir, "python"), 0o755)
	os.WriteFile(filepath.Join(bdir, "python", "python.exe"), []byte("x"), 0o755)
	os.WriteFile(filepath.Join(bdir, "vi_VN-vais1000-medium.onnx"), []byte("x"), 0o644)
	if b, a, _ := FindPiper(bdir); b != filepath.Join(bdir, "python", "python.exe") || strings.Join(a, " ") != "-I -X utf8 -m piper_tts" {
		t.Fatalf("bundle FindPiper %q %q", b, a)
	}
	p := &Piper{Bin: bin, Model: model}
	if !p.Available() {
		t.Fatal("not available")
	}
	cache := filepath.Join(dir, "cache")
	n1, err := p.Synth(context.Background(), "Minh Anh", Options{Voice: "12"}, cache)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Synth(context.Background(), "Minh Anh", Options{Voice: "12"}, cache); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(log)
	calls := string(b)
	if strings.Count(calls, "Minh Anh") != 1 {
		t.Fatalf("not cached / no stdin text: %q", calls)
	}
	for _, w := range []string{"-m\n" + model, "-s\n12"} {
		if !strings.Contains(calls, w) {
			t.Fatalf("missing %q in %q", w, calls)
		}
	}
	if st, err := os.Stat(filepath.Join(cache, n1)); err != nil || st.Size() < 100 {
		t.Fatal("no wav")
	}
	if _, err := p.Synth(context.Background(), "x", Options{Voice: "1;rm"}, cache); err == nil {
		t.Fatal("non-numeric speaker accepted")
	}
	if (&Piper{Bin: bin, Model: filepath.Join(dir, "missing.onnx")}).Available() {
		t.Fatal("missing model available")
	}
}

// TestRealPack checks a pack made by tools/gen_voicepack.py (set
// FIVEROW_VOICEPACK_DIR to its out dir): every situation the agent speaks
// builds, with names, cells and name lists.
func TestRealPack(t *testing.T) {
	dir := os.Getenv("FIVEROW_VOICEPACK_DIR")
	if dir == "" {
		t.Skip("FIVEROW_VOICEPACK_DIR not set")
	}
	vp, err := LoadVoicepack(dir)
	if err != nil {
		t.Fatal(err)
	}
	v := Vars{Name: Who{Name: "Lan"}, X: Who{Name: "Lan"}, O: Who{Name: "Tuấn"}, Cell: "O19", Names: []Who{{Name: "A b"}, {Name: "Hùng"}}}
	for _, sit := range []string{SitWelcome, SitPromo, SitNextUp, SitMatchStart, SitVsAI, SitChampion, SitYourTurn, SitMovePlayed,
		SitInvalidMove, SitCellTaken, SitNotYourTurn, SitTimeoutWarn, SitTimeoutLoss, SitWin, SitLose, SitDraw, SitThanksLike,
		SitThanksShare, SitThanksGift, SitFollow, SitRankUp, SitRankTop, SitWaiting, SitCancelled, SitGoodbye} {
		for _, side := range []string{"", "x", "o"} {
			if _, ok := vp.Build(sit, side, v); !ok {
				t.Errorf("%s/%s not built", sit, side)
			}
		}
	}
	for l := 'A'; l <= 'O'; l++ {
		for n := 1; n <= 19; n++ {
			if _, ok := vp.Build(SitMovePlayed, "x", Vars{Cell: string(l) + strconv.Itoa(n)}); !ok {
				t.Fatalf("cell %c%d", l, n)
			}
		}
	}
	t.Logf("%d lines", vp.Lines())
}
