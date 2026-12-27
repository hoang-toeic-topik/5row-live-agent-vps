// Package game holds the viewer queue, comment parsing, the point table and
// the match controller that drives the backend.
package game

import (
	"errors"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"

	"github.com/caroarena/5row_tiktok_live/internal/config"
	"github.com/caroarena/5row_tiktok_live/internal/tikfinity"
)

// Portrait board: 15 columns A–O × 19 rows 1–19.
const (
	PortraitCols = 15
	PortraitRows = 19
)

var cellRe = regexp.MustCompile(`^\s*([A-Oa-o])\s*-?\s*(1[0-9]|[1-9])\s*[.!]?\s*$`)

var cellRevRe = regexp.MustCompile(`^\s*(1[0-9]|[1-9])\s*-?\s*([A-Oa-o])\s*[.!]?\s*$`) // "10H"

var numRe = regexp.MustCompile(`^\s*([1-9][0-9]?)(?:\s*[\s.,:x/-]\s*([1-9][0-9]?)|([0-9]{1,2}))?\s*$`)

// ParseCell returns the canonical portrait cell ("H8") for a comment that is
// only a coordinate, or "" when the comment is anything else.
//
// Letter form: "H8", "h 8", "K-10". Number form (column first, then row):
// "8 10", "8-10", "8.10" or digits only, e.g. "111" = column 1, row 11 = A11.
// Digits only are split so the column is one digit when both splits are
// valid ("111" → A11); "125" can only be column 12, row 5 → L5.
func ParseCell(comment string) string {
	if c := parseNumeric(comment); c != "" {
		return c
	}
	m := cellRe.FindStringSubmatch(comment)
	if m == nil {
		if r := cellRevRe.FindStringSubmatch(comment); r != nil {
			m = []string{r[0], r[2], r[1]}
		} else {
			return ""
		}
	}
	n, _ := strconv.Atoi(m[2])
	if n < 1 || n > PortraitRows {
		return ""
	}
	return strings.ToUpper(m[1]) + strconv.Itoa(n)
}

// ParseCellNumbered is ParseCell for a board with a number in every cell
// (1–285, row by row as drawn: cell = (row-1)*15 + column): digits alone are
// that cell; "8 10", "H8" and "10H" keep their meaning.
func ParseCellNumbered(comment string) string {
	if m := cellNumRe.FindStringSubmatch(comment); m != nil {
		n, _ := strconv.Atoi(m[1])
		if n < 1 || n > PortraitCols*PortraitRows {
			return ""
		}
		return string(rune('A'+(n-1)%PortraitCols)) + strconv.Itoa((n-1)/PortraitCols+1)
	}
	return ParseCell(comment)
}

var cellNumRe = regexp.MustCompile(`^\s*#?([1-9][0-9]{0,2})\s*[.!]?\s*$`)

func parseNumeric(comment string) string {
	m := numRe.FindStringSubmatch(comment)
	if m == nil {
		return ""
	}
	cell := func(col, row int) string {
		if col < 1 || col > PortraitCols || row < 1 || row > PortraitRows {
			return ""
		}
		return string(rune('A'+col-1)) + strconv.Itoa(row)
	}
	if m[2] != "" { // explicit separator
		c, _ := strconv.Atoi(m[1])
		r, _ := strconv.Atoi(m[2])
		return cell(c, r)
	}
	digits := m[1] + m[3]
	if len(digits) < 2 || len(digits) > 4 {
		return "" // a lone digit is chat, not a move
	}
	for split := 1; split <= 2 && split < len(digits); split++ {
		cs, rs := digits[:split], digits[split:]
		if rs[0] == '0' || len(rs) > 2 {
			continue
		}
		c, _ := strconv.Atoi(cs)
		r, _ := strconv.Atoi(rs)
		if v := cell(c, r); v != "" {
			return v
		}
	}
	return ""
}

// IsPlayCommand reports whether a comment asks to join the queue.
func IsPlayCommand(comment string) bool {
	c := strings.ToLower(strings.TrimSpace(comment))
	switch c {
	case "5row", "5 row", "!5row", "!play", "! play", "!choi", "!chơi", "ss", "!ss", "join", "!join", "tham gia", "thamgia", "!thamgia", "!tham gia":
		return true
	}
	return false
}

// Points computes interaction points for one normalised event.
func Points(t config.Points, e tikfinity.Event) int {
	switch e.Type {
	case tikfinity.TypeLike:
		return t.Like * max(e.Likes, 0)
	case tikfinity.TypeGift:
		return t.GiftPerDia * max(e.Diamonds, 0)
	case tikfinity.TypeShare:
		return t.Share
	case tikfinity.TypeFollow:
		return t.Follow
	case tikfinity.TypeComment:
		return t.Comment
	case tikfinity.TypeJoin:
		return t.Join
	}
	return 0
}

// Viewer is a queued TikTok viewer.
type Viewer struct {
	ID   string `json:"id"` // tt:<uniqueId>
	Name string `json:"name"`
}

var (
	ErrQueueFull = errors.New("queue full")
	ErrQueued    = errors.New("already queued")
	ErrPlaying   = errors.New("already playing")
)

// Queue holds the viewers who asked to play (comment !play / ss). Only they
// can be picked. PopBest picks the one with the most interaction points,
// earliest join first on ties, so rank #1 plays next only if they joined.
type Queue struct {
	mu    sync.Mutex
	limit int
	items []Viewer
}

func NewQueue(limit int) *Queue { return &Queue{limit: limit} }

func (q *Queue) SetLimit(n int) {
	q.mu.Lock()
	q.limit = n
	q.mu.Unlock()
}

// Join appends v and returns its 1-based position.
func (q *Queue) Join(v Viewer) (int, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	for i, it := range q.items {
		if it.ID == v.ID {
			return i + 1, ErrQueued
		}
	}
	if q.limit > 0 && len(q.items) >= q.limit {
		return 0, ErrQueueFull
	}
	q.items = append(q.items, v)
	return len(q.items), nil
}

// Pop removes and returns the head.
func (q *Queue) Pop() (Viewer, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if len(q.items) == 0 {
		return Viewer{}, false
	}
	v := q.items[0]
	q.items = q.items[1:]
	return v, true
}

// PopBest removes the queued viewer with the highest score (ties: earliest).
func (q *Queue) PopBest(score func(id string) int64) (Viewer, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if len(q.items) == 0 {
		return Viewer{}, false
	}
	best, bs := 0, score(q.items[0].ID)
	for i := 1; i < len(q.items); i++ {
		if s := score(q.items[i].ID); s > bs {
			best, bs = i, s
		}
	}
	v := q.items[best]
	q.items = append(q.items[:best], q.items[best+1:]...)
	return v, true
}

// Ranked returns the queue in the order PopBest would serve it.
func (q *Queue) Ranked(score func(id string) int64) []Viewer {
	out := q.Snapshot()
	sc := make(map[string]int64, len(out))
	for _, v := range out {
		sc[v.ID] = score(v.ID)
	}
	sort.SliceStable(out, func(i, j int) bool { return sc[out[i].ID] > sc[out[j].ID] })
	return out
}

// PushFront returns a viewer to the head (used when match creation fails).
func (q *Queue) PushFront(v Viewer) {
	q.mu.Lock()
	defer q.mu.Unlock()
	for _, it := range q.items {
		if it.ID == v.ID {
			return
		}
	}
	q.items = append([]Viewer{v}, q.items...)
}

func (q *Queue) Remove(id string) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	for i, it := range q.items {
		if it.ID == id {
			q.items = append(q.items[:i], q.items[i+1:]...)
			return true
		}
	}
	return false
}

func (q *Queue) Len() int {
	q.mu.Lock()
	defer q.mu.Unlock()
	return len(q.items)
}

func (q *Queue) Snapshot() []Viewer {
	q.mu.Lock()
	defer q.mu.Unlock()
	return append([]Viewer{}, q.items...)
}

func (q *Queue) Clear() {
	q.mu.Lock()
	q.items = nil
	q.mu.Unlock()
}
