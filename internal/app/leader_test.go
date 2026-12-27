package app

import (
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/caroarena/5row_tiktok_live/internal/audio"
	"github.com/caroarena/5row_tiktok_live/internal/config"
	"github.com/caroarena/5row_tiktok_live/internal/game"
	"github.com/caroarena/5row_tiktok_live/internal/tikfinity"
)

type fakeClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *fakeClock) Add(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

type spoken struct {
	mu    sync.Mutex
	lines []string
}

func (s *spoken) add(it audio.Item) {
	s.mu.Lock()
	s.lines = append(s.lines, it.Text)
	s.mu.Unlock()
}

func (s *spoken) with(sub string) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []string
	for _, l := range s.lines {
		if strings.Contains(l, sub) {
			out = append(out, l)
		}
	}
	return out
}

// offlineApp: an app that is never started; events go straight to handleEvent.
func offlineApp(t *testing.T, edit func(*config.Config)) (*App, *fakeClock, *spoken) {
	t.Helper()
	a, err := New(Options{ConfigDir: t.TempDir(), APIOverride: "http://127.0.0.1:9", TokenOverride: "tok", Quiet: !testing.Verbose()})
	if err != nil {
		t.Fatal(err)
	}
	c := a.cfg.Get()
	c.TTS = "off"
	if edit != nil {
		edit(&c)
	}
	if err := a.cfg.Set(c); err != nil {
		t.Fatal(err)
	}
	clk := &fakeClock{t: time.Unix(1_800_000_000, 0)}
	sp := &spoken{}
	a.clock, a.onSpeak = clk.Now, sp.add
	return a, clk, sp
}

func like(user string, n int) tikfinity.Event {
	return tikfinity.Event{ID: user + time.Now().String(), Type: tikfinity.TypeLike, UserID: user, Name: user, Likes: n}
}

func share(user string) tikfinity.Event {
	return tikfinity.Event{ID: user + "s" + time.Now().String(), Type: tikfinity.TypeShare, UserID: user, Name: user}
}

func thanksNames(a *App) []string {
	var out []string
	for _, t := range a.overlayState().Thanks {
		out = append(out, t.Name+":"+t.Kind)
	}
	return out
}

func TestThanksBatchedEvery5sWithCooldowns(t *testing.T) {
	a, clk, sp := offlineApp(t, func(c *config.Config) {
		c.ThanksBatchSec, c.ThanksViewerCooldownSec, c.ThanksSpeakCooldownSec = 5, 30, 45
		c.RankPraiseEverySec = 0
	})
	t0 := clk.Now()
	a.handleEvent(like("u1", 3))
	a.handleEvent(like("u2", 1))
	a.handleEvent(share("u3"))
	a.handleEvent(like("u3", 2)) // same viewer, one entry (share wins)
	a.boardTick(clk.Now())
	if got := thanksNames(a); strings.Join(got, ",") != "u3:share,u1:like,u2:like" {
		t.Fatalf("first batch: %v", got)
	}
	if l := sp.with("Cảm ơn"); len(l) != 1 || l[0] != "Cảm ơn u3, u1 và 1 bạn khác đã thả tim và chia sẻ!" {
		t.Fatalf("spoken: %q", l)
	}

	clk.Add(time.Second)
	a.handleEvent(like("u4", 1))
	a.boardTick(clk.Now())
	if got := thanksNames(a); len(got) != 3 {
		t.Fatalf("no new batch within 5 s: %v", got)
	}
	clk.t = t0.Add(5 * time.Second)
	a.boardTick(clk.Now())
	if got := thanksNames(a); strings.Join(got, ",") != "u4:like" {
		t.Fatalf("second batch after 5 s: %v", got)
	}
	if l := sp.with("Cảm ơn"); len(l) != 1 {
		t.Fatalf("spoken thanks must wait 45 s: %q", l)
	}

	clk.t = t0.Add(6 * time.Second)
	a.handleEvent(like("u1", 5)) // thanked 6 s ago: cooldown
	clk.t = t0.Add(11 * time.Second)
	a.boardTick(clk.Now())
	if got := thanksNames(a); len(got) != 0 {
		t.Fatalf("u1 within its 30 s cooldown and old batch expired: %v", got)
	}

	clk.t = t0.Add(31 * time.Second)
	a.handleEvent(like("u1", 1))
	a.boardTick(clk.Now())
	if got := thanksNames(a); strings.Join(got, ",") != "u1:like" {
		t.Fatalf("u1 again after cooldown: %v", got)
	}
	clk.t = t0.Add(50 * time.Second)
	a.handleEvent(share("u5"))
	a.boardTick(clk.Now())
	if l := sp.with("Cảm ơn"); len(l) != 2 || l[1] != "Cảm ơn u5 đã chia sẻ live!" {
		t.Fatalf("second spoken line after 45 s: %q", l)
	}

	// the leaderboard carries likes/shares and the "just" highlight
	lb := a.overlayState().Leaderboard
	var u5 *BoardRow
	for i := range lb {
		if lb[i].Name == "u5" {
			u5 = &lb[i]
		}
	}
	if u5 == nil || u5.Just != "share" || u5.Shares != 1 || u5.Points != 5 {
		t.Fatalf("leaderboard row: %+v (%+v)", u5, lb)
	}
}

func TestLeaderboardPresenceExpiry(t *testing.T) {
	a, clk, _ := offlineApp(t, func(c *config.Config) { c.PresenceMinutes = 5 })
	a.handleEvent(like("gone", 100))
	clk.Add(4 * time.Minute)
	a.handleEvent(like("here", 1))
	names := func() string {
		var n []string
		for _, r := range a.overlayState().Leaderboard {
			n = append(n, r.Name)
		}
		return strings.Join(n, ",")
	}
	if got := names(); got != "gone,here" {
		t.Fatalf("both present: %q", got)
	}
	clk.Add(61 * time.Second)
	if got := names(); got != "here" {
		t.Fatalf("silent for 5 min → off the board: %q", got)
	}
	if st := a.overlayState(); st.QueueLen != 1 || st.Queue[0] != "here" {
		t.Fatalf("queue mirrors the board: %+v %d", st.Queue, st.QueueLen)
	}
}

func TestRankUpPraiseCooldown(t *testing.T) {
	a, clk, sp := offlineApp(t, func(c *config.Config) { c.RankPraiseEverySec = 75; c.ThanksSpeakCooldownSec = 0 })
	a.mode = ModeSimulator // praise only while live/simulating
	t0 := clk.Now()
	a.handleEvent(like("anna", 30))
	a.handleEvent(like("binh", 20))
	a.boardTick(clk.Now())
	if l := sp.with("vừa lên hạng"); len(l) != 1 || l[0] != "anna vừa lên hạng 1, trận tiếp theo là của bạn!" {
		t.Fatalf("first praise: %q", l)
	}
	clk.t = t0.Add(10 * time.Second)
	a.handleEvent(like("binh", 20)) // binh → #1
	a.boardTick(clk.Now())
	if got := a.overlayState().Leaderboard; !got[0].Rising || got[0].Name != "binh" {
		t.Fatalf("binh rising at #1: %+v", got)
	}
	if l := sp.with("vừa lên hạng"); len(l) != 1 {
		t.Fatalf("praise must wait 75 s: %q", l)
	}
	clk.t = t0.Add(75 * time.Second)
	a.boardTick(clk.Now())
	if l := sp.with("vừa lên hạng"); len(l) != 2 || !strings.HasPrefix(l[1], "binh vừa lên hạng 1") {
		t.Fatalf("praise after cooldown: %q", l)
	}
	if p := a.overlayState().Praise; p == nil || p.Name != "binh" || p.Rank != 1 {
		t.Fatalf("praise in overlay state: %+v", p)
	}
	clk.t = t0.Add(80 * time.Second)
	a.handleEvent(like("anna", 20)) // anna back to #1
	a.boardTick(clk.Now())
	clk.t = t0.Add(140 * time.Second)
	a.boardTick(clk.Now())
	if l := sp.with("vừa lên hạng"); len(l) != 2 {
		t.Fatalf("still within 75 s of the last praise: %q", l)
	}
	clk.t = t0.Add(151 * time.Second)
	a.boardTick(clk.Now())
	if l := sp.with("vừa lên hạng"); len(l) != 3 || !strings.HasPrefix(l[2], "anna") {
		t.Fatalf("anna's fresh climb is praised: %q", l)
	}
	// nothing new: no more praise
	clk.t = t0.Add(300 * time.Second)
	a.boardTick(clk.Now())
	if l := sp.with("vừa lên hạng"); len(l) != 3 {
		t.Fatalf("no climb, no praise: %q", l)
	}
}

func TestBoardNamesSanitised(t *testing.T) {
	a, _, _ := offlineApp(t, nil)
	a.handleEvent(tikfinity.Event{ID: "1", Type: tikfinity.TypeLike, UserID: "x", Name: "🔥\u202eKen\x07🔥", Likes: 1})
	a.handleEvent(tikfinity.Event{ID: "2", Type: tikfinity.TypeLike, UserID: "y", Name: "💖💖", Likes: 1})
	lb := a.overlayState().Leaderboard
	if len(lb) != 2 || lb[0].Name != "Ken" || lb[1].Name != "bạn ẩn danh" {
		t.Fatalf("names: %+v", lb)
	}
}

// --- through the controller and the fake backend ---

func startBoardApp(t *testing.T, edit func(*config.Config)) (*App, *fakeClock) {
	t.Helper()
	clk := &fakeClock{t: time.Now()}
	a, _, _ := newTestAppWith(t, func(a *App) {
		a.clock = clk.Now
		c := a.cfg.Get()
		c.RankPraiseEverySec = 0
		if edit != nil {
			edit(&c)
		}
		a.cfg.Set(c)
	})
	waitUntil(t, 5*time.Second, "heartbeat", func() bool { return a.Status().Backend["ok"] == true })
	if err := a.Start(ModeSimulator); err != nil {
		t.Fatal(err)
	}
	return a, clk
}

func TestNumberOneIsInvitedThenPlays(t *testing.T) {
	a, _ := startBoardApp(t, func(c *config.Config) { c.InviteSeconds = 20 })
	a.Sim.Comment("low", "5row")
	a.Sim.Comment("mid", "5row")
	a.Sim.Send("like", map[string]any{"uniqueId": "mid", "likeCount": 5})
	a.Sim.Send("like", map[string]any{"uniqueId": "top", "likeCount": 50})
	waitUntil(t, 5*time.Second, "invite for #1", func() bool {
		inv := a.overlayState().Invite
		return inv != nil && inv.Name == "top"
	})
	if a.Status().Match != nil {
		t.Fatal("no match while #1 has not answered")
	}
	a.Sim.Comment("top", "ok")
	waitUntil(t, 5*time.Second, "match #1 vs #2", func() bool {
		m := a.Status().Match
		return m != nil && m.X.ID == "tt:top" && m.O.ID == "tt:mid"
	})
	// their points bought the match: low is now #1 in line
	if lb := a.overlayState().Leaderboard; len(lb) != 1 || lb[0].Name != "low" {
		t.Fatalf("board after the call: %+v", lb)
	}
}

func TestInviteTimeoutSkipsToNext(t *testing.T) {
	a, clk := startBoardApp(t, func(c *config.Config) { c.InviteSeconds = 20 })
	a.Sim.Comment("a1", "5row")
	a.Sim.Send("like", map[string]any{"uniqueId": "a1", "likeCount": 10})
	a.Sim.Comment("b1", "5row")
	a.Sim.Send("like", map[string]any{"uniqueId": "away", "likeCount": 99})
	waitUntil(t, 5*time.Second, "invite", func() bool {
		inv := a.overlayState().Invite
		return inv != nil && inv.Name == "away"
	})
	clk.Add(21 * time.Second)
	waitUntil(t, 5*time.Second, "next pair after the missed invite", func() bool {
		m := a.Status().Match
		return m != nil && m.X.ID == "tt:a1" && m.O.ID == "tt:b1"
	})
	for _, r := range a.overlayState().Leaderboard {
		if r.Name == "away" {
			t.Fatalf("a viewer who missed the invite is hidden: %+v", r)
		}
	}
	a.Sim.Comment("away", "hello")
	waitUntil(t, 3*time.Second, "back after a comment", func() bool {
		lb := a.overlayState().Leaderboard
		return len(lb) > 0 && lb[0].Name == "away"
	})
}

func TestChampionFacesNumberOneWithoutInvite(t *testing.T) {
	a, _ := startBoardApp(t, func(c *config.Config) { c.InviteSeconds = 0 })
	a.mu.Lock()
	a.champion = game.Viewer{ID: "tt:king", Name: "king"}
	a.mu.Unlock()
	a.Sim.Comment("x2", "5row")
	a.Sim.Send("like", map[string]any{"uniqueId": "x1", "likeCount": 30})
	a.Sim.Comment("king", "5row") // the champion is never in line against themselves
	waitUntil(t, 5*time.Second, "champion vs #1", func() bool {
		m := a.Status().Match
		return m != nil && m.X.ID == "tt:x1" && m.O.ID == "tt:king"
	})
}

func startBoardAppSpoken(t *testing.T, edit func(*config.Config)) (*App, *fakeClock, *spoken) {
	t.Helper()
	sp := &spoken{}
	clk := &fakeClock{t: time.Now()}
	a, _, _ := newTestAppWith(t, func(a *App) {
		a.clock, a.onSpeak = clk.Now, sp.add
		c := a.cfg.Get()
		c.RankPraiseEverySec, c.ThanksSpeakCooldownSec = 0, 0
		if edit != nil {
			edit(&c)
		}
		a.cfg.Set(c)
	})
	waitUntil(t, 5*time.Second, "heartbeat", func() bool { return a.Status().Backend["ok"] == true })
	if err := a.Start(ModeSimulator); err != nil {
		t.Fatal(err)
	}
	return a, clk, sp
}

func TestLonePlayerWaits60sThenPlaysAI(t *testing.T) {
	if d := config.Default().AIWaitSeconds; d != 60 {
		t.Fatalf("default AI wait %d, want 60", d)
	}
	a, clk, sp := startBoardAppSpoken(t, func(c *config.Config) { c.AIWaitSeconds, c.InviteSeconds = 60, 0 })
	a.Sim.Send("like", map[string]any{"uniqueId": "solo", "likeCount": 3})
	waitUntil(t, 3*time.Second, "solo on the board", func() bool { return len(a.overlayState().Leaderboard) == 1 })
	time.Sleep(400 * time.Millisecond) // a few ticks: the wait starts
	clk.Add(59 * time.Second)
	time.Sleep(400 * time.Millisecond)
	if m := a.Status().Match; m != nil {
		t.Fatalf("AI match before 60 s: %+v", m)
	}
	clk.Add(2 * time.Second)
	waitUntil(t, 5*time.Second, "vs-AI after 60 s", func() bool {
		m := a.Status().Match
		return m != nil && m.X.ID == "tt:solo" && m.O.AI
	})
	waitUntil(t, 2*time.Second, "vs-AI line", func() bool {
		l := sp.with("đấu với máy")
		return len(l) == 1 && l[0] == "Chưa có đối thủ nên solo sẽ đấu với máy nhé. Cố lên!"
	})
}

func TestIdleInviteCooldownAndNoAIWhenEmpty(t *testing.T) {
	a, clk, sp := startBoardAppSpoken(t, func(c *config.Config) { c.IdleInviteEverySec, c.AIWaitSeconds = 60, 0 })
	invites := func() int { return len(sp.with("Mời mọi người")) }
	waitUntil(t, 3*time.Second, "first idle invite", func() bool { return invites() == 1 })
	time.Sleep(400 * time.Millisecond)
	clk.Add(30 * time.Second)
	time.Sleep(400 * time.Millisecond)
	if n := invites(); n != 1 {
		t.Fatalf("idle invite within its 60 s cooldown: %d", n)
	}
	clk.Add(31 * time.Second)
	waitUntil(t, 3*time.Second, "second idle invite", func() bool { return invites() == 2 })
	if m := a.Status().Match; m != nil {
		t.Fatalf("nobody in line must not start any game (AI wait 0): %+v", m)
	}
}
