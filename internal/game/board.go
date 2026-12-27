package game

import (
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"
)

// Board is the "Bảng xếp hạng vào trận tiếp theo": the viewers who are in the
// live right now, ranked by the points they earned since they last played.
// Rank #1 is called into the next match.
//
// TikTok/TikFinity sends no reliable "viewer left" event, so presence is
// inferred: a viewer is present while their last interaction (comment, like,
// share, gift, follow, join) is younger than the presence window. Stale
// viewers drop off the ranking and come back with their points on their next
// interaction.
type Board struct {
	mu       sync.Mutex
	presence time.Duration
	rows     map[string]*boardRow
}

type boardRow struct {
	id, name    string
	points      int64
	likes       int
	shares      int
	firstAt     time.Time // first points since the last match (tie-break)
	lastSeen    time.Time
	lastLike    time.Time
	lastShare   time.Time
	ready       bool // commented 5row or answered an invite
	skipped     bool // missed an invite: hidden until the next comment
	rank        int  // rank at the last Update (0 = not ranked)
	rankPoints  int64
	roseAt      time.Time
	roseTo      int
	praisedRank int // last rank praised aloud (0 = none)
}

// Standing is one ranked, present viewer.
type Standing struct {
	Rank   int
	ID     string
	Name   string
	Points int64
	Likes  int
	Shares int
	Ready  bool
	RoseAt time.Time // last time the viewer climbed by their own points
	LastLike,
	LastShare time.Time
}

// Rise: a viewer climbed to Rank by earning points.
type Rise struct {
	ID, Name string
	Rank     int
	At       time.Time
}

const boardMaxRows = 5000

func NewBoard(presence time.Duration) *Board {
	if presence <= 0 {
		presence = 5 * time.Minute
	}
	return &Board{presence: presence, rows: map[string]*boardRow{}}
}

func (b *Board) SetPresence(d time.Duration) {
	if d <= 0 {
		return
	}
	b.mu.Lock()
	b.presence = d
	b.mu.Unlock()
}

func (b *Board) row(id, name string, now time.Time) *boardRow {
	r := b.rows[id]
	if r == nil {
		if len(b.rows) >= boardMaxRows {
			b.pruneLocked(now)
		}
		r = &boardRow{id: id}
		b.rows[id] = r
	}
	if name != "" {
		r.name = name
	}
	r.lastSeen = now
	return r
}

// pruneLocked drops the half of the rows seen longest ago.
func (b *Board) pruneLocked(now time.Time) {
	type kv struct {
		id string
		t  time.Time
	}
	all := make([]kv, 0, len(b.rows))
	for id, r := range b.rows {
		all = append(all, kv{id, r.lastSeen})
	}
	sort.Slice(all, func(i, j int) bool { return all[i].t.Before(all[j].t) })
	for _, e := range all[:len(all)/2] {
		delete(b.rows, e.id)
	}
}

// Seen records an interaction of kind ("comment", "like", "share", "gift",
// "follow", "join") worth pts points; n is the like count for likes.
func (b *Board) Seen(id, name, kind string, n int, pts int64, now time.Time) {
	b.mu.Lock()
	defer b.mu.Unlock()
	r := b.row(id, name, now)
	if pts > 0 {
		if r.points == 0 {
			r.firstAt = now
		}
		r.points += pts
	}
	switch kind {
	case "like":
		r.likes += max(n, 1)
		r.lastLike = now
	case "share":
		r.shares++
		r.lastShare = now
	case "comment":
		r.skipped = false // a comment proves they are back at the keyboard
	}
}

// SetReady marks a viewer as willing to play (5row, or answered an invite).
func (b *Board) SetReady(id, name string, now time.Time) {
	b.mu.Lock()
	defer b.mu.Unlock()
	r := b.row(id, name, now)
	r.ready, r.skipped = true, false
}

// Skip hides a viewer who did not answer an invite until they comment again.
func (b *Board) Skip(id string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if r := b.rows[id]; r != nil {
		r.skipped, r.ready = true, false
	}
}

// Played spends a viewer's points: they entered a match, so the next one
// belongs to whoever is #1 then.
func (b *Board) Played(id string, reset bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	r := b.rows[id]
	if r == nil {
		return
	}
	r.ready = false
	if reset {
		r.points, r.likes, r.shares = 0, 0, 0
		r.rank, r.rankPoints, r.praisedRank = 0, 0, 0
		r.roseAt, r.roseTo = time.Time{}, 0
	}
}

// Present reports whether the viewer interacted within the presence window.
func (b *Board) Present(id string, now time.Time) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	r := b.rows[id]
	return r != nil && now.Sub(r.lastSeen) <= b.presence
}

// Ready reports whether a present viewer said they want to play.
func (b *Board) Ready(id string, now time.Time) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	r := b.rows[id]
	return r != nil && r.ready && now.Sub(r.lastSeen) <= b.presence
}

func (b *Board) Clear() {
	b.mu.Lock()
	b.rows = map[string]*boardRow{}
	b.mu.Unlock()
}

// rankedLocked: present, not skipped, with points or ready; most points
// first, then ready, then who reached their points first.
func (b *Board) rankedLocked(now time.Time, exclude func(id string) bool) []*boardRow {
	out := []*boardRow{}
	for _, r := range b.rows {
		if now.Sub(r.lastSeen) > b.presence || r.skipped || (r.points <= 0 && !r.ready) {
			continue
		}
		if exclude != nil && exclude(r.id) {
			continue
		}
		out = append(out, r)
	}
	sort.Slice(out, func(i, j int) bool {
		a, c := out[i], out[j]
		if a.points != c.points {
			return a.points > c.points
		}
		if a.ready != c.ready {
			return a.ready
		}
		if !a.firstAt.Equal(c.firstAt) {
			if a.firstAt.IsZero() || c.firstAt.IsZero() {
				return !a.firstAt.IsZero()
			}
			return a.firstAt.Before(c.firstAt)
		}
		return a.id < c.id
	})
	return out
}

func standing(r *boardRow, rank int) Standing {
	return Standing{Rank: rank, ID: r.id, Name: r.name, Points: r.points, Likes: r.likes, Shares: r.shares,
		Ready: r.ready, RoseAt: r.roseAt, LastLike: r.lastLike, LastShare: r.lastShare}
}

// Ranked returns the current standings without changing any rank memory.
func (b *Board) Ranked(now time.Time, exclude func(id string) bool) []Standing {
	b.mu.Lock()
	defer b.mu.Unlock()
	rs := b.rankedLocked(now, exclude)
	out := make([]Standing, len(rs))
	for i, r := range rs {
		out[i] = standing(r, i+1)
	}
	return out
}

// Update recomputes ranks and returns who climbed since the last Update. A
// climb counts only when the viewer earned points meanwhile (not when
// someone above them left), and only into the top `top` places.
func (b *Board) Update(now time.Time, exclude func(id string) bool, top int) []Rise {
	b.mu.Lock()
	defer b.mu.Unlock()
	rs := b.rankedLocked(now, exclude)
	ranked := make(map[string]bool, len(rs))
	var rises []Rise
	for i, r := range rs {
		rank := i + 1
		ranked[r.id] = true
		gained := r.points > r.rankPoints
		climbed := r.rank == 0 || rank < r.rank
		if gained && climbed && rank <= top && r.points > 0 {
			r.roseAt, r.roseTo, r.praisedRank = now, rank, 0 // a fresh climb may be praised again
			rises = append(rises, Rise{ID: r.id, Name: r.name, Rank: rank, At: now})
		}
		r.rank, r.rankPoints = rank, r.points
	}
	for id, r := range b.rows {
		if !ranked[id] {
			r.rank = 0 // dropped off: re-entering counts as a climb
			r.rankPoints = r.points
		}
	}
	return rises
}

// PraiseCandidate picks the most recent climber since `since` who still holds
// (or beats) the rank they climbed to and was not yet praised for it, and
// marks them praised.
func (b *Board) PraiseCandidate(now, since time.Time, exclude func(id string) bool, top int) (Rise, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	rs := b.rankedLocked(now, exclude)
	var best *boardRow
	bestRank := 0
	for i, r := range rs {
		rank := i + 1
		if rank > top {
			break
		}
		if r.roseAt.IsZero() || !r.roseAt.After(since) || rank > r.roseTo {
			continue
		}
		if r.praisedRank != 0 && r.praisedRank <= rank {
			continue // already praised for this place or a better one
		}
		if best == nil || r.roseAt.After(best.roseAt) || (r.roseAt.Equal(best.roseAt) && rank < bestRank) {
			best, bestRank = r, rank
		}
	}
	if best == nil {
		return Rise{}, false
	}
	best.praisedRank = bestRank
	return Rise{ID: best.id, Name: best.name, Rank: bestRank, At: best.roseAt}, true
}

// CleanName makes a TikTok name safe to show: no control/format characters
// (zero-width, bidi overrides), no emoji or symbol runs, collapsed spaces, at
// most max runes. Empty when nothing readable is left.
func CleanName(s string, maxRunes int) string {
	if maxRunes <= 0 {
		maxRunes = 20
	}
	var b strings.Builder
	n := 0
	space := false
	for _, r := range s {
		switch {
		case unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || unicode.Is(unicode.Co, r) || r == unicode.ReplacementChar:
			continue
		case unicode.IsSpace(r):
			space = n > 0
			continue
		case unicode.IsLetter(r) || unicode.IsDigit(r) || unicode.Is(unicode.Mn, r) || unicode.Is(unicode.Mc, r) || strings.ContainsRune("._-'", r):
		default:
			continue // emoji, symbols, other punctuation
		}
		if space {
			if n+1 >= maxRunes {
				break
			}
			b.WriteRune(' ')
			n++
			space = false
		}
		if n >= maxRunes {
			break
		}
		b.WriteRune(r)
		n++
	}
	return strings.TrimSpace(b.String())
}
