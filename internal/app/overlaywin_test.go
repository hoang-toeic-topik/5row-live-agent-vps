package app

import (
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func TestOverlayWindowArgs(t *testing.T) {
	w := &OverlayWindow{URL: "http://127.0.0.1:19190/overlay", DataDir: filepath.Join("cfg", "overlay-browser")}
	got := strings.Join(w.Args(), " ")
	for _, want := range []string{
		"--app=http://127.0.0.1:19190/overlay",
		"--autoplay-policy=no-user-gesture-required",
		"--user-data-dir=" + filepath.Join("cfg", "overlay-browser"),
		"--no-first-run", "--no-default-browser-check",
		"--window-size=608,1080", "--window-position=0,0",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("args %q: missing %q", got, want)
		}
	}
	for _, bad := range []string{"--no-sandbox", "--disable-web-security", "--disable-gpu-sandbox", "--remote-debugging"} {
		if strings.Contains(got, bad) {
			t.Errorf("args must not contain %q: %q", bad, got)
		}
	}
}

func TestOverlayWindowOpensOnce(t *testing.T) {
	var mu sync.Mutex
	starts := 0
	exit := make(chan struct{})
	w := &OverlayWindow{
		URL: "http://127.0.0.1:1/overlay", DataDir: "d",
		Find: func() (string, error) { return "/x/chrome", nil },
		Start: func(bin string, args []string) (func() error, error) {
			mu.Lock()
			starts++
			mu.Unlock()
			if bin != "/x/chrome" || len(args) == 0 {
				t.Errorf("start %q %v", bin, args)
			}
			return func() error { <-exit; return nil }, nil
		},
	}
	for i := 0; i < 3; i++ {
		if err := w.Open(true); err != nil {
			t.Fatal(err)
		}
	}
	mu.Lock()
	n := starts
	mu.Unlock()
	if n != 1 || !w.Running() {
		t.Fatalf("starts=%d running=%v, want 1 window", n, w.Running())
	}
	w.Stop() // no relaunch after the exit below
	close(exit)
}

func TestOverlayWindowNoBrowser(t *testing.T) {
	w := &OverlayWindow{Find: func() (string, error) { return "", ErrNoBrowser },
		Start: func(string, []string) (func() error, error) { t.Fatal("must not start"); return nil, nil }}
	if err := w.Open(true); err != ErrNoBrowser {
		t.Fatalf("err=%v", err)
	}
}

func TestOverlayBrowserCandidatesWindows(t *testing.T) {
	env := map[string]string{`ProgramFiles`: `C:\PF`, `ProgramFiles(x86)`: `C:\PF86`, `LOCALAPPDATA`: `C:\LA`}
	c := overlayBrowserCandidates("windows", func(k string) string { return env[k] })
	j := strings.Join(c, "|")
	if !strings.Contains(j, "chrome.exe") || !strings.Contains(j, "msedge.exe") {
		t.Fatalf("candidates %v", c)
	}
	if strings.Index(j, "chrome.exe") > strings.Index(j, "msedge.exe") {
		t.Fatalf("chrome must come before edge: %v", c)
	}
	if len(overlayBrowserCandidates("linux", func(string) string { return "" })) != 0 {
		t.Fatal("linux uses PATH lookup")
	}
}
