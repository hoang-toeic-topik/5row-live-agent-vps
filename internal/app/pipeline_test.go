package app

import (
	"bufio"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/caroarena/5row_tiktok_live/internal/fakebackend"
	"github.com/caroarena/5row_tiktok_live/web"
)

func waitUntil(t *testing.T, d time.Duration, what string, ok func() bool) {
	t.Helper()
	end := time.Now().Add(d)
	for time.Now().Before(end) {
		if ok() {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("timeout waiting for %s", what)
}

func newTestApp(t *testing.T) (*App, *fakebackend.Server, *httptest.Server) {
	return newTestAppWith(t, nil)
}

// newTestAppWith lets a test adjust the app (clock, config) before it runs.
func newTestAppWith(t *testing.T, setup func(*App)) (*App, *fakebackend.Server, *httptest.Server) {
	fb := fakebackend.New("tok")
	fb.Settings.ResultHoldSeconds = 1
	t.Cleanup(fb.Close)
	be := httptest.NewServer(fb)
	t.Cleanup(be.Close)
	a, err := New(Options{ConfigDir: t.TempDir(), APIOverride: be.URL, TokenOverride: "tok",
		TickEvery: 100 * time.Millisecond, HBEvery: 300 * time.Millisecond, Quiet: !testing.Verbose()})
	if err != nil {
		t.Fatal(err)
	}
	c := a.cfg.Get()
	c.TTS = "off"
	c.AIWaitSeconds = 600
	if err := a.cfg.Set(c); err != nil {
		t.Fatal(err)
	}
	a.Audio.Configure(a.audioSettings(a.cfg.Get()))
	if setup != nil {
		setup(a)
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	a.Run(ctx)
	ui := httptest.NewServer(a.Handler(web.FS))
	t.Cleanup(ui.Close)
	return a, fb, ui
}

type sseLog struct {
	mu     sync.Mutex
	counts map[string]int
	data   []string
}

func (l *sseLog) count(ev string) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.counts[ev]
}

func listenSSE(t *testing.T, url string) *sseLog {
	l := &sseLog{counts: map[string]int{}}
	resp, err := http.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { resp.Body.Close() })
	go func() {
		sc := bufio.NewScanner(resp.Body)
		sc.Buffer(make([]byte, 1<<20), 1<<20)
		ev := ""
		for sc.Scan() {
			line := sc.Text()
			if strings.HasPrefix(line, "event: ") {
				ev = strings.TrimPrefix(line, "event: ")
			}
			if strings.HasPrefix(line, "data: ") {
				l.mu.Lock()
				l.counts[ev]++
				if ev == "toast" {
					l.data = append(l.data, strings.TrimPrefix(line, "data: "))
				}
				l.mu.Unlock()
			}
		}
	}()
	return l
}

func TestSimulatorPipelineAgainstFakeBackend(t *testing.T) {
	a, fb, ui := newTestApp(t)
	sse := listenSSE(t, ui.URL+"/overlay/events")
	waitUntil(t, 5*time.Second, "heartbeat", func() bool { return a.Status().Backend["ok"] == true })

	// The operator API requires the X-5row header.
	req, _ := http.NewRequest("POST", ui.URL+"/api/sim/start", nil)
	if resp, err := http.DefaultClient.Do(req); err != nil || resp.StatusCode != 403 {
		t.Fatalf("missing header must be refused: %v %v", err, resp.StatusCode)
	}
	req.Header.Set("X-5row", "1")
	if resp, err := http.DefaultClient.Do(req); err != nil || resp.StatusCode != 200 {
		t.Fatalf("sim start: %v %v", err, resp.StatusCode)
	}
	if err := a.Start(ModeReal); err == nil {
		t.Fatal("real mode must be refused while the simulator runs")
	}
	if err := a.Sim.RunScenario(a, 120*time.Millisecond); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, 90*time.Second, "scenario", func() bool { return a.Sim.Running() == "" })
	waitUntil(t, 5*time.Second, "second release", func() bool { _, rel, _, _ := fb.Stats(); return rel >= 2 })

	created, released, errs, _ := fb.Stats()
	t.Logf("created=%d released=%d moveErrors=%v", created, released, errs)
	if created < 2 || released < 2 {
		// Winner-stays (king of the hill) may continue into extra matches, so
		// require at least the two scripted matches rather than exactly two.
		t.Errorf("want >=2 matches created and released, got %d/%d", created, released)
	}
	if errs["WRONG_TURN"] != 1 || errs["CELL_OCCUPIED"] != 1 {
		t.Errorf("wrong-turn / occupied not exercised: %v", errs)
	}
	if errs["NOT_A_PLAYER"] != 0 {
		t.Errorf("outsider moves must be filtered by the agent: %v", errs)
	}
	st := a.Status()
	if st.Events["duplicates"] < 1 {
		t.Errorf("duplicate gift frame not deduped: %v", st.Events)
	}
	waitUntil(t, 3*time.Second, "events flushed", func() bool { return a.Status().Events["pending"] == 0 })
	top := fb.Top(a.Session())
	pts := map[string]int64{}
	for _, r := range top {
		pts[r.UserID] = r.Points
	}
	// dave: 5-rose streak (5 diamonds × 10) + comments + 30 likes; only the
	// streak end counts.
	if pts["tt:sim_dave"] < 50 || pts["tt:sim_dave"] > 50+30+20 {
		t.Errorf("dave points %d (streak must count once)", pts["tt:sim_dave"])
	}
	if pts["tt:sim_carol"] < 10 || pts["tt:sim_carol"] > 40 {
		t.Errorf("carol points %d (duplicated gift must count once)", pts["tt:sim_carol"])
	}
	hb, _ := fb.LastHeartbeat()
	if hb.Mode != "simulator" || hb.Components["overlay"] != "ok" || hb.Components["tikfinity"] != "unknown" || hb.Components["tiktokLive"] != "unknown" {
		t.Errorf("heartbeat not honest: %+v", hb)
	}
	if sse.count("state") < 5 || sse.count("toast") < 10 {
		t.Errorf("overlay SSE: %v", sse.counts)
	}

	// Winner-stays may leave a champion defending; reset to a clean board so the
	// solo-vs-AI path below is exercised in isolation.
	a.ResetSession()
	waitUntil(t, 3*time.Second, "idle after reset", func() bool {
		st := a.Status()
		return st.Match == nil && len(st.Queue) == 0
	})

	// One viewer + AI allowed + no wait → clearly labelled AI match.
	c := a.cfg.Get()
	c.AIWaitSeconds = 0
	a.cfg.Set(c)
	a.Sim.Comment("solo", "!play")
	waitUntil(t, 5*time.Second, "AI match", func() bool {
		m := a.Status().Match
		return m != nil && m.O.AI && m.X.ID == "tt:solo"
	})
	if !a.overlayState().VsAI {
		t.Error("vs-AI must be labelled in the overlay state")
	}

	// Backend "stop" command → match cancelled, agent idle.
	fb.RequestStop()
	waitUntil(t, 5*time.Second, "stop command", func() bool { return a.Mode() == ModeIdle })
	if s := a.Status(); s.Match != nil {
		t.Errorf("match should be released after stop: %+v", s.Match)
	}
}

func TestEmergencyStopMutes(t *testing.T) {
	a, _, _ := newTestApp(t)
	waitUntil(t, 5*time.Second, "heartbeat", func() bool { return a.Status().Backend["ok"] == true })
	if err := a.Start(ModeSimulator); err != nil {
		t.Fatal(err)
	}
	a.Sim.Comment("p1", "!play")
	a.Sim.Comment("p2", "!play")
	waitUntil(t, 5*time.Second, "match", func() bool { return a.Status().Match != nil })
	a.EmergencyStop()
	s := a.Status()
	if s.Mode != ModeIdle || s.Match != nil || !a.Audio.Muted() || !a.cfg.Get().Muted {
		t.Fatalf("emergency stop incomplete: mode=%s match=%v muted=%v", s.Mode, s.Match, a.Audio.Muted())
	}
}

func TestSimulatorRefusesRemoteBackend(t *testing.T) {
	a, err := New(Options{ConfigDir: t.TempDir(), APIOverride: "https://api.example.com", TokenOverride: "tok", Quiet: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := a.Start(ModeSimulator); err == nil || !strings.Contains(err.Error(), "non-local") {
		t.Fatalf("want refusal, got %v", err)
	}
}
