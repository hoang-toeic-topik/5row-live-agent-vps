package app

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/caroarena/5row_tiktok_live/internal/config"
)

func TestMusicState(t *testing.T) {
	c := config.Default()
	c.AudioDir = t.TempDir()
	m := musicState(c)
	if !m.On || m.URL != "/overlay/assets/nhac-nen-dan-tranh.mp3" || m.Volume != 0.4 || m.Duck != 0.4*0.25 {
		t.Fatalf("default %+v", m)
	}
	c.MusicFile = "nhac co.mp3" // not there yet: keep the built-in loop
	if musicState(c).URL != "/overlay/assets/nhac-nen-dan-tranh.mp3" {
		t.Fatal("missing file must fall back to the built-in loop")
	}
	if err := os.WriteFile(filepath.Join(c.AudioDir, "nhac co.mp3"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if u := musicState(c).URL; u != "/media/clip/nhac%20co.mp3" {
		t.Fatalf("custom url %q", u)
	}
	c.Muted = true
	if musicState(c).On {
		t.Fatal("mute silences the music")
	}
	c.Muted, c.Music = false, false
	if musicState(c).On {
		t.Fatal("music off")
	}
	s := config.Config{MusicVolume: 300, MusicDuck: -5, MusicFile: "../../secret/.x"}.Sanitised()
	if s.MusicVolume != 100 || s.MusicDuck != 0 || s.MusicFile != "" {
		t.Fatalf("sanitised %+v", s)
	}
	if s := (config.Config{MusicFile: `sub/bgm.ogg`}).Sanitised(); s.MusicFile != "bgm.ogg" {
		t.Fatalf("music file %q", s.MusicFile)
	}
}
