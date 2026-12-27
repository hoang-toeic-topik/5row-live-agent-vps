// Package sim produces TikFinity-shaped JSON frames so the simulator runs
// through exactly the same handler as the real TikFinity source.
package sim

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"sync"
	"sync/atomic"
	"time"
)

// Game is what the scenario needs to know about the current match.
type Game interface {
	// CurrentPlayers returns the match id, the TikTok uniqueIds of X and O
	// ("" for AI), whose turn it is ("x"/"o") and the status.
	CurrentPlayers() (id, x, o, turn, status string)
}

type Simulator struct {
	Emit func(raw []byte) // the shared TikFinity frame handler
	// SetConnected simulates TikFinity connect/disconnect.
	SetConnected func(bool)
	Logf         func(string, ...any)

	seq     atomic.Int64
	mu      sync.Mutex
	cancel  context.CancelFunc
	running string // scenario name while running
}

func (s *Simulator) logf(f string, a ...any) {
	if s.Logf != nil {
		s.Logf(f, a...)
	}
}

func (s *Simulator) msgID() string {
	return "sim" + strconv.FormatInt(time.Now().UnixNano()+s.seq.Add(1), 10)
}

// Frame builds a raw TikFinity frame. Missing msgId gets a fresh one.
func (s *Simulator) Frame(event string, data map[string]any) []byte {
	if data == nil {
		data = map[string]any{}
	}
	if _, ok := data["msgId"]; !ok {
		data["msgId"] = s.msgID()
	}
	if u, ok := data["uniqueId"].(string); ok {
		if _, ok := data["nickname"]; !ok {
			data["nickname"] = u
		}
	}
	b, _ := json.Marshal(map[string]any{"event": event, "data": data})
	return b
}

// Send emits one event through the shared handler.
func (s *Simulator) Send(event string, data map[string]any) {
	s.Emit(s.Frame(event, data))
}

func (s *Simulator) Comment(user, text string) {
	s.Send("chat", map[string]any{"uniqueId": user, "comment": text})
}

// GiftStreak sends a streakable gift: repeat frames 1..n, the last with
// repeatEnd. Only the last one must count.
func (s *Simulator) GiftStreak(user, gift string, diamonds, n int) {
	group := s.msgID()
	for i := 1; i <= n; i++ {
		s.Send("gift", map[string]any{"uniqueId": user, "giftId": 5655, "giftName": gift, "giftType": 1,
			"diamondCount": diamonds, "repeatCount": i, "repeatEnd": i == n, "groupId": group})
	}
}

func (s *Simulator) Running() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.running
}

// StopScenario cancels a running scenario.
func (s *Simulator) StopScenario() {
	s.mu.Lock()
	if s.cancel != nil {
		s.cancel()
		s.cancel = nil
	}
	s.mu.Unlock()
}

// RunScenario starts the auto scenario in the background.
func (s *Simulator) RunScenario(g Game, step time.Duration) error {
	s.mu.Lock()
	if s.cancel != nil {
		s.mu.Unlock()
		return fmt.Errorf("scenario %q already running", s.running)
	}
	ctx, cancel := context.WithCancel(context.Background())
	s.cancel, s.running = cancel, "auto"
	s.mu.Unlock()
	go func() {
		err := s.auto(ctx, g, step)
		if err != nil && ctx.Err() == nil {
			s.logf("sim: scenario failed: %v", err)
		} else if err == nil {
			s.logf("sim: scenario finished OK")
		}
		s.mu.Lock()
		s.running = ""
		if s.cancel != nil {
			s.cancel()
			s.cancel = nil
		}
		s.mu.Unlock()
	}()
	return nil
}

func sleep(ctx context.Context, d time.Duration) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(d):
		return nil
	}
}

func waitFor(ctx context.Context, g Game, timeout time.Duration, ok func(id, x, o, turn, status string) bool) error {
	end := time.Now().Add(timeout)
	for time.Now().Before(end) {
		if ok(g.CurrentPlayers()) {
			return nil
		}
		if err := sleep(ctx, 150*time.Millisecond); err != nil {
			return err
		}
	}
	return fmt.Errorf("timeout waiting for game state")
}

// The X line H8..H12 is five in a row (engine row 7, cols 7..11); O plays G8..G11.
var xCells = []string{"H8", "H9", "H10", "H11", "H12"}
var oCells = []string{"G8", "G9", "G10", "G11"}

func (s *Simulator) playMatch(ctx context.Context, g Game, step time.Duration, extras bool) error {
	var id, x, o string
	if err := waitFor(ctx, g, 30*time.Second, func(i, xx, oo, _, st string) bool {
		if i != "" && st == "PLAYING" {
			id, x, o = i, xx, oo
			return true
		}
		return false
	}); err != nil {
		return fmt.Errorf("no match started: %w", err)
	}
	s.logf("sim: match %s: X=%s O=%s", id[:8], x, o)
	for i := 0; i < len(xCells); i++ {
		if err := waitFor(ctx, g, 10*time.Second, func(i2, _, _, turn, st string) bool { return i2 == id && turn == "x" && st == "PLAYING" }); err != nil {
			return err
		}
		if extras && i == 1 && o != "" {
			s.logf("sim: wrong-turn test (%s moves on X's turn)", o)
			s.Comment(o, "A1")
			if err := sleep(ctx, step); err != nil {
				return err
			}
		}
		s.Comment(x, xCells[i])
		if i == len(xCells)-1 {
			break
		}
		if err := waitFor(ctx, g, 10*time.Second, func(i2, _, _, turn, st string) bool { return i2 == id && turn == "o" }); err != nil {
			return err
		}
		if err := sleep(ctx, step); err != nil {
			return err
		}
		if extras && i == 0 && o != "" {
			s.logf("sim: occupied-cell test (%s plays H8)", o)
			s.Comment(o, "H8")
			if err := sleep(ctx, step); err != nil {
				return err
			}
			s.logf("sim: outsider test (viewer comments a cell)")
			s.Comment("sim_viewer_eve", "G8")
			if err := sleep(ctx, step/2); err != nil {
				return err
			}
		}
		if o != "" {
			s.Comment(o, oCells[i])
		}
		// vs AI: the backend moves for O; just wait.
		if err := sleep(ctx, step); err != nil {
			return err
		}
	}
	return waitFor(ctx, g, 15*time.Second, func(i2, _, _, _, st string) bool { return i2 != id || st != "PLAYING" })
}

func (s *Simulator) auto(ctx context.Context, g Game, step time.Duration) error {
	if step <= 0 {
		step = 900 * time.Millisecond
	}
	users := []string{"sim_alice", "sim_bob", "sim_carol", "sim_dave"}
	s.logf("sim: viewers join")
	for _, u := range users {
		s.Send("member", map[string]any{"uniqueId": u})
		if err := sleep(ctx, step/3); err != nil {
			return err
		}
	}
	s.Send("like", map[string]any{"uniqueId": "sim_alice", "likeCount": 15})
	s.Send("follow", map[string]any{"uniqueId": "sim_bob"})
	s.Send("share", map[string]any{"uniqueId": "sim_carol"})
	for _, u := range users {
		s.Comment(u, "!play")
		if err := sleep(ctx, step/3); err != nil {
			return err
		}
	}
	s.logf("sim: duplicate !play (must not queue twice)")
	s.Comment("sim_alice", "!play")

	s.logf("sim: gift streak x5 + duplicate gift frame")
	s.GiftStreak("sim_dave", "Rose", 1, 5)
	dup := s.Frame("gift", map[string]any{"uniqueId": "sim_carol", "giftId": 5269, "giftName": "TikTok", "giftType": 2, "diamondCount": 1, "repeatCount": 1, "repeatEnd": true})
	s.Emit(dup)
	s.Emit(dup)

	if err := s.playMatch(ctx, g, step, true); err != nil {
		return fmt.Errorf("match 1: %w", err)
	}
	s.logf("sim: match 1 finished; waiting for the next pair")

	if s.SetConnected != nil {
		s.logf("sim: TikFinity disconnect/reconnect")
		s.SetConnected(false)
		if err := sleep(ctx, 3*time.Second); err != nil {
			return err
		}
		s.SetConnected(true)
	}
	if err := s.playMatch(ctx, g, step, false); err != nil {
		return fmt.Errorf("match 2: %w", err)
	}
	s.Send("like", map[string]any{"uniqueId": "sim_dave", "likeCount": 30})
	s.logf("sim: both matches done; queue now empty → waiting screen (or AI match after the wait if a single viewer queues)")
	return nil
}
