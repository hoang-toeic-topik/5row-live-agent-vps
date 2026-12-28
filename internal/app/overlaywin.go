package app

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sync"
	"time"
)

// OverlayWindow opens the overlay in its own Chrome/Edge app window with
// --autoplay-policy=no-user-gesture-required, so voice lines and music play
// without anyone clicking the page (TikTok LIVE Studio then captures that
// window and the desktop audio). It uses its own --user-data-dir under the
// config dir, so the operator's normal browser profile is never touched.
// No sandbox or other security switches are changed.
type OverlayWindow struct {
	URL     string // http://127.0.0.1:19190/overlay
	DataDir string // <configDir>/overlay-browser
	Logf    func(string, ...any)

	// Find and Start are swapped in tests (nothing is executed there).
	Find  func() (string, error)
	Start func(bin string, args []string) (wait func() error, err error)

	mu         sync.Mutex
	running    bool
	lastLaunch time.Time
	stopped    bool
}

// ErrNoBrowser: neither Chrome nor Edge was found.
var ErrNoBrowser = errors.New("no Chrome or Edge found for the overlay window")

// relaunchAfter: an overlay window that exits by itself (crash, closed by
// hand) is reopened, but not more often than this.
const relaunchAfter = 60 * time.Second

func (w *OverlayWindow) logf(f string, a ...any) {
	if w.Logf != nil {
		w.Logf(f, a...)
	}
}

// Args are the browser switches (exported for the tests and the README).
func (w *OverlayWindow) Args() []string {
	return []string{
		"--app=" + w.URL,
		"--autoplay-policy=no-user-gesture-required",
		"--user-data-dir=" + w.DataDir,
		"--no-first-run",
		"--no-default-browser-check",
		"--window-size=608,1080",
		"--window-position=0,0",
	}
}

// Open launches the window unless one we started is still running.
// keepAlive: reopen it (at most once per relaunchAfter) when it exits.
func (w *OverlayWindow) Open(keepAlive bool) error {
	w.mu.Lock()
	if w.running {
		w.mu.Unlock()
		return nil
	}
	find, start := w.Find, w.Start
	if find == nil {
		find = findOverlayBrowser
	}
	if start == nil {
		start = startProcess
	}
	bin, err := find()
	if err != nil {
		w.mu.Unlock()
		return err
	}
	wait, err := start(bin, w.Args())
	if err != nil {
		w.mu.Unlock()
		return err
	}
	w.running, w.lastLaunch, w.stopped = true, time.Now(), false
	w.mu.Unlock()
	w.logf("overlay window: %s %s (sound plays without a click)", filepath.Base(bin), w.URL)
	go func() {
		err := wait()
		w.mu.Lock()
		w.running = false
		stopped, since := w.stopped, time.Since(w.lastLaunch)
		w.mu.Unlock()
		if stopped || !keepAlive {
			return
		}
		if err != nil {
			w.logf("overlay window exited: %v", err)
		} else {
			w.logf("overlay window closed")
		}
		if since < relaunchAfter {
			time.Sleep(relaunchAfter - since)
		}
		w.mu.Lock()
		stopped = w.stopped
		w.mu.Unlock()
		if !stopped {
			if err := w.Open(keepAlive); err != nil {
				w.logf("overlay window: %v", err)
			}
		}
	}()
	return nil
}

// Stop turns off the keep-alive (the window itself is left to the user).
func (w *OverlayWindow) Stop() {
	w.mu.Lock()
	w.stopped = true
	w.mu.Unlock()
}

// Running reports whether a window we started is open.
func (w *OverlayWindow) Running() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.running
}

func startProcess(bin string, args []string) (func() error, error) {
	cmd := exec.Command(bin, args...)
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	return cmd.Wait, nil
}

// overlayBrowserCandidates lists where Chrome / Edge live on this OS.
func overlayBrowserCandidates(goos string, env func(string) string) []string {
	if goos != "windows" {
		return nil // PATH lookup below
	}
	var out []string
	for _, base := range []string{env("ProgramFiles"), env("ProgramFiles(x86)"), env("LOCALAPPDATA")} {
		if base != "" {
			out = append(out, filepath.Join(base, "Google", "Chrome", "Application", "chrome.exe"))
		}
	}
	for _, base := range []string{env("ProgramFiles(x86)"), env("ProgramFiles")} {
		if base != "" {
			out = append(out, filepath.Join(base, "Microsoft", "Edge", "Application", "msedge.exe"))
		}
	}
	return out
}

func findOverlayBrowser() (string, error) {
	for _, p := range overlayBrowserCandidates(runtime.GOOS, os.Getenv) {
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return p, nil
		}
	}
	if runtime.GOOS != "windows" {
		for _, n := range []string{"google-chrome", "google-chrome-stable", "chromium", "chromium-browser", "microsoft-edge"} {
			if p, err := exec.LookPath(n); err == nil {
				return p, nil
			}
		}
	}
	return "", ErrNoBrowser
}
