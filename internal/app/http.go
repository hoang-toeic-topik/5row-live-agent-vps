package app

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/coder/websocket"

	"github.com/caroarena/5row_tiktok_live/internal/audio"
	"github.com/caroarena/5row_tiktok_live/internal/config"
)

// Handler serves the operator UI (/), the overlay (/overlay) and the local
// JSON API (/api/...). It only answers loopback Host headers (DNS-rebinding
// guard) and state-changing calls need the X-5row header (a cross-site page
// cannot send it without a CORS preflight, which we never allow).
func (a *App) Handler(web fs.FS) http.Handler {
	mux := http.NewServeMux()
	page := func(name string) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			b, err := fs.ReadFile(web, name)
			if err != nil {
				http.Error(w, "missing page", 500)
				return
			}
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Header().Set("Cache-Control", "no-store")
			w.Write(b)
		}
	}
	mux.HandleFunc("GET /{$}", page("index.html"))
	mux.HandleFunc("GET /overlay", page("overlay.html"))
	assets := http.StripPrefix("/overlay/", http.FileServerFS(web))
	mux.HandleFunc("GET /overlay/assets/{name}", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "max-age=3600")
		assets.ServeHTTP(w, r)
	})
	mux.HandleFunc("GET /overlay/events", a.Hub.ServeSSE)
	mux.HandleFunc("POST /overlay/audio-done", a.Hub.ServeAudioDone)
	mux.HandleFunc("GET /media/clip/{name}", func(w http.ResponseWriter, r *http.Request) {
		serveFile(w, r, a.cfg.Get().AudioDir, r.PathValue("name"))
	})
	mux.HandleFunc("GET /media/vp/{voice}/{name}", func(w http.ResponseWriter, r *http.Request) {
		v := r.PathValue("voice")
		if v != audio.VoiceNam && v != audio.VoiceNu {
			http.NotFound(w, r)
			return
		}
		rel := v + "/" + r.PathValue("name")
		vp := a.Audio.Pack()
		if !vp.HasClip(rel) {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Cache-Control", "max-age=3600")
		http.ServeFileFS(w, r, vp.FS, rel)
	})
	mux.HandleFunc("GET /media/tts/{name}", func(w http.ResponseWriter, r *http.Request) {
		serveFile(w, r, filepath.Join(a.opt.ConfigDir, "tts-cache"), r.PathValue("name"))
	})

	mux.HandleFunc("GET /api/status", func(w http.ResponseWriter, r *http.Request) { writeJSON(w, 200, a.Status()) })
	mux.HandleFunc("GET /api/logs", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, map[string]any{"lines": a.logs.tail(150)})
	})
	mux.HandleFunc("GET /api/overlay-state", func(w http.ResponseWriter, r *http.Request) { writeJSON(w, 200, a.overlayState()) })
	mux.HandleFunc("GET /api/config", func(w http.ResponseWriter, r *http.Request) { writeJSON(w, 200, a.cfg.Get()) })
	mux.HandleFunc("PUT /api/config", func(w http.ResponseWriter, r *http.Request) {
		var c config.Config
		if !readJSON(w, r, &c) {
			return
		}
		if err := a.cfg.Set(c); err != nil {
			fail(w, 500, err)
			return
		}
		c = a.cfg.Get()
		a.Audio.Configure(a.audioSettings(c))
		a.applyVoice(c)
		a.Logf("config saved")
		a.publishState()
		writeJSON(w, 200, c)
	})
	mux.HandleFunc("POST /api/token", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Token string `json:"token"`
		}
		if !readJSON(w, r, &in) {
			return
		}
		if err := a.secrets.Set(secretToken, in.Token); err != nil {
			fail(w, 500, err)
			return
		}
		a.Logf("agent token updated")
		go a.heartbeatOnce(context.Background())
		writeJSON(w, 200, map[string]any{"tokenMask": maskToken(strings.TrimSpace(in.Token))})
	})
	mux.HandleFunc("POST /api/elevenlabs-key", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Key string `json:"key"`
		}
		if !readJSON(w, r, &in) {
			return
		}
		if err := a.secrets.Set(secretElevenLabs, in.Key); err != nil {
			fail(w, 500, err)
			return
		}
		a.Logf("ElevenLabs key updated")
		writeJSON(w, 200, map[string]any{"ok": true})
	})
	mux.HandleFunc("POST /api/test-connection", func(w http.ResponseWriter, r *http.Request) {
		a.heartbeatOnce(r.Context())
		st := a.Status()
		out := map[string]any{"backend": st.Backend, "serverSettings": st.ServerSet}
		ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
		defer cancel()
		if c, _, err := websocket.Dial(ctx, a.cfg.Get().TikFinityURL, nil); err != nil {
			out["tikfinity"] = map[string]any{"ok": false, "error": err.Error()}
		} else {
			c.Close(websocket.StatusNormalClosure, "")
			out["tikfinity"] = map[string]any{"ok": true}
		}
		writeJSON(w, 200, out)
	})
	act := func(path string, f func(r *http.Request) error) {
		mux.HandleFunc("POST "+path, func(w http.ResponseWriter, r *http.Request) {
			if err := f(r); err != nil {
				fail(w, 409, err)
				return
			}
			writeJSON(w, 200, a.Status())
		})
	}
	act("/api/sim/start", func(*http.Request) error { return a.Start(ModeSimulator) })
	act("/api/sim/stop", func(*http.Request) error {
		if a.Mode() != ModeSimulator {
			return fmt.Errorf("simulator is not running")
		}
		a.Stop("simulator stopped")
		return nil
	})
	act("/api/agent/start", func(*http.Request) error { return a.Start(ModeReal) })
	act("/api/agent/stop", func(*http.Request) error {
		if a.Mode() != ModeReal {
			return fmt.Errorf("real mode is not running")
		}
		a.Stop("agent stopped")
		return nil
	})
	act("/api/look", func(r *http.Request) error {
		var in struct {
			Theme     string `json:"theme"`
			Numbering string `json:"numbering"`
			CamSlot   *bool  `json:"camSlot"`
			CamLive   *bool  `json:"camLive"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 1<<10)).Decode(&in); err != nil {
			return err
		}
		c := a.cfg.Get()
		if in.Theme != "" {
			c.BoardTheme = in.Theme
		}
		if in.Numbering != "" {
			c.BoardNumbering = in.Numbering
		}
		if in.CamSlot != nil {
			c.CamSlot = *in.CamSlot
		}
		if in.CamLive != nil {
			c.CamLive = *in.CamLive
		}
		if err := a.cfg.Set(c); err != nil {
			return err
		}
		g := a.cfg.Get()
		a.Logf("board look: %s, %s, camera slot %v (webcam %v)", g.BoardTheme, g.BoardNumbering, g.CamSlot, g.CamLive)
		a.publishState()
		return nil
	})
	act("/api/overlay/open", func(*http.Request) error { return a.OpenOverlayWindow() })
	act("/api/emergency-stop", func(*http.Request) error { a.EmergencyStop(); return nil })
	act("/api/session/reset", func(*http.Request) error { a.ResetSession(); return nil })
	act("/api/sim/event", func(r *http.Request) error {
		var in struct {
			Event string         `json:"event"`
			Data  map[string]any `json:"data"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(nil, r.Body, 1<<16)).Decode(&in); err != nil {
			return err
		}
		if a.Mode() != ModeSimulator {
			return fmt.Errorf("start the simulator first")
		}
		if in.Event == "" {
			return fmt.Errorf("event is required")
		}
		a.Sim.Send(in.Event, in.Data)
		return nil
	})
	act("/api/sim/scenario", func(r *http.Request) error {
		var in struct {
			Action string `json:"action"`
			StepMs int    `json:"stepMs"`
		}
		_ = json.NewDecoder(http.MaxBytesReader(nil, r.Body, 4096)).Decode(&in)
		if in.Action == "stop" {
			a.Sim.StopScenario()
			return nil
		}
		if a.Mode() != ModeSimulator {
			return fmt.Errorf("start the simulator first")
		}
		return a.Sim.RunScenario(a, time.Duration(in.StepMs)*time.Millisecond)
	})
	act("/api/sim/connection", func(r *http.Request) error {
		var in struct {
			Connected bool `json:"connected"`
		}
		_ = json.NewDecoder(http.MaxBytesReader(nil, r.Body, 4096)).Decode(&in)
		a.Sim.SetConnected(in.Connected)
		return nil
	})
	act("/api/audio/test", func(r *http.Request) error {
		var in struct {
			Text string `json:"text"`
		}
		_ = json.NewDecoder(http.MaxBytesReader(nil, r.Body, 4096)).Decode(&in)
		if in.Text == "" {
			in.Text = "Xin chào, đây là 5Row. Kiểm tra âm thanh."
		}
		if a.Audio.Muted() {
			return fmt.Errorf("audio is muted")
		}
		c := a.cfg.Get()
		if audio.HasBadWord(in.Text, c.BadWords) {
			return fmt.Errorf("text blocked by the word filter")
		}
		a.Audio.Enqueue(audio.Item{Text: in.Text, Priority: audio.PrioTop}, 0)
		return nil
	})
	act("/api/audio/line", func(r *http.Request) error {
		// Operator test of one voice-pack situation with sample names/cell.
		var in struct {
			Situation string `json:"situation"`
			Side      string `json:"side"`
		}
		_ = json.NewDecoder(http.MaxBytesReader(nil, r.Body, 4096)).Decode(&in)
		if a.Audio.Muted() {
			return fmt.Errorf("audio is muted")
		}
		if a.Audio.Pack() == nil {
			return fmt.Errorf("no voice pack installed in <audio dir>/voicepack")
		}
		if in.Side != "x" && in.Side != "o" {
			in.Side = ""
		}
		if !a.say("", "", audio.PrioTop, "", 0, line{sit: in.Situation, side: in.Side, vars: sampleVars()}) {
			return fmt.Errorf("no usable line for %q", in.Situation)
		}
		return nil
	})
	act("/api/audio/mute", func(r *http.Request) error {
		var in struct {
			Muted bool `json:"muted"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(nil, r.Body, 4096)).Decode(&in); err != nil {
			return err
		}
		a.Audio.SetMuted(in.Muted)
		if in.Muted {
			a.Hub.Publish("audioStop", map[string]any{}, false)
		}
		c := a.cfg.Get()
		c.Muted = in.Muted
		if err := a.cfg.Set(c); err != nil {
			return err
		}
		a.publishState() // the overlay silences / resumes the music too
		return nil
	})
	act("/api/audio/music", func(r *http.Request) error {
		var in struct {
			On     *bool `json:"on"`
			Volume *int  `json:"volume"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(nil, r.Body, 4096)).Decode(&in); err != nil {
			return err
		}
		c := a.cfg.Get()
		if in.On != nil {
			c.Music = *in.On
		}
		if in.Volume != nil {
			c.MusicVolume = *in.Volume
		}
		if err := a.cfg.Set(c); err != nil {
			return err
		}
		g := a.cfg.Get()
		a.Logf("background music: on=%v volume=%d%% file=%q", g.Music, g.MusicVolume, g.MusicFile)
		a.publishState()
		return nil
	})
	return guard(mux)
}

func guard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host, _, err := net.SplitHostPort(r.Host)
		if err != nil {
			host = r.Host
		}
		if host != "127.0.0.1" && host != "localhost" && host != "::1" && host != "[::1]" {
			http.Error(w, "forbidden host", http.StatusForbidden)
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			if r.Header.Get("X-5row") != "1" {
				http.Error(w, "missing X-5row header", http.StatusForbidden)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

func serveFile(w http.ResponseWriter, r *http.Request, dir, name string) {
	name = filepath.Base(name)
	if name == "." || name == "/" || strings.HasPrefix(name, ".") {
		http.NotFound(w, r)
		return
	}
	p := filepath.Join(dir, name)
	if st, err := os.Stat(p); err != nil || st.IsDir() {
		http.NotFound(w, r)
		return
	}
	http.ServeFile(w, r, p)
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func fail(w http.ResponseWriter, code int, err error) {
	writeJSON(w, code, map[string]any{"error": err.Error()})
}

func readJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(v); err != nil {
		fail(w, 400, err)
		return false
	}
	return true
}
