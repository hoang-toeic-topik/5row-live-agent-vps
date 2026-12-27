package game

import (
	"errors"
	"testing"

	"github.com/caroarena/5row_tiktok_live/internal/config"
	"github.com/caroarena/5row_tiktok_live/internal/tikfinity"
)

func TestParseCell(t *testing.T) {
	ok := map[string]string{"H8": "H8", "h8": "H8", " a1 ": "A1", "O19": "O19", "o 19": "O19", "K-10": "K10", "H8!": "H8", "b12.": "B12"}
	for in, want := range ok {
		if got := ParseCell(in); got != want {
			t.Errorf("ParseCell(%q)=%q want %q", in, got, want)
		}
	}
	for _, in := range []string{"P1", "A0", "A20", "H08", "H", "hello H8", "H8 nice", "Z9", "A100", "!play", ""} {
		if got := ParseCell(in); got != "" {
			t.Errorf("ParseCell(%q)=%q want empty", in, got)
		}
	}
}

func TestParseCellNumeric(t *testing.T) {
	ok := map[string]string{"111": "A11", "112": "A12", "88": "H8", "8 10": "H10", "8-10": "H10", "12 5": "L5", "125": "L5", "1519": "O19", "15.19": "O19", " 810 ": "H10"}
	for in, want := range ok {
		if got := ParseCell(in); got != want {
			t.Errorf("ParseCell(%q)=%q want %q", in, got, want)
		}
	}
	for _, in := range []string{"1", "7", "16 1", "1 20", "1620", "10", "100", "12345", "0 5", "666"} {
		if got := ParseCell(in); got != "" {
			t.Errorf("ParseCell(%q)=%q want empty", in, got)
		}
	}
}

func TestQueuePopBest(t *testing.T) {
	q := NewQueue(10)
	for _, id := range []string{"a", "b", "c"} {
		q.Join(Viewer{ID: id})
	}
	pts := map[string]int64{"b": 50, "c": 50, "top-not-joined": 999}
	score := func(id string) int64 { return pts[id] }
	if r := q.Ranked(score); r[0].ID != "b" || r[1].ID != "c" || r[2].ID != "a" {
		t.Fatalf("ranked: %v", r)
	}
	for _, want := range []string{"b", "c", "a"} {
		if v, _ := q.PopBest(score); v.ID != want {
			t.Fatalf("PopBest=%s want %s", v.ID, want)
		}
	}
}

func TestPlayCommand(t *testing.T) {
	for _, c := range []string{"!play", "!PLAY", " !play ", "!chơi"} {
		if !IsPlayCommand(c) {
			t.Errorf("%q should be a play command", c)
		}
	}
	if IsPlayCommand("play") || IsPlayCommand("!play now") {
		t.Error("loose match")
	}
}

func TestQueueFairness(t *testing.T) {
	q := NewQueue(3)
	for i, id := range []string{"a", "b", "c"} {
		pos, err := q.Join(Viewer{ID: id})
		if err != nil || pos != i+1 {
			t.Fatalf("join %s: pos %d err %v", id, pos, err)
		}
	}
	if pos, err := q.Join(Viewer{ID: "a"}); !errors.Is(err, ErrQueued) || pos != 1 {
		t.Fatalf("duplicate join: %d %v", pos, err)
	}
	if _, err := q.Join(Viewer{ID: "d"}); !errors.Is(err, ErrQueueFull) {
		t.Fatalf("limit: %v", err)
	}
	v, _ := q.Pop()
	if v.ID != "a" {
		t.Fatalf("FIFO head = %s", v.ID)
	}
	// a re-joins at the back, not the front.
	if pos, _ := q.Join(Viewer{ID: "a"}); pos != 3 {
		t.Fatalf("rejoin pos %d", pos)
	}
	// PushFront restores a failed pop to the head without duplicating.
	b, _ := q.Pop()
	q.PushFront(b)
	q.PushFront(b)
	got := ""
	for _, v := range q.Snapshot() {
		got += v.ID
	}
	if got != "bca" {
		t.Fatalf("order %q want bca", got)
	}
	if !q.Remove("c") || q.Len() != 2 {
		t.Fatal("remove")
	}
}

func TestPoints(t *testing.T) {
	tb := config.Points{Like: 1, GiftPerDia: 10, Share: 5, Follow: 7, Comment: 2, Join: 0}
	cases := []struct {
		e    tikfinity.Event
		want int
	}{
		{tikfinity.Event{Type: tikfinity.TypeLike, Likes: 15}, 15},
		{tikfinity.Event{Type: tikfinity.TypeGift, Diamonds: 5}, 50},
		{tikfinity.Event{Type: tikfinity.TypeShare}, 5},
		{tikfinity.Event{Type: tikfinity.TypeFollow}, 7},
		{tikfinity.Event{Type: tikfinity.TypeComment}, 2},
		{tikfinity.Event{Type: tikfinity.TypeJoin}, 0},
		{tikfinity.Event{Type: tikfinity.TypeLike, Likes: -3}, 0},
	}
	for _, c := range cases {
		if got := Points(tb, c.e); got != c.want {
			t.Errorf("%+v: %d want %d", c.e, got, c.want)
		}
	}
}
