package app

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/caroarena/5row_tiktok_live/internal/audio"
)

// installPack writes a tiny voice pack (no sha256: optional) into the audio dir.
func installPack(t *testing.T, a *App) {
	t.Helper()
	dir := filepath.Join(a.cfg.Get().AudioDir, "voicepack")
	files := map[string]string{"nu/welcome.01.1.mp3": "Chào", "nu/welcome.01.2.mp3": "vào live nha", "nu/name.generic.mp3": "bạn mới"}
	for rel := range files {
		p := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("ID3"+rel), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	m := map[string]any{"version": 1, "lines": []any{
		map[string]any{"id": "welcome.01", "situation": "welcome", "voice": "nu", "text": "Chào {name}! vào live nha",
			"seq": []any{map[string]string{"file": "nu/welcome.01.1.mp3"}, map[string]string{"slot": "name"}, map[string]string{"file": "nu/welcome.01.2.mp3"}}},
		map[string]any{"id": "name.generic", "situation": "name_generic", "voice": "nu", "text": "bạn mới",
			"seq": []any{map[string]string{"file": "nu/name.generic.mp3"}}},
	}}
	b, _ := json.Marshal(m)
	if err := os.WriteFile(filepath.Join(dir, "manifest.json"), b, 0o644); err != nil {
		t.Fatal(err)
	}
	a.applyVoice(a.cfg.Get())
	if a.Audio.Pack() == nil {
		t.Fatal("pack not loaded")
	}
}

func TestSayUsesPackThenFallsBack(t *testing.T) {
	a, _, ui := newTestApp(t)
	cues := make(chan audio.Cue, 4)
	a.Audio.Play = func(c audio.Cue) int { cues <- c; go a.Audio.Done(c.ID); return 1 }
	get := func() audio.Cue {
		select {
		case c := <-cues:
			return c
		case <-time.After(3 * time.Second):
			t.Fatal("no cue")
		}
		return audio.Cue{}
	}

	// no pack yet: TTS fallback (TTS is off in tests, so nothing plays) and
	// lines without a fallback are skipped
	if a.say("", "", audio.PrioTop, "", 0, line{sit: audio.SitWelcome}) {
		t.Fatal("empty fallback without a pack must not enqueue")
	}

	installPack(t, a)
	// TTS off and no Piper: the name becomes the generic clip
	if !a.say("Chào Lan", "", audio.PrioTop, "", 0, line{sit: audio.SitWelcome, vars: audio.Vars{Name: audio.Who{Name: "Lan"}}}) {
		t.Fatal("not enqueued")
	}
	c := get()
	if got := strings.Join(c.URLs, " "); got != "/media/vp/nu/welcome.01.1.mp3 /media/vp/nu/name.generic.mp3 /media/vp/nu/welcome.01.2.mp3" {
		t.Fatalf("urls %q", got)
	}
	for url, code := range map[string]int{c.URLs[0]: 200, "/media/vp/xx/welcome.01.1.mp3": 404, "/media/vp/nu/..%2fmanifest.json": 404, "/media/vp/nu/missing.mp3": 404} {
		resp, err := http.Get(ui.URL + url)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != code {
			t.Errorf("GET %s = %d, want %d", url, resp.StatusCode, code)
		}
	}
	// situation not in the pack: the TTS fallback text is used instead
	a.say("Hòa!", "", audio.PrioTop, "", 0, line{sit: audio.SitDraw})
	if st := a.Audio.Status(); st.PackLines != 2 {
		t.Fatalf("status %+v", st)
	}

	// turning the pack off in config unloads it
	cfg := a.cfg.Get()
	cfg.Voicepack = false
	if err := a.cfg.Set(cfg); err != nil {
		t.Fatal(err)
	}
	a.applyVoice(a.cfg.Get())
	if a.Audio.Pack() != nil {
		t.Fatal("pack still loaded")
	}
}
