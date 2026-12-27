package app

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/caroarena/5row_tiktok_live/internal/api"
	"github.com/caroarena/5row_tiktok_live/internal/audio"
	"github.com/caroarena/5row_tiktok_live/internal/config"
	"github.com/caroarena/5row_tiktok_live/internal/game"
	"github.com/caroarena/5row_tiktok_live/internal/tikfinity"
)

// --- controller lifecycle ---

func (a *App) startController() {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	a.mu.Lock()
	a.ctrlCancel, a.ctrlDone = cancel, done
	a.match = nil
	a.soloSince = time.Time{}
	a.nextTryAt = time.Time{}
	a.mu.Unlock()
	for len(a.actions) > 0 { // drop actions left from a previous run
		<-a.actions
	}
	go a.controllerLoop(ctx, done)
}

func (a *App) stopController() {
	a.mu.Lock()
	cancel, done := a.ctrlCancel, a.ctrlDone
	a.ctrlCancel, a.ctrlDone = nil, nil
	a.mu.Unlock()
	if cancel != nil {
		cancel()
		<-done
	}
}

func (a *App) controllerLoop(ctx context.Context, done chan struct{}) {
	defer close(done)
	// Resync after a restart/reconnect: adopt the agent's current match
	// instead of replaying anything.
	a.resync(ctx)
	t := time.NewTicker(a.opt.TickEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case f := <-a.actions:
			f(ctx)
		case <-t.C:
			a.tick(ctx)
			a.boardTick(a.now())
			a.promo()
		}
	}
}

func (a *App) resync(ctx context.Context) {
	cctx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	v, err := a.client().Current(cctx)
	if err != nil {
		a.setErr(fmt.Errorf("resync: %w", err))
		return
	}
	if v != nil {
		a.Logf("resync: adopting match %s (%s)", v.ID, v.Status)
		a.mu.Lock()
		a.match = v
		a.mu.Unlock()
		a.publishState()
	}
}

func (a *App) serverNow() int64 {
	a.mu.Lock()
	defer a.mu.Unlock()
	return time.Now().UnixMilli() + a.clockOffset
}

func (a *App) tick(ctx context.Context) {
	a.mu.Lock()
	hbOK, m := a.hbOK, a.match
	a.mu.Unlock()
	if !hbOK {
		return // the backend requires a heartbeat before matches
	}
	if m == nil {
		a.tryStart(ctx)
		return
	}
	cctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	v, err := a.client().Current(cctx)
	if err != nil {
		a.setErr(fmt.Errorf("poll: %w", err))
		return
	}
	if v == nil || v.ID != m.ID {
		// Gone (released/expired server side) or replaced.
		a.mu.Lock()
		a.match = v
		a.mu.Unlock()
		if v == nil {
			a.Logf("match %s gone", short(m.ID))
		}
		a.publishState()
		return
	}
	a.applyView(v)
	a.warnTimeout(v)
	if v.Status != api.StatusPlaying && a.serverNow() >= v.HoldUntil {
		if err := a.client().Release(cctx, v.ID); err != nil && api.Code(err) != "TIKTOK_MATCH_NOT_FOUND" {
			a.setErr(fmt.Errorf("release: %w", err))
			return
		}
		a.Logf("match %s released", short(v.ID))
		a.mu.Lock()
		a.match = nil
		a.mu.Unlock()
		a.publishState()
	}
}

// warnTimeout: once per turn, when a human mover has ≤10 s left.
func (a *App) warnTimeout(v *api.View) {
	if v.Status != api.StatusPlaying || v.DeadlineAt <= 0 || (v.TurnSec > 0 && v.TurnSec <= 15) {
		return
	}
	mv := v.Mover()
	rem := v.DeadlineAt - a.serverNow()
	if mv.AI || rem <= 0 || rem > 10_000 {
		return
	}
	k := fmt.Sprint(v.ID, "/", v.Version)
	a.mu.Lock()
	if a.warnedTurn == k {
		a.mu.Unlock()
		return
	}
	a.warnedTurn = k
	a.mu.Unlock()
	a.say("", "", audio.PrioHigh, "", 0, line{sit: audio.SitTimeoutWarn, side: v.Turn, vars: audio.Vars{Name: who(mv)}})
}

func short(id string) string {
	if len(id) > 8 {
		return id[:8]
	}
	return id
}

func (a *App) tryStart(ctx context.Context) {
	c := a.cfg.Get()
	now := a.now()
	a.mu.Lock()
	if now.Before(a.nextTryAt) {
		a.mu.Unlock()
		return
	}
	allowAI := c.AllowAI && a.srvSettings.AllowAI
	sess, mode := a.sessionID, a.mode
	champ := a.champion
	a.mu.Unlock()

	hasChamp := champ.ID != "" && champ.ID != "ai"
	need := 2
	if hasChamp {
		need = 1
	}
	// Rank #1 of the leaderboard (present viewers, points since they last
	// played) is called next; see pickPlayers for the invite window.
	players, inviting := a.pickPlayers(need, now)
	if inviting {
		a.publishWaiting()
		return
	}
	n := len(players)
	solo := func() bool { // true while the lone player still waits for a human
		a.mu.Lock()
		defer a.mu.Unlock()
		if a.soloSince.IsZero() {
			a.soloSince = now
		}
		return now.Sub(a.soloSince) < time.Duration(c.AIWaitSeconds)*time.Second
	}
	var x, o game.Viewer
	switch {
	case hasChamp && n >= 1:
		// Winner stays on (king of the hill): the champion defends; the
		// challenger (#1 on the board) moves first.
		x, o = players[0], champ
	case hasChamp && allowAI:
		// Champion is waiting with nobody in line: offer an AI challenger after the wait.
		if solo() {
			a.publishWaiting()
			return
		}
		x, o = champ, game.Viewer{ID: "ai", Name: "5Row AI"}
	case hasChamp:
		a.publishWaiting()
		return
	case n >= 2:
		x, o = players[0], players[1]
	case n == 1 && allowAI:
		if solo() {
			a.publishWaiting()
			return
		}
		x, o = players[0], game.Viewer{ID: "ai", Name: "5Row AI"}
	default:
		a.mu.Lock()
		a.soloSince = time.Time{}
		a.mu.Unlock()
		if n == 0 {
			// Nobody in line: never start an AI or bot game; just invite viewers.
			a.idleInvite(now)
		}
		a.publishWaiting()
		return
	}
	a.mu.Lock()
	a.soloSince = time.Time{}
	a.mu.Unlock()
	cctx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	op := api.Player{ID: o.ID, Name: o.Name, AI: o.ID == "ai"}
	v, err := a.client().CreateMatch(cctx, sess, api.Player{ID: x.ID, Name: x.Name}, op)
	if err != nil {
		// Nobody was taken off the board, so the same players are picked on retry.
		a.mu.Lock()
		a.nextTryAt = time.Now().Add(5 * time.Second)
		a.mu.Unlock()
		if api.Code(err) == "TIKTOK_MATCH_BUSY" {
			a.resync(ctx)
		}
		a.setErr(fmt.Errorf("create match: %w", err))
		return
	}
	a.Logf("match %s created: X=%s O=%s test=%v", short(v.ID), v.X.Name, v.O.Name, v.Test)
	for _, p := range []game.Viewer{x, o} {
		if p.ID != "ai" && p.ID != champ.ID {
			a.board.Played(p.ID, c.BoardResetOnPlay) // their points bought this match
		}
	}
	if mode == ModeSimulator && !v.Test && !IsLocalURL(a.apiURL()) {
		// Safety net: a simulator must never run a public match.
		a.mu.Lock()
		a.match = v
		a.mu.Unlock()
		a.setErr(fmt.Errorf("simulator got a non-sandbox match on a remote backend; stopping"))
		go a.Stop("simulator safety: non-sandbox token")
		return
	}
	a.applyView(v)
}

func (a *App) publishWaiting() {
	n := len(a.board.Ranked(a.now(), a.excluded()))
	a.mu.Lock()
	key := fmt.Sprint(n, a.mode, a.lb.invite.ID)
	changed := key != a.lastWaitPub
	a.lastWaitPub = key
	a.mu.Unlock()
	if changed {
		a.publishState()
	}
}

// submitMove forwards a coordinate comment from one of the two players.
// Outsiders are ignored; the backend validates turn and cell.
func (a *App) submitMove(pid, name, cell string) {
	a.mu.Lock()
	m, running := a.match, a.ctrlCancel != nil
	a.mu.Unlock()
	if !running || m == nil || m.Status != api.StatusPlaying {
		return
	}
	if pid != m.X.ID && pid != m.O.ID {
		return // spectators cannot control the match
	}
	select {
	case a.actions <- func(ctx context.Context) { a.doMove(ctx, pid, name, cell) }:
	default:
		a.Logf("move from %s dropped: controller busy", pid)
	}
}

func (a *App) doMove(ctx context.Context, pid, name, cell string) {
	a.mu.Lock()
	m := a.match
	a.mu.Unlock()
	if m == nil || m.Status != api.StatusPlaying {
		return
	}
	cctx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	v, err := a.client().Move(cctx, m.ID, pid, cell)
	if err != nil {
		code := api.Code(err)
		a.Logf("move %s %s rejected: %s", pid, cell, err)
		side, key := sideOf(m, pid), "moveerr:"+pid
		switch code {
		case "WRONG_TURN":
			a.toast("warn", fmt.Sprintf("Chưa tới lượt %s", name))
			a.say("", "", audio.PrioNormal, key, 8*time.Second, line{sit: audio.SitNotYourTurn, side: side})
		case "CELL_OCCUPIED":
			a.toast("warn", fmt.Sprintf("Ô %s đã có quân", cell))
			a.say("", "", audio.PrioNormal, key, 8*time.Second, line{sit: audio.SitCellTaken, side: side, vars: audio.Vars{Cell: cell}})
		case "BAD_CELL":
			a.toast("warn", fmt.Sprintf("Ô %s không hợp lệ", cell))
			a.say("", "", audio.PrioNormal, key, 8*time.Second, line{sit: audio.SitInvalidMove, side: side})
		case "NOT_A_PLAYER":
		case "TIKTOK_MATCH_OVER", "TIKTOK_MATCH_NOT_FOUND":
		case "TIKTOK_MATCH_LOCKED":
			// rare contention; the player can just comment again
		default:
			a.setErr(fmt.Errorf("move: %w", err))
		}
		return
	}
	a.applyView(v)
}

// applyView stores a newer view and announces what changed.
func (a *App) applyView(v *api.View) {
	a.mu.Lock()
	old := a.match
	if old != nil && old.ID == v.ID && v.Version < old.Version {
		a.mu.Unlock()
		return
	}
	a.match = v
	a.mu.Unlock()
	same := old != nil && old.ID == v.ID && old.Version == v.Version && old.Status == v.Status
	if same {
		return
	}
	a.announce(old, v)
	a.publishState()
}

// CellName converts an engine [row,col] to portrait notation.
func CellName(c [2]int) string { return fmt.Sprintf("%c%d", 'A'+c[0], c[1]+1) }

func (a *App) announce(old, v *api.View) {
	c := a.cfg.Get()
	say := func(p api.Player) string {
		if p.AI {
			return "5Row AI"
		}
		return audio.SpeakableName(p.Name, c.BadWords)
	}
	// lines about X use the X (girl) voice, about O the O (boy) voice, if set
	voiceOf := func(side string) string {
		if side == "o" {
			return c.VoiceO
		}
		return c.VoiceX
	}
	isNew := old == nil || old.ID != v.ID
	if isNew && v.Status == api.StatusPlaying {
		label := ""
		if v.O.AI || v.X.AI {
			label = " (đấu với máy)"
		}
		a.toast("start", fmt.Sprintf("Trận mới: %s (X) vs %s (O)%s", v.X.Name, v.O.Name, label))
		a.Audio.Enqueue(audio.Item{Clip: c.AudioClips["start"], Priority: audio.PrioHigh}, 0)
		fallback := audio.Fill(c.Templates.MatchStart, map[string]string{"x": say(v.X), "o": say(v.O)})
		a.mu.Lock()
		champ := a.champion
		a.mu.Unlock()
		start := line{sit: audio.SitMatchStart, vars: audio.Vars{X: who(v.X), O: who(v.O)}}
		switch {
		case v.X.AI || v.O.AI: // only after AIWaitSeconds with no second human
			human := v.X
			if v.X.AI {
				human = v.O
			}
			if c.Templates.VsAI != "" {
				fallback = audio.Fill(c.Templates.VsAI, map[string]string{"username": say(human)})
			}
			start = line{sit: audio.SitVsAI, vars: audio.Vars{Name: who(human)}}
		case champ.ID != "" && champ.ID == v.O.ID:
			start.sit = audio.SitChampion // winner stays on: O defends, the challenger (X) moves first
		}
		a.say(fallback, "", audio.PrioHigh, "", 0, start)
	}
	if !isNew && len(v.Moves) > len(old.Moves) && len(v.Moves) > 0 {
		last := v.Moves[len(v.Moves)-1]
		who, side := v.X, "X"
		if len(v.Moves)%2 == 0 {
			who, side = v.O, "O"
		}
		a.toast("move", fmt.Sprintf("%s (%s) → %s", who.Name, side, CellName(last)))
		a.Audio.Enqueue(audio.Item{Clip: c.AudioClips["move"], Priority: audio.PrioNormal}, 0)
	}
	if v.Status == api.StatusPlaying && !isNew && v.Turn != old.Turn {
		if mv := v.Mover(); !mv.AI {
			prev, cell := v.X, ""
			if mv.ID == v.X.ID {
				prev = v.O
			}
			if len(v.Moves) > 0 {
				cell = CellName(v.Moves[len(v.Moves)-1])
			}
			tpl := c.Templates.YourTurn
			if cell == "" { // no move yet: drop the "{prev} đã đánh {cell}." sentence
				if i := strings.Index(tpl, "{cell}"); i >= 0 {
					if j := strings.IndexAny(tpl[i:], ".!"); j >= 0 {
						tpl = strings.TrimSpace(tpl[i+j+1:])
					}
				}
			}
			// voice pack: "[O] đánh H8." in the mover's voice + "Mời [tên]…" in the next player's voice
			var lines []line
			if cell != "" {
				lines = append(lines, line{sit: audio.SitMovePlayed, side: sideOf(v, prev.ID), vars: audio.Vars{Cell: cell}})
			}
			lines = append(lines, line{sit: audio.SitYourTurn, side: v.Turn, vars: audio.Vars{Name: who(mv)}})
			a.say(audio.Fill(tpl, map[string]string{"username": say(mv), "prev": say(prev), "cell": spokenCell(cell)}), voiceOf(v.Turn), audio.PrioHigh, "turn", 0, lines...)
		}
	}
	if v.Status != api.StatusPlaying && (isNew || old.Status == api.StatusPlaying) {
		switch {
		case v.Status == api.StatusCancelled:
			a.mu.Lock()
			a.champion = game.Viewer{}
			a.mu.Unlock()
			a.toast("result", "Trận đấu đã dừng")
			a.say("", "", audio.PrioTop, "", 0, line{sit: audio.SitCancelled})
		case v.Winner == "x" || v.Winner == "o":
			w := v.X
			if v.Winner == "o" {
				w = v.O
			}
			why := ""
			if v.Reason == "TIMEOUT" {
				why = " (hết giờ)"
			}
			a.toast("result", fmt.Sprintf("%s thắng!%s", w.Name, why))
			if !w.AI {
				a.mu.Lock()
				r := a.wins[w.ID]
				if r == nil {
					r = &WinRow{Name: w.Name}
					a.wins[w.ID] = r
				}
				r.Wins++
				a.mu.Unlock()
			}
			a.mu.Lock()
			if w.AI {
				a.champion = game.Viewer{} // an AI winner does not stay on
			} else {
				a.champion = game.Viewer{ID: w.ID, Name: w.Name} // winner stays on to defend
			}
			a.mu.Unlock()
			a.Audio.Enqueue(audio.Item{Clip: c.AudioClips["win"], Priority: audio.PrioTop}, 0)
			loser, lside := v.O, "o"
			if v.Winner == "o" {
				loser, lside = v.X, "x"
			}
			var lines []line
			if v.Reason == "TIMEOUT" && !loser.AI {
				lines = append(lines, line{sit: audio.SitTimeoutLoss, side: lside, vars: audio.Vars{Name: who(loser)}})
			}
			lines = append(lines, line{sit: audio.SitWin, side: v.Winner, vars: audio.Vars{Name: who(w)}})
			if !loser.AI {
				lines = append(lines, line{sit: audio.SitLose, side: lside, vars: audio.Vars{Name: who(loser)}})
			}
			a.say(audio.Fill(c.Templates.Win, map[string]string{"username": say(w)}), voiceOf(v.Winner), audio.PrioTop, "", 0, lines...)
		default:
			a.mu.Lock()
			a.champion = game.Viewer{} // a draw clears the champion
			a.mu.Unlock()
			a.toast("result", "Hòa!")
			a.say(c.Templates.Draw, "", audio.PrioTop, "", 0, line{sit: audio.SitDraw})
		}
		a.Logf("match %s ended: %s winner=%q reason=%s", short(v.ID), v.Status, v.Winner, v.Reason)
	}
}

// spokenCell reads "H10" as "H 10" so TTS does not say "H mười" glued.
func spokenCell(c string) string {
	if len(c) < 2 {
		return c
	}
	return c[:1] + " " + c[1:]
}

// promo: every PromoEverySec while live/simulating, remind viewers that the
// top scorer among those who commented !play plays next, and who leads.
func (a *App) promo() {
	c := a.cfg.Get()
	if c.PromoEverySec <= 0 || c.Templates.Promo == "" {
		return
	}
	a.mu.Lock()
	// only during a match: with no match the idle invite (or the vs-AI wait) speaks
	if a.mode == ModeIdle || a.match == nil || time.Since(a.lastPromo) < time.Duration(c.PromoEverySec)*time.Second {
		a.mu.Unlock()
		return
	}
	if a.lastPromo.IsZero() { // first reminder one period after start
		a.lastPromo = time.Now()
		a.mu.Unlock()
		return
	}
	a.lastPromo = time.Now()
	a.mu.Unlock()
	text := c.Templates.Promo
	lines := []line{{sit: audio.SitPromo}}
	if st := a.board.Ranked(a.now(), a.excluded()); len(st) > 0 && st[0].Points > 0 && c.Templates.Leader != "" {
		text += " " + audio.Fill(c.Templates.Leader, map[string]string{"username": audio.SpeakableName(st[0].Name, c.BadWords), "points": fmt.Sprint(st[0].Points)})
		lines = append(lines, line{sit: audio.SitNextUp, vars: audio.Vars{Name: audio.Who{Name: st[0].Name}}})
	}
	a.toast("info", "🏆 Hạng 1 bảng xếp hạng → vào trận tiếp theo")
	a.say(text, "", audio.PrioLow, "promo", 0, lines...)
}

// CurrentPlayers implements sim.Game.
func (a *App) CurrentPlayers() (id, x, o, turn, status string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	m := a.match
	if m == nil {
		return
	}
	strip := func(p api.Player) string {
		if p.AI {
			return ""
		}
		return strings.TrimPrefix(p.ID, "tt:")
	}
	return m.ID, strip(m.X), strip(m.O), m.Turn, m.Status
}

// --- overlay state ---

type OverlayState struct {
	Mode        string         `json:"mode"`
	Session     string         `json:"session"`
	Match       *api.View      `json:"match"`
	VsAI        bool           `json:"vsAI"`
	Queue       []string       `json:"queue"`
	QueueLen    int            `json:"queueLen"`
	Top         []api.ScoreRow `json:"top"`
	ClockOffset int64          `json:"clockOffset"`
	Waiting     string         `json:"waiting"`
	TurnSeconds int            `json:"turnSeconds"`
	Simulated   bool           `json:"simulated"`
	Points      config.Points  `json:"points"`
	Masters     []WinRow       `json:"masters"`   // session wins, best first
	Theme       string         `json:"theme"`     // config.BoardThemes
	Numbering   string         `json:"numbering"` // coords | cells
	CamSlot     bool           `json:"camSlot"`
	CamLive     bool           `json:"camLive"`
	Music       MusicState     `json:"music"`
	// Leaderboard for the next match: present viewers by points since they
	// last played; rank 1 is called next.
	Leaderboard []BoardRow  `json:"leaderboard"`
	Thanks      []Thank     `json:"thanks,omitempty"`     // current like/share thanks batch
	ThanksMore  int         `json:"thanksMore,omitempty"` // viewers in the batch beyond those listed
	ThanksAt    int64       `json:"thanksAt,omitempty"`   // local unix ms of the batch
	Invite      *InviteView `json:"invite,omitempty"`     // viewer called into the next match
	Praise      *Praise     `json:"praise,omitempty"`     // last rank-up shout-out (shown ~10 s)
}

// MusicState drives the overlay's background-music loop.
type MusicState struct {
	On     bool    `json:"on"`
	URL    string  `json:"url"`
	Volume float64 `json:"volume"` // 0–1
	Duck   float64 `json:"duck"`   // 0–1, volume while a line plays
}

func musicState(c config.Config) MusicState {
	m := MusicState{On: c.Music && !c.Muted, URL: "/overlay/assets/nhac-nen-dan-tranh.mp3", Volume: float64(c.MusicVolume) / 100}
	m.Duck = m.Volume * float64(c.MusicDuck) / 100
	if c.MusicFile != "" {
		if st, err := os.Stat(filepath.Join(c.AudioDir, filepath.Base(c.MusicFile))); err == nil && !st.IsDir() {
			m.URL = "/media/clip/" + url.PathEscape(filepath.Base(c.MusicFile))
		}
	}
	return m
}

func (a *App) overlayState() OverlayState {
	c := a.cfg.Get()
	q := a.board.Ranked(a.now(), a.excluded()) // called in this order
	names := []string{}
	for i, v := range q {
		if i >= 5 {
			break
		}
		names = append(names, v.Name)
	}
	var lv OverlayState
	a.leaderView(&lv, c.BoardSize) // before a.mu: it reads the board
	a.mu.Lock()
	defer a.mu.Unlock()
	s := OverlayState{
		Mode: a.mode, Session: a.sessionID, Match: a.match, Queue: names, QueueLen: len(q),
		ClockOffset: a.clockOffset, Waiting: c.Templates.Waiting, TurnSeconds: c.TurnSecondsDisplay,
		Simulated: a.mode == ModeSimulator, Points: c.Points,
		Theme: c.BoardTheme, Numbering: c.BoardNumbering, CamSlot: c.CamSlot, CamLive: c.CamLive,
		Music:       musicState(c),
		Leaderboard: lv.Leaderboard, Thanks: lv.Thanks, ThanksMore: lv.ThanksMore, ThanksAt: lv.ThanksAt,
		Invite: lv.Invite, Praise: lv.Praise,
	}
	if a.match != nil {
		s.VsAI = a.match.X.AI || a.match.O.AI
		if a.match.TurnSec > 0 {
			s.TurnSeconds = a.match.TurnSec
		}
	}
	if len(a.top) > 0 {
		s.Top = a.top
	} else {
		for _, r := range a.local {
			s.Top = append(s.Top, *r)
		}
		sort.Slice(s.Top, func(i, j int) bool { return s.Top[i].Points > s.Top[j].Points })
	}
	if len(s.Top) > 5 {
		s.Top = s.Top[:5]
	}
	for _, w := range a.wins {
		s.Masters = append(s.Masters, *w)
	}
	sort.SliceStable(s.Masters, func(i, j int) bool { return s.Masters[i].Wins > s.Masters[j].Wins })
	if len(s.Masters) > 5 {
		s.Masters = s.Masters[:5]
	}
	return s
}

func (a *App) publishState() { a.Hub.Publish("state", a.overlayState(), true) }

// --- heartbeat & status ---

func (a *App) heartbeatLoop(ctx context.Context) {
	a.heartbeatOnce(ctx)
	t := time.NewTicker(a.opt.HBEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			a.heartbeatOnce(ctx)
		}
	}
}

// components reports only what is actually verified.
func (a *App) components() map[string]string {
	ov := a.Hub.Status()
	a.mu.Lock()
	mode, room := a.mode, a.roomState
	a.mu.Unlock()
	comp := map[string]string{"tikfinity": "unknown", "overlay": "down", "audio": "down", "tiktokLive": "unknown"}
	if mode == ModeReal {
		if a.tik.Status().Connected {
			comp["tikfinity"] = "ok"
			switch room {
			case tikfinity.RoomLive:
				comp["tiktokLive"] = "ok"
			case tikfinity.RoomEnded:
				comp["tiktokLive"] = "down"
			}
		} else {
			comp["tikfinity"] = "down"
		}
	}
	if ov.Clients > 0 {
		comp["overlay"] = "ok"
	}
	if ov.AudioClients > 0 && !a.Audio.Muted() {
		comp["audio"] = "ok"
	}
	return comp
}

func (a *App) heartbeatOnce(ctx context.Context) {
	tok := a.token()
	if tok == "" {
		a.mu.Lock()
		a.hbOK, a.hbErr = false, "no agent token"
		a.mu.Unlock()
		return
	}
	comp := a.components()
	inLine := len(a.board.Ranked(a.now(), a.excluded()))
	a.mu.Lock()
	hb := api.Heartbeat{
		Mode: a.mode, SessionID: a.sessionID, Version: Version, Components: comp,
		EventCount: a.eventCount.Load(), QueueLen: inLine, LastError: a.lastErr, LatencyMs: a.latencyMs,
	}
	a.mu.Unlock()
	cctx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	start := time.Now()
	r, err := api.New(a.apiURL(), tok).Heartbeat(cctx, hb)
	lat := time.Since(start)
	a.mu.Lock()
	if err != nil {
		a.hbOK, a.hbErr = false, err.Error()
		a.mu.Unlock()
		a.setErr(fmt.Errorf("heartbeat: %w", err))
		return
	}
	a.hbOK, a.hbErr, a.hbAt = true, "", time.Now()
	a.latencyMs = lat.Milliseconds()
	a.srvSettings = r.Settings
	if r.ServerTime > 0 {
		a.clockOffset = r.ServerTime - (start.UnixMilli() + lat.Milliseconds()/2)
	}
	mode := a.mode
	a.mu.Unlock()
	if r.Command == "stop" && mode != ModeIdle {
		a.Logf("backend sent STOP command")
		go a.Stop("stopped by admin")
	}
}

// Status is the operator panel's health snapshot.
type Status struct {
	Version     string            `json:"version"`
	Mode        string            `json:"mode"`
	Session     string            `json:"session"`
	APIURL      string            `json:"apiUrl"`
	APIOverride bool              `json:"apiOverride"`
	TokenSet    bool              `json:"tokenSet"`
	TokenMask   string            `json:"tokenMask"`
	SecretStore string            `json:"secretStore"`
	Backend     map[string]any    `json:"backend"`
	TikFinity   map[string]any    `json:"tikfinity"`
	Simulator   map[string]any    `json:"simulator"`
	Overlay     any               `json:"overlay"`
	Audio       any               `json:"audio"`
	Components  map[string]string `json:"components"`
	Queue       []game.Viewer     `json:"queue"`
	Match       *api.View         `json:"match"`
	Events      map[string]int64  `json:"events"`
	LastError   string            `json:"lastError"`
	LastErrorAt int64             `json:"lastErrorAt,omitempty"`
	ServerSet   api.Settings      `json:"serverSettings"`
	ElevenLabs  bool              `json:"elevenLabsKey"`
}

func (a *App) Status() Status {
	tok := a.token()
	comp := a.components()
	ts := a.tik.Status()
	queue := []game.Viewer{}
	for _, v := range a.board.Ranked(a.now(), a.excluded()) {
		queue = append(queue, game.Viewer{ID: v.ID, Name: v.Name})
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	s := Status{
		Version: Version, Mode: a.mode, Session: a.sessionID, APIURL: a.apiURLLocked(), APIOverride: a.opt.APIOverride != "",
		TokenSet: tok != "", TokenMask: maskToken(tok), SecretStore: secretBackend(),
		Backend: map[string]any{"ok": a.hbOK, "lastHeartbeat": unixMs(a.hbAt), "error": a.hbErr, "latencyMs": a.latencyMs, "clockOffsetMs": a.clockOffset},
		TikFinity: map[string]any{"running": ts.Running, "connected": ts.Connected, "lastError": ts.LastError, "lastFrame": ts.LastFrame,
			"url": a.cfg.Get().TikFinityURL, "room": a.roomState},
		Simulator:  map[string]any{"running": a.mode == ModeSimulator, "scenario": a.Sim.Running(), "connected": a.simConn},
		Overlay:    a.Hub.Status(),
		Audio:      a.Audio.Status(),
		Components: comp,
		Queue:      queue,
		Match:      a.match,
		Events:     map[string]int64{"received": a.eventCount.Load(), "pending": int64(len(a.pending)), "accepted": a.sentEv, "duplicates": a.dupEv, "dropped": a.droppedEv},
		LastError:  a.lastErr, LastErrorAt: unixMs(a.lastErrAt), ServerSet: a.srvSettings,
		ElevenLabs: a.elevenKey() != "",
	}
	return s
}

func (a *App) apiURLLocked() string {
	if a.opt.APIOverride != "" {
		return a.opt.APIOverride
	}
	return a.cfg.Get().APIBaseURL
}

func unixMs(t time.Time) int64 {
	if t.IsZero() {
		return 0
	}
	return t.UnixMilli()
}
