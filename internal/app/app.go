// Package app wires sources (TikFinity / simulator), the game controller,
// the backend client, audio and the overlay together, and serves the
// operator UI.
package app

import (
	"context"
	"errors"
	"fmt"
	"log"
	"math/rand"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/caroarena/5row_tiktok_live/internal/api"
	"github.com/caroarena/5row_tiktok_live/internal/audio"
	"github.com/caroarena/5row_tiktok_live/internal/config"
	"github.com/caroarena/5row_tiktok_live/internal/game"
	"github.com/caroarena/5row_tiktok_live/internal/overlay"
	"github.com/caroarena/5row_tiktok_live/internal/secret"
	"github.com/caroarena/5row_tiktok_live/internal/sim"
	"github.com/caroarena/5row_tiktok_live/internal/tikfinity"
	"github.com/caroarena/5row_tiktok_live/voicepack"
)

// Version is reported in the heartbeat and the UI; main sets it from the
// build (-ldflags "-X main.version=…").
var Version = "0.1.0-dev"

const (
	ModeIdle      = "idle"
	ModeSimulator = "simulator"
	ModeReal      = "real"

	secretToken      = "agent_token"
	secretElevenLabs = "elevenlabs_api_key"
)

// Options set from the command line.
type Options struct {
	ConfigDir     string
	APIOverride   string // e.g. the built-in fake backend (not persisted)
	TokenOverride string
	TickEvery     time.Duration // controller poll (default 700 ms)
	HBEvery       time.Duration // heartbeat (default 5 s)
	Quiet         bool
}

type App struct {
	opt     Options
	cfg     *config.Store
	secrets secret.Store
	Hub     *overlay.Hub
	Audio   *audio.Manager
	Sim     *sim.Simulator
	tik     *tikfinity.Client
	dedup   *tikfinity.Dedup
	board   *game.Board
	logs    *ringLog

	mu          sync.Mutex
	mode        string
	sessionID   string
	simConn     bool // simulated TikFinity connection
	roomState   string
	match       *api.View
	soloSince   time.Time
	champion    game.Viewer // winner stays on (king of the hill); empty = none
	nextTryAt   time.Time
	lastErr     string
	lastErrAt   time.Time
	hbAt        time.Time
	hbOK        bool
	hbErr       string
	latencyMs   int64
	srvSettings api.Settings
	clockOffset int64 // serverTime - local ms
	top         []api.ScoreRow
	local       map[string]*api.ScoreRow
	wins        map[string]*WinRow // session "top players" (wins), by player id
	lastPromo   time.Time
	pending     []api.Event
	droppedEv   int64
	sentEv      int64
	dupEv       int64
	ctrlCancel  context.CancelFunc
	ctrlDone    chan struct{}
	lastWaitPub string
	lb          leaderState

	clock      func() time.Time // tests; nil = time.Now
	onSpeak    func(audio.Item) // tests: every line handed to the audio queue
	warnedTurn string           // match/version already warned about the turn timer

	eventCount atomic.Int64
	actions    chan func(context.Context)

	ow *OverlayWindow // nil until SetupOverlayWindow
}

func New(opt Options) (*App, error) {
	if opt.ConfigDir == "" {
		d, err := config.Dir()
		if err != nil {
			return nil, err
		}
		opt.ConfigDir = d
	}
	if opt.TickEvery == 0 {
		opt.TickEvery = 700 * time.Millisecond
	}
	if opt.HBEvery == 0 {
		opt.HBEvery = 5 * time.Second
	}
	if err := os.MkdirAll(opt.ConfigDir, 0o700); err != nil {
		return nil, err
	}
	cs, err := config.Open(filepath.Join(opt.ConfigDir, "config.json"))
	if err != nil {
		return nil, err
	}
	a := &App{
		opt: opt, cfg: cs, secrets: secret.Store{Dir: opt.ConfigDir},
		Hub: overlay.NewHub(), dedup: tikfinity.NewDedup(8192), logs: newRingLog(300, opt.Quiet),
		mode: ModeIdle, simConn: true, roomState: tikfinity.RoomUnknown,
		local: map[string]*api.ScoreRow{}, wins: map[string]*WinRow{}, actions: make(chan func(context.Context), 64),
	}
	c := cs.Get()
	a.board = game.NewBoard(time.Duration(c.PresenceMinutes) * time.Minute)
	a.sessionID = newSessionID("idle")
	a.tik = &tikfinity.Client{Handle: func(b []byte) { a.HandleFrame(ModeReal, b) }, Logf: a.Logf}
	a.Sim = &sim.Simulator{Logf: a.Logf}
	a.Sim.Emit = func(b []byte) { a.HandleFrame(ModeSimulator, b) }
	a.Sim.SetConnected = func(v bool) {
		a.mu.Lock()
		a.simConn = v
		a.mu.Unlock()
		a.Logf("sim: tikfinity connected=%v", v)
	}
	a.Hub.AudioDone = func(id string) { a.Audio.Done(id) }
	a.Audio = audio.NewManager(a.audioSettings(c))
	a.Audio.Logf = a.Logf
	a.Audio.System = audio.System{}
	a.Audio.ElevenLabs = &audio.ElevenLabs{
		Key:      a.elevenKey,
		VoiceID:  os.Getenv("ELEVENLABS_VOICE_ID"),
		Model:    envOr("ELEVENLABS_MODEL_ID", "eleven_multilingual_v2"),
		Language: os.Getenv("ELEVENLABS_LANGUAGE_CODE"),
	}
	a.Audio.Play = func(c audio.Cue) int { return a.Hub.PublishAudio(c) }
	a.applyVoice(c)
	return a, nil
}

func maskToken(t string) string { return secret.Mask(t) }
func secretBackend() string     { return secret.Backend() }

func envOr(k, d string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return d
}

func (a *App) elevenKey() string {
	if v := os.Getenv("ELEVENLABS_API_KEY"); v != "" {
		return v
	}
	v, _ := a.secrets.Get(secretElevenLabs)
	return v
}

func (a *App) audioSettings(c config.Config) audio.Settings {
	return audio.Settings{
		Muted: c.Muted, Volume: c.Volume, Rate: c.Rate, Voice: c.Voice,
		Gap: time.Duration(c.AudioGapMs) * time.Millisecond, MaxAge: time.Duration(c.AudioMaxAgeSec) * time.Second,
		QueueMax: c.AudioQueueLimit, AudioDir: c.AudioDir, CacheDir: filepath.Join(a.opt.ConfigDir, "tts-cache"),
		TTSMode: c.TTS, BadWords: c.BadWords,
		NameSpeakers: map[string]string{audio.VoiceNam: c.PiperSpeakerNam, audio.VoiceNu: c.PiperSpeakerNu},
	}
}

// applyVoice (re)loads the voice pack and the Piper name voice from config;
// called at start and whenever the config is saved.
func (a *App) applyVoice(c config.Config) {
	bin, args, model := c.PiperPath, c.PiperArgs, c.PiperModel
	if bin == "" || model == "" {
		dirs := []string{filepath.Join(c.AudioDir, "piper")}
		if exe, err := os.Executable(); err == nil {
			dirs = append(dirs, filepath.Join(filepath.Dir(exe), "piper")) // install.ps1 -WithPiper layout
		}
		for _, d := range dirs {
			fb, fa, fm := audio.FindPiper(d)
			if fb == "" && fm == "" {
				continue
			}
			if bin == "" && fb != "" {
				bin = fb
				if len(args) == 0 {
					args = fa
				}
			}
			if model == "" {
				model = fm
			}
			if bin != "" && model != "" {
				break
			}
		}
	}
	a.Audio.Names = &audio.Piper{Bin: bin, Args: args, Model: model}
	if !c.Voicepack {
		a.Audio.SetPack(nil)
		return
	}
	// a pack in <audioDir>/voicepack overrides the one embedded in the exe
	dir := filepath.Join(c.AudioDir, "voicepack")
	label, load := dir, func() (*audio.Voicepack, error) { return audio.LoadVoicepack(dir) }
	if _, err := os.Stat(filepath.Join(dir, "manifest.json")); err != nil {
		label, load = "embedded", func() (*audio.Voicepack, error) { return audio.LoadVoicepackFS(voicepack.FS(), "embedded") }
	}
	if old := a.Audio.Pack(); old != nil && old.Dir == label {
		old.SetBadWords(c.BadWords)
		return // already loaded; restart the agent after replacing the pack files
	}
	vp, err := load()
	if err != nil {
		a.Logf("voicepack: %v (using TTS)", err)
		a.Audio.SetPack(nil)
		return
	}
	vp.SetBadWords(c.BadWords)
	a.Audio.SetPack(vp)
	a.Logf("voicepack: %d lines (%s); names: %s", vp.Lines(), label, a.Audio.Status().NameTTS)
}

// Run starts the background loops (heartbeat, event flusher, audio).
func (a *App) Run(ctx context.Context) {
	go a.Audio.Run(ctx)
	go a.heartbeatLoop(ctx)
	go a.flushLoop(ctx)
	a.publishState()
}

// --- logging ---

func (a *App) Logf(f string, args ...any) { a.logs.add(fmt.Sprintf(f, args...)) }

func (a *App) setErr(err error) {
	if err == nil {
		return
	}
	a.mu.Lock()
	a.lastErr = err.Error()
	a.lastErrAt = time.Now()
	a.mu.Unlock()
	a.Logf("error: %v", err)
}

type ringLog struct {
	mu    sync.Mutex
	lines []string
	max   int
	quiet bool
}

func newRingLog(n int, quiet bool) *ringLog { return &ringLog{max: n, quiet: quiet} }

func (r *ringLog) add(s string) {
	line := time.Now().Format("15:04:05.000") + " " + s
	if !r.quiet {
		log.Print(s)
	}
	r.mu.Lock()
	r.lines = append(r.lines, line)
	if len(r.lines) > r.max {
		r.lines = r.lines[len(r.lines)-r.max:]
	}
	r.mu.Unlock()
}

func (r *ringLog) tail(n int) []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	if n > len(r.lines) {
		n = len(r.lines)
	}
	return append([]string(nil), r.lines[len(r.lines)-n:]...)
}

// --- connection ---

func (a *App) apiURL() string {
	if a.opt.APIOverride != "" {
		return a.opt.APIOverride
	}
	return a.cfg.Get().APIBaseURL
}

func (a *App) token() string {
	if a.opt.TokenOverride != "" {
		return a.opt.TokenOverride
	}
	t, err := a.secrets.Get(secretToken)
	if err != nil {
		a.Logf("secret: cannot read token: %v", err)
	}
	return t
}

func (a *App) client() *api.Client { return api.New(a.apiURL(), a.token()) }

// IsLocalURL: localhost / loopback backends are safe for the simulator.
func IsLocalURL(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	h := u.Hostname()
	return h == "localhost" || h == "::1" || strings.HasPrefix(h, "127.")
}

// --- modes ---

func newSessionID(prefix string) string {
	return fmt.Sprintf("%s-%s-%04x", prefix, time.Now().Format("20060102-1504"), rand.Intn(1<<16))
}

// Start switches to simulator or real mode. The modes exclude each other.
func (a *App) Start(mode string) error {
	if mode != ModeSimulator && mode != ModeReal {
		return fmt.Errorf("bad mode %q", mode)
	}
	a.mu.Lock()
	cur := a.mode
	a.mu.Unlock()
	if cur == mode {
		return nil
	}
	if cur != ModeIdle {
		return fmt.Errorf("stop %s mode first (simulator and real mode are mutually exclusive)", cur)
	}
	if a.token() == "" {
		return errors.New("no agent token configured")
	}
	if mode == ModeSimulator && !IsLocalURL(a.apiURL()) && !a.cfg.Get().SimulatorAllowRemote {
		return errors.New("simulator refuses a non-local backend unless 'simulator allowed on remote (sandbox token)' is enabled")
	}
	prefix := "live"
	if mode == ModeSimulator {
		prefix = "sim"
	}
	a.mu.Lock()
	a.mode = mode
	a.sessionID = newSessionID(prefix)
	a.simConn = true
	a.roomState = tikfinity.RoomUnknown
	a.lastErr = ""
	a.mu.Unlock()
	a.dedup.Reset()
	if mode == ModeReal {
		a.tik.URL = a.cfg.Get().TikFinityURL
		a.tik.Start()
	}
	a.startController()
	a.Logf("mode: %s started (session %s)", mode, a.Session())
	a.publishState()
	go a.heartbeatOnce(context.Background())
	return nil
}

// Stop returns to idle: ends the current match, stops sources.
func (a *App) Stop(reason string) {
	a.Sim.StopScenario()
	a.tik.Stop()
	a.stopController()
	a.endMatch(reason, true)
	a.mu.Lock()
	prev := a.mode
	a.mode = ModeIdle
	a.champion = game.Viewer{}
	a.mu.Unlock()
	a.resetLeader()
	a.Audio.Clear()
	if prev != ModeIdle {
		a.Logf("mode: %s stopped (%s)", prev, reason)
	}
	a.publishState()
	go a.heartbeatOnce(context.Background())
}

// EmergencyStop: end match, mute audio, stop all sources.
func (a *App) EmergencyStop() {
	a.Audio.SetMuted(true)
	a.Hub.Publish("audioStop", map[string]any{}, false)
	c := a.cfg.Get()
	c.Muted = true
	_ = a.cfg.Set(c)
	a.Stop("emergency stop")
	a.toast("stop", "Tạm dừng")
	a.Logf("EMERGENCY STOP")
}

// ResetSession: new session id, empty queue and leaderboard, end match.
func (a *App) ResetSession() {
	a.endMatch("session reset", true)
	a.resetLeader()
	a.dedup.Reset()
	a.Audio.Clear()
	a.mu.Lock()
	prefix := "idle"
	switch a.mode {
	case ModeSimulator:
		prefix = "sim"
	case ModeReal:
		prefix = "live"
	}
	a.sessionID = newSessionID(prefix)
	a.top = nil
	a.local = map[string]*api.ScoreRow{}
	a.wins = map[string]*WinRow{}
	a.pending = nil
	a.match = nil
	a.champion = game.Viewer{}
	a.mu.Unlock()
	a.Logf("session reset → %s", a.Session())
	a.publishState()
}

func (a *App) Session() string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.sessionID
}

func (a *App) Mode() string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.mode
}

// endMatch cancels a PLAYING match and releases it.
func (a *App) endMatch(reason string, release bool) {
	a.mu.Lock()
	m := a.match
	a.mu.Unlock()
	if m == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	cl := a.client()
	if m.Status == api.StatusPlaying {
		if _, err := cl.End(ctx, m.ID, reason); err != nil {
			a.setErr(fmt.Errorf("end match: %w", err))
		}
	}
	if release {
		if err := cl.Release(ctx, m.ID); err != nil && api.Code(err) != "TIKTOK_MATCH_NOT_FOUND" {
			a.Logf("release: %v", err)
		}
		a.mu.Lock()
		a.match = nil
		a.mu.Unlock()
	}
}

// --- frames & events ---

// HandleFrame is the single handler for TikFinity and simulator frames.
func (a *App) HandleFrame(source string, raw []byte) {
	a.mu.Lock()
	mode, simConn := a.mode, a.simConn
	a.mu.Unlock()
	if mode != source {
		return // the inactive source is ignored (modes are exclusive)
	}
	if source == ModeSimulator && !simConn {
		return // simulated TikFinity outage: frames are lost, like a real disconnect
	}
	r, err := tikfinity.Parse(raw)
	if err != nil {
		a.Logf("%v", err)
		return
	}
	if r.Room != "" {
		a.mu.Lock()
		a.roomState = r.Room
		a.mu.Unlock()
		return
	}
	if r.Event == nil {
		return
	}
	if a.dedup.Seen(r.Event.ID) {
		a.mu.Lock()
		a.dupEv++
		a.mu.Unlock()
		a.Logf("dup %s ignored", r.Event.ID)
		return
	}
	a.eventCount.Add(1)
	a.handleEvent(*r.Event)
}

func (a *App) handleEvent(e tikfinity.Event) {
	c := a.cfg.Get()
	pid := "tt:" + e.UserID
	pts := game.Points(c.Points, e)
	a.queueEvent(api.Event{ID: e.ID, Type: e.Type, UserID: pid, Name: e.Name, Points: pts}, pts)
	say := audio.SpeakableName(e.Name, c.BadWords)
	shown := boardName(e.Name, c.BadWords)
	answered := a.boardEvent(e, pid, shown, pts)
	cool := func(s int) time.Duration { return time.Duration(s) * time.Second }
	switch e.Type {
	case tikfinity.TypeJoin:
		a.say(audio.Fill(c.Templates.Welcome, map[string]string{"username": say}), "", audio.PrioLow, "welcome", cool(c.WelcomeCooldownSec),
			line{sit: audio.SitWelcome, vars: audio.Vars{Name: audio.Who{Name: shown}}})
	case tikfinity.TypeLike:
		a.toast("like", fmt.Sprintf("%s ♥ ×%d", shown, e.Likes))
	case tikfinity.TypeGift:
		gift := e.GiftName
		if gift == "" || audio.HasBadWord(gift, c.BadWords) {
			gift = "quà"
		}
		a.toast("gift", fmt.Sprintf("%s tặng %s ×%d (+%d điểm)", shown, gift, e.Repeat, pts))
		a.Audio.Enqueue(audio.Item{Clip: c.AudioClips["gift"], Priority: audio.PrioNormal}, 0)
		a.say(audio.Fill(c.Templates.ThankGift, map[string]string{"username": say, "gift": gift}), "", audio.PrioNormal, "thank:"+pid, cool(c.ThankCooldownSec),
			line{sit: audio.SitThanksGift, vars: audio.Vars{Name: audio.Who{Name: shown}}})
	case tikfinity.TypeShare:
		// thanked in batches (boardTick), never one line per share
		a.toast(e.Type, shown+" đã chia sẻ")
	case tikfinity.TypeFollow:
		a.toast(e.Type, shown+" đã follow")
		a.say(audio.Fill(c.Templates.ThankShare, map[string]string{"username": say}), "", audio.PrioLow, "thank:"+pid, cool(c.ThankCooldownSec),
			line{sit: audio.SitFollow, vars: audio.Vars{Name: audio.Who{Name: shown}}})
	case tikfinity.TypeComment:
		if game.IsPlayCommand(e.Comment) {
			if !answered {
				a.readyUp(game.Viewer{ID: pid, Name: shown}, say)
			}
			return
		}
		parse := game.ParseCell
		if c.BoardNumbering == "cells" {
			parse = game.ParseCellNumbered
		}
		if cell := parse(e.Comment); cell != "" {
			a.submitMove(pid, shown, cell)
		}
	}
}

func displayName(n string, bad []string) string {
	if audio.HasBadWord(n, bad) {
		return "***"
	}
	r := []rune(n)
	if len(r) > 24 {
		r = r[:24]
	}
	return string(r)
}

// WinRow counts session wins for the "top players" panel.
type WinRow struct {
	Name string `json:"name"`
	Wins int    `json:"wins"`
}

func (a *App) queueEvent(e api.Event, pts int) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if pts > 0 {
		row := a.local[e.UserID]
		if row == nil {
			row = &api.ScoreRow{UserID: e.UserID, Name: e.Name}
			a.local[e.UserID] = row
		}
		row.Points += int64(pts)
	}
	if len(a.pending) >= 2000 {
		a.pending = a.pending[1:]
		a.droppedEv++
	}
	a.pending = append(a.pending, e)
}

func (a *App) flushLoop(ctx context.Context) {
	t := time.NewTicker(time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			a.flushEvents(ctx)
		}
	}
}

func (a *App) flushEvents(ctx context.Context) {
	a.mu.Lock()
	if len(a.pending) == 0 || !a.hbOK || a.mode == ModeIdle {
		a.mu.Unlock()
		return
	}
	n := a.srvSettings.MaxEventsPerBatch
	if n <= 0 || n > 200 {
		n = 50
	}
	if n > len(a.pending) {
		n = len(a.pending)
	}
	batch := append([]api.Event(nil), a.pending[:n]...)
	sess := a.sessionID
	a.mu.Unlock()
	cctx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	r, err := a.client().Events(cctx, sess, batch)
	if err != nil {
		a.setErr(fmt.Errorf("events: %w", err))
		return // kept; ids make the retry idempotent
	}
	a.mu.Lock()
	if len(a.pending) >= n && sess == a.sessionID {
		a.pending = a.pending[n:]
	}
	a.sentEv += int64(r.Accepted)
	a.top = r.Top
	a.mu.Unlock()
	a.publishState()
}

func (a *App) toast(kind, text string) {
	a.Hub.Publish("toast", map[string]any{"kind": kind, "text": text, "at": time.Now().UnixMilli()}, false)
}

// SetupOverlayWindow prepares the auto-opened overlay window for the UI on
// addr (host:port). open: launch it now (config overlayWindow and no
// -no-overlay-window flag); it is then kept open (reopened at most once a
// minute if it exits). POST /api/overlay/open (re)opens it on demand.
func (a *App) SetupOverlayWindow(addr string, open bool) {
	a.mu.Lock()
	if a.ow == nil {
		a.ow = &OverlayWindow{URL: "http://" + addr + "/overlay", DataDir: filepath.Join(a.opt.ConfigDir, "overlay-browser"), Logf: a.Logf}
	}
	ow := a.ow
	a.mu.Unlock()
	if open && a.cfg.Get().OverlayWindow {
		if err := ow.Open(true); err != nil {
			a.Logf("overlay window: %v (open %s in LIVE Studio / a browser instead)", err, ow.URL)
		}
	}
}

// OpenOverlayWindow (re)opens the overlay window (operator UI button).
func (a *App) OpenOverlayWindow() error {
	a.mu.Lock()
	ow := a.ow
	a.mu.Unlock()
	if ow == nil {
		return fmt.Errorf("overlay window is not available")
	}
	return ow.Open(true)
}
