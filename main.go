// Command 5row_tiktok_live is the local TikTok LIVE agent for 5Row.online:
// it reads TikFinity (or the simulator), drives temporary matches on the
// backend, and serves the operator UI and the LIVE Studio overlay on
// http://127.0.0.1:19190.
package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"runtime"
	"strings"
	"syscall"
	"time"

	"github.com/caroarena/5row_tiktok_live/internal/app"
	"github.com/caroarena/5row_tiktok_live/internal/fakebackend"
	"github.com/caroarena/5row_tiktok_live/web"
)

// version is set at build time: -ldflags "-X main.version=$(git describe)".
var version = ""

func main() {
	if version != "" {
		app.Version = version
	}
	addr := flag.String("addr", "127.0.0.1:19190", "UI/overlay listen address (loopback only)")
	noBrowser := flag.Bool("no-browser", false, "do not open the operator UI in the browser")
	noOverlayWin := flag.Bool("no-overlay-window", false, "do not open the overlay window (Chrome/Edge app window with sound autoplay); config overlayWindow")
	cfgDir := flag.String("config-dir", "", "config directory (default: <UserConfigDir>/5row_tiktok_live)")
	fake := flag.Bool("fake-backend", false, "run a built-in fake backend (see -fake-addr) and use it (dev/test; nothing leaves this machine)")
	fakeAddr := flag.String("fake-addr", "127.0.0.1:19191", "listen address of the -fake-backend (loopback only)")
	envFile := flag.String("env-file", "", "optional dotenv file with ELEVENLABS_API_KEY / ELEVENLABS_VOICE_ID / ELEVENLABS_MODEL_ID")
	autoSim := flag.Bool("sim", false, "start the simulator immediately")
	showVersion := flag.Bool("version", false, "print the version and exit")
	flag.Parse()
	if *showVersion {
		fmt.Println(app.Version)
		return
	}

	if *envFile != "" {
		if err := loadEnv(*envFile); err != nil {
			log.Fatalf("env file: %v", err)
		}
	}
	host, _, err := net.SplitHostPort(*addr)
	if err != nil || (host != "127.0.0.1" && host != "localhost" && host != "::1") {
		log.Fatalf("-addr must be a loopback address (the overlay is never exposed to the network)")
	}

	opt := app.Options{ConfigDir: *cfgDir}
	if *fake {
		if h, _, err := net.SplitHostPort(*fakeAddr); err != nil || (h != "127.0.0.1" && h != "localhost" && h != "::1") {
			log.Fatalf("-fake-addr must be a loopback address")
		}
		fb := fakebackend.New("ttla_fake_dev_token")
		ln, err := net.Listen("tcp", *fakeAddr)
		if err != nil {
			log.Fatalf("fake backend: %v", err)
		}
		go http.Serve(ln, fb)
		opt.APIOverride = "http://" + ln.Addr().String()
		opt.TokenOverride = "ttla_fake_dev_token"
		log.Printf("fake backend on %s (sandbox)", opt.APIOverride)
	}
	a, err := app.New(opt)
	if err != nil {
		log.Fatalf("init: %v", err)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	a.Run(ctx)

	ln, err := net.Listen("tcp", *addr)
	if err != nil {
		log.Fatalf("listen %s: %v (is another copy running?)", *addr, err)
	}
	srv := &http.Server{Handler: a.Handler(web.FS), ReadHeaderTimeout: 10 * time.Second}
	go func() {
		if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Fatalf("serve: %v", err)
		}
	}()
	ui := "http://" + *addr + "/"
	log.Printf("5row-live-agent %s: operator UI %s, overlay %soverlay", app.Version, ui, ui)
	if *autoSim {
		if err := a.Start(app.ModeSimulator); err != nil {
			log.Printf("simulator: %v", err)
		}
	}
	a.SetupOverlayWindow(*addr, !*noOverlayWin)
	if !*noBrowser {
		openBrowser(ui)
	}
	<-ctx.Done()
	log.Printf("shutting down")
	a.Stop("app exit")
	sctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	srv.Shutdown(sctx)
}

func openBrowser(u string) {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", u)
	case "darwin":
		cmd = exec.Command("open", u)
	default:
		cmd = exec.Command("xdg-open", u)
	}
	if err := cmd.Start(); err != nil {
		log.Printf("open browser: %v (open %s manually)", err, u)
	}
}

// loadEnv sets KEY=VALUE lines into the process env (values never logged).
func loadEnv(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	n := 0
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		k = strings.TrimSpace(strings.TrimPrefix(k, "export "))
		v = strings.Trim(strings.TrimSpace(v), `"'`)
		if os.Getenv(k) == "" {
			os.Setenv(k, v)
			n++
		}
	}
	fmt.Fprintf(os.Stderr, "loaded %d variables from %s\n", n, path)
	return sc.Err()
}
