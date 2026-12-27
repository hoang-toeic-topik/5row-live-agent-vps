package app

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/caroarena/5row_tiktok_live/internal/api"
	"github.com/caroarena/5row_tiktok_live/internal/audio"
	"github.com/caroarena/5row_tiktok_live/internal/game"
	"github.com/caroarena/5row_tiktok_live/internal/tikfinity"
)

// Leaderboard for the next match ("Bảng xếp hạng vào trận tiếp theo"),
// batched like/share thanks and rank-up praise. The ranking itself lives in
// game.Board; this file holds the timing and what is shown and spoken.

const (
	thanksShowFor = 6 * time.Second  // a thanks batch stays in the overlay state this long
	risingFor     = 8 * time.Second  // "rising" highlight after a climb
	justFor       = 5 * time.Second  // "just liked/shared" highlight
	praiseShowFor = 10 * time.Second // praise banner in the overlay state
	thanksShowMax = 8                // names per on-screen batch
)

// leaderState is guarded by App.mu.
type leaderState struct {
	invite      invite
	pend        []pendThank
	pendIdx     map[string]int
	cool        map[string]time.Time // kind:id → last thanked
	thanks      []Thank
	thanksMore  int // viewers in the batch beyond the names shown
	thanksAt    time.Time
	lastFlush   time.Time
	lastSpoken  time.Time
	lastPraise  time.Time
	praise      *Praise
	lastSig     string
	lastIdle    time.Time // last idle invitation line
	lastPublish time.Time
}

type invite struct {
	ID, Name string
	At       time.Time
	Until    time.Time
}

type pendThank struct {
	id, name    string
	like, share bool
}

// Thank is one viewer in the on-screen thanks batch.
type Thank struct {
	Name string `json:"name"`
	Kind string `json:"kind"` // like | share
}

// Praise is the last rank-up shout-out.
type Praise struct {
	Name string `json:"name"`
	Rank int    `json:"rank"`
	At   int64  `json:"at"` // local unix ms
}

// BoardRow is one leaderboard line on the overlay.
type BoardRow struct {
	Rank    int    `json:"rank"`
	Name    string `json:"name"`
	Points  int64  `json:"points"`
	Likes   int    `json:"likes"`
	Shares  int    `json:"shares"`
	Rising  bool   `json:"rising"`            // just climbed by their own points
	Just    string `json:"just,omitempty"`    // like | share in the last few seconds
	Ready   bool   `json:"ready,omitempty"`   // commented 5row / answered the invite
	Invited bool   `json:"invited,omitempty"` // being called into the next match now
}

// InviteView: the viewer called into the next match and until when.
type InviteView struct {
	Name    string `json:"name"`
	Until   int64  `json:"until"` // local unix ms
	Seconds int    `json:"seconds"`
}

func (a *App) now() time.Time {
	if a.clock != nil {
		return a.clock()
	}
	return time.Now()
}

func (a *App) speak(it audio.Item, cool time.Duration) bool {
	if a.onSpeak != nil {
		a.onSpeak(it)
	}
	return a.Audio.Enqueue(it, cool)
}

func (a *App) resetLeader() {
	a.board.Clear()
	a.mu.Lock()
	a.lb = leaderState{}
	a.mu.Unlock()
}

// boardName is the sanitised name shown on the board (never comment text).
func boardName(raw string, bad []string) string {
	n := game.CleanName(raw, 20)
	if n == "" {
		return "bạn ẩn danh"
	}
	return displayName(n, bad)
}

// excluded: the champion and the players of the current match are not in line.
func (a *App) excluded() func(id string) bool {
	a.mu.Lock()
	ids := map[string]bool{"ai": true}
	if a.champion.ID != "" {
		ids[a.champion.ID] = true
	}
	if m := a.match; m != nil {
		ids[m.X.ID], ids[m.O.ID] = true, true
	}
	a.mu.Unlock()
	return func(id string) bool { return ids[id] }
}

// boardEvent feeds one interaction to the leaderboard. It returns true when
// a comment answered the open invite.
func (a *App) boardEvent(e tikfinity.Event, pid, shown string, pts int) bool {
	c := a.cfg.Get()
	now := a.now()
	a.board.SetPresence(time.Duration(c.PresenceMinutes) * time.Minute)
	a.board.Seen(pid, shown, e.Type, e.Likes, int64(pts), now)
	switch e.Type {
	case tikfinity.TypeLike, tikfinity.TypeShare:
		a.noteThanks(pid, shown, e.Type, now)
	case tikfinity.TypeComment:
		a.mu.Lock()
		inv := a.lb.invite
		if inv.ID == pid {
			a.lb.invite = invite{}
		}
		a.mu.Unlock()
		if inv.ID == pid {
			a.board.SetReady(pid, shown, now)
			a.toast("queue", shown+" đã nhận lượt vào trận!")
			a.Logf("board: %s answered the invite", pid)
			a.publishState()
			return true
		}
	}
	return false
}

// readyUp: a viewer commented 5row — they want to play when they reach #1.
func (a *App) readyUp(v game.Viewer, say string) {
	a.mu.Lock()
	m := a.match
	champ := a.champion.ID
	a.mu.Unlock()
	if (m != nil && m.Status == api.StatusPlaying && (m.X.ID == v.ID || m.O.ID == v.ID)) || champ == v.ID {
		a.toast("info", v.Name+" đang giữ sàn")
		return
	}
	now := a.now()
	was := a.board.Ready(v.ID, now)
	a.board.SetReady(v.ID, v.Name, now)
	rank := 0
	for _, s := range a.board.Ranked(now, a.excluded()) {
		if s.ID == v.ID {
			rank = s.Rank
			break
		}
	}
	if was {
		a.toast("info", fmt.Sprintf("%s đã sẵn sàng · hạng %d", v.Name, rank))
		return
	}
	// 5row is optional (rank #1 plays next either way); it only skips the
	// invite wait, so it gets a toast but no spoken line.
	a.toast("queue", fmt.Sprintf("%s sẵn sàng · hạng %d", v.Name, rank))
	a.Logf("board: %s ready at #%d", v.ID, rank)
	a.publishState()
}

// idleInvite: with no match and nobody in line, invite viewers aloud at most
// every IdleInviteEverySec (the audio queue keeps it from overlapping).
func (a *App) idleInvite(now time.Time) {
	c := a.cfg.Get()
	every := time.Duration(c.IdleInviteEverySec) * time.Second
	if every <= 0 || c.Templates.IdleInvite == "" {
		return
	}
	a.mu.Lock()
	if a.mode == ModeIdle || (!a.lb.lastIdle.IsZero() && now.Sub(a.lb.lastIdle) < every) {
		a.mu.Unlock()
		return
	}
	a.lb.lastIdle = now
	a.mu.Unlock()
	a.say(c.Templates.IdleInvite, "", audio.PrioLow, "idleinvite", 0, line{sit: audio.SitWaiting})
	a.Logf("board: nobody in line, idle invitation")
}

// noteThanks queues a like/share for the next thanks batch unless this viewer
// was thanked for the same kind within the per-viewer cooldown.
func (a *App) noteThanks(id, name, kind string, now time.Time) {
	c := a.cfg.Get()
	a.mu.Lock()
	defer a.mu.Unlock()
	if t, ok := a.lb.cool[kind+":"+id]; ok && now.Sub(t) < time.Duration(c.ThanksViewerCooldownSec)*time.Second {
		return
	}
	if a.lb.pendIdx == nil {
		a.lb.pendIdx = map[string]int{}
	}
	i, ok := a.lb.pendIdx[id]
	if !ok {
		if len(a.lb.pend) >= 500 {
			return
		}
		a.lb.pend = append(a.lb.pend, pendThank{id: id, name: name})
		i = len(a.lb.pend) - 1
		a.lb.pendIdx[id] = i
	}
	p := &a.lb.pend[i]
	p.name = name
	if kind == tikfinity.TypeShare {
		p.share = true
	} else {
		p.like = true
	}
}

// flushThanks publishes at most one batch per ThanksBatchSec, and speaks one
// line at most every ThanksSpeakCooldownSec.
func (a *App) flushThanks(now time.Time) bool {
	c := a.cfg.Get()
	a.mu.Lock()
	if len(a.lb.pend) == 0 || now.Sub(a.lb.lastFlush) < time.Duration(c.ThanksBatchSec)*time.Second {
		a.mu.Unlock()
		return false
	}
	pend := a.lb.pend
	a.lb.pend, a.lb.pendIdx = nil, nil
	a.lb.lastFlush = now
	if a.lb.cool == nil {
		a.lb.cool = map[string]time.Time{}
	}
	if len(a.lb.cool) > 5000 {
		for k, t := range a.lb.cool {
			if now.Sub(t) > time.Hour {
				delete(a.lb.cool, k)
			}
		}
	}
	anyLike, anyShare := false, false
	for _, p := range pend {
		if p.like {
			a.lb.cool[tikfinity.TypeLike+":"+p.id] = now
			anyLike = true
		}
		if p.share {
			a.lb.cool[tikfinity.TypeShare+":"+p.id] = now
			anyShare = true
		}
	}
	// shares first (rarer, worth more), then arrival order
	sort.SliceStable(pend, func(i, j int) bool { return pend[i].share && !pend[j].share })
	shown := []Thank{}
	for _, p := range pend {
		if len(shown) >= thanksShowMax {
			break
		}
		k := tikfinity.TypeLike
		if p.share {
			k = tikfinity.TypeShare
		}
		shown = append(shown, Thank{Name: p.name, Kind: k})
	}
	a.lb.thanks, a.lb.thanksMore, a.lb.thanksAt = shown, len(pend)-len(shown), now
	speakCool := time.Duration(c.ThanksSpeakCooldownSec) * time.Second
	speak := speakCool > 0 && c.Templates.Thanks != "" && (a.lb.lastSpoken.IsZero() || now.Sub(a.lb.lastSpoken) >= speakCool)
	if speak {
		a.lb.lastSpoken = now
	}
	a.mu.Unlock()

	a.Logf("thanks: batch of %d", len(pend))
	if speak {
		var names []string
		var whos []audio.Who // voice pack: up to 3 names, then "và mọi người"
		for i, p := range pend {
			if i < 4 {
				whos = append(whos, audio.Who{Name: p.name})
			}
		}
		for _, p := range pend {
			if len(names) == 2 {
				break
			}
			names = append(names, audio.SpeakableName(p.name, c.BadWords))
		}
		who := strings.Join(names, " và ")
		if rest := len(pend) - len(names); rest > 0 {
			who = strings.Join(names, ", ") + fmt.Sprintf(" và %d bạn khác", rest)
		}
		action := "thả tim"
		switch {
		case anyLike && anyShare:
			action = "thả tim và chia sẻ"
		case anyShare:
			action = "chia sẻ live"
		}
		sit := audio.SitThanksLike
		if anyShare && !anyLike {
			sit = audio.SitThanksShare
		}
		a.say(audio.Fill(c.Templates.Thanks, map[string]string{"names": who, "action": action}), "", audio.PrioLow, "thanks", 0,
			line{sit: sit, vars: audio.Vars{Names: whos}})
	}
	return true
}

// boardTick runs on the controller ticker: ranks, rises, thanks batches,
// praise; publishes the overlay state when what it shows changed.
func (a *App) boardTick(now time.Time) {
	c := a.cfg.Get()
	a.board.SetPresence(time.Duration(c.PresenceMinutes) * time.Minute)
	ex := a.excluded()
	a.board.Update(now, ex, c.BoardSize)
	changed := a.flushThanks(now)

	a.mu.Lock()
	if a.lb.thanks != nil && now.Sub(a.lb.thanksAt) >= thanksShowFor {
		a.lb.thanks, a.lb.thanksMore = nil, 0
		changed = true
	}
	if a.lb.praise != nil && now.UnixMilli()-a.lb.praise.At >= praiseShowFor.Milliseconds() {
		a.lb.praise = nil
		changed = true
	}
	every := time.Duration(c.RankPraiseEverySec) * time.Second
	since := a.lb.lastPraise
	// no praise while someone is being called in: one announcement at a time
	due := every > 0 && (since.IsZero() || now.Sub(since) >= every) && a.mode != ModeIdle && a.lb.invite.ID == ""
	a.mu.Unlock()

	if due {
		if r, ok := a.board.PraiseCandidate(now, since, ex, c.BoardSize); ok {
			a.mu.Lock()
			a.lb.lastPraise = now
			a.lb.praise = &Praise{Name: r.Name, Rank: r.Rank, At: now.UnixMilli()}
			a.mu.Unlock()
			tpl := c.Templates.RankUp
			if r.Rank == 1 && c.Templates.RankUpFirst != "" {
				tpl = c.Templates.RankUpFirst
			}
			a.toast("rank", fmt.Sprintf("⬆ %s vừa lên hạng %d!", r.Name, r.Rank))
			if tpl != "" {
				sit := audio.SitRankUp
				if r.Rank == 1 {
					sit = audio.SitRankTop
				}
				a.say(audio.Fill(tpl, map[string]string{"username": audio.SpeakableName(r.Name, c.BadWords), "rank": fmt.Sprint(r.Rank)}), "", audio.PrioLow, "rankup", 0,
					line{sit: sit, vars: audio.Vars{Name: audio.Who{Name: r.Name}}})
			}
			a.Logf("board: praised %s for #%d", r.ID, r.Rank)
			changed = true
		}
	}

	rows := a.boardRows(now, c.BoardSize)
	a.mu.Lock()
	sig := fmt.Sprintf("%v|%d", rows, a.lb.thanksAt.UnixMilli())
	if sig != a.lb.lastSig {
		changed = true
	}
	// a busy board republishes at most once a second
	publish := changed && now.Sub(a.lb.lastPublish) >= time.Second
	if publish {
		a.lb.lastSig, a.lb.lastPublish = sig, now
	}
	a.mu.Unlock()
	if publish {
		a.publishState()
	}
}

func (a *App) boardRows(now time.Time, size int) []BoardRow {
	st := a.board.Ranked(now, a.excluded())
	a.mu.Lock()
	inv := a.lb.invite.ID
	a.mu.Unlock()
	rows := []BoardRow{}
	for _, s := range st {
		if len(rows) >= size {
			break
		}
		r := BoardRow{Rank: s.Rank, Name: s.Name, Points: s.Points, Likes: s.Likes, Shares: s.Shares, Ready: s.Ready, Invited: s.ID == inv}
		r.Rising = !s.RoseAt.IsZero() && now.Sub(s.RoseAt) < risingFor
		switch {
		case !s.LastShare.IsZero() && now.Sub(s.LastShare) < justFor:
			r.Just = tikfinity.TypeShare
		case !s.LastLike.IsZero() && now.Sub(s.LastLike) < justFor:
			r.Just = tikfinity.TypeLike
		}
		rows = append(rows, r)
	}
	return rows
}

// pickPlayers returns up to `need` players from the top of the board, in
// rank order. A viewer who has not said they want to play is invited and
// given InviteSeconds to comment; if they don't, they are skipped (hidden
// until they comment again) and the next one is invited. waiting is true
// while an invite is open.
func (a *App) pickPlayers(need int, now time.Time) (players []game.Viewer, waiting bool) {
	c := a.cfg.Get()
	cands := a.board.Ranked(now, a.excluded())
	a.mu.Lock()
	inv := a.lb.invite
	a.mu.Unlock()
	for _, s := range cands {
		if len(players) == need {
			break
		}
		if c.InviteSeconds == 0 || s.Ready {
			players = append(players, game.Viewer{ID: s.ID, Name: s.Name})
			continue
		}
		if inv.ID == s.ID {
			if now.Before(inv.Until) {
				return players, true // still waiting for their reply
			}
			a.board.Skip(s.ID)
			a.mu.Lock()
			a.lb.invite = invite{}
			a.mu.Unlock()
			inv = invite{}
			a.toast("info", s.Name+" chưa trả lời — mời bạn tiếp theo")
			a.Logf("board: %s missed the invite, skipped", s.ID)
			continue
		}
		a.startInvite(s, now, c.InviteSeconds)
		return players, true
	}
	a.mu.Lock()
	a.lb.invite = invite{}
	a.mu.Unlock()
	return players, false
}

func (a *App) startInvite(s game.Standing, now time.Time, secs int) {
	c := a.cfg.Get()
	a.mu.Lock()
	a.lb.invite = invite{ID: s.ID, Name: s.Name, At: now, Until: now.Add(time.Duration(secs) * time.Second)}
	a.mu.Unlock()
	a.toast("invite", fmt.Sprintf("📣 Mời %s (hạng %d) vào trận — comment bất kỳ trong %ds", s.Name, s.Rank, secs))
	if c.Templates.Invite != "" {
		// TTS, not the voice pack: the call carries the countdown and "comment
		// anything to accept", which no pack line says yet
		a.speak(audio.Item{Text: audio.Fill(c.Templates.Invite, map[string]string{"username": audio.SpeakableName(s.Name, c.BadWords), "seconds": fmt.Sprint(secs)}), Priority: audio.PrioHigh, Key: "invite"}, 0)
	}
	a.Logf("board: inviting %s (#%d) for %ds", s.ID, s.Rank, secs)
	a.publishState()
}

// leaderView fills the leaderboard fields of the overlay state.
func (a *App) leaderView(s *OverlayState, size int) {
	now := a.now()
	s.Leaderboard = a.boardRows(now, size)
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.lb.thanks != nil {
		s.Thanks = append([]Thank(nil), a.lb.thanks...)
		s.ThanksMore = a.lb.thanksMore
		s.ThanksAt = a.lb.thanksAt.UnixMilli()
	}
	if inv := a.lb.invite; inv.ID != "" {
		s.Invite = &InviteView{Name: inv.Name, Until: inv.Until.UnixMilli(), Seconds: int(inv.Until.Sub(inv.At) / time.Second)}
	}
	if p := a.lb.praise; p != nil {
		cp := *p
		s.Praise = &cp
	}
}
