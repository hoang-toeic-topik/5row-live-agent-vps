package game

import (
	"testing"
	"time"
)

func ids(st []Standing) []string {
	out := []string{}
	for _, s := range st {
		out = append(out, s.ID)
	}
	return out
}

func TestBoardRanksPresentViewersByPoints(t *testing.T) {
	t0 := time.Unix(1_000_000, 0)
	b := NewBoard(5 * time.Minute)
	b.Seen("a", "A", "like", 10, 10, t0)
	b.Seen("b", "B", "share", 0, 5, t0.Add(time.Second))
	b.Seen("c", "C", "join", 0, 0, t0) // present but no points: not ranked
	b.Seen("d", "D", "comment", 0, 1, t0)
	b.SetReady("e", "E", t0) // 0 points but ready: ranked last
	got := ids(b.Ranked(t0.Add(2*time.Second), nil))
	want := []string{"a", "b", "d", "e"}
	if len(got) != len(want) {
		t.Fatalf("got %v want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("got %v want %v", got, want)
		}
	}
	st := b.Ranked(t0.Add(2*time.Second), func(id string) bool { return id == "a" })
	if st[0].ID != "b" || st[0].Rank != 1 {
		t.Fatalf("exclude: %v", ids(st))
	}
	if s := b.Ranked(t0.Add(2*time.Second), nil)[0]; s.Likes != 10 || s.Points != 10 {
		t.Fatalf("likes/points: %+v", s)
	}
}

func TestBoardPresenceExpiry(t *testing.T) {
	t0 := time.Unix(1_000_000, 0)
	b := NewBoard(5 * time.Minute)
	b.Seen("a", "A", "like", 50, 50, t0)
	b.Seen("b", "B", "like", 5, 5, t0.Add(4*time.Minute))
	at := t0.Add(5*time.Minute + time.Second)
	if got := ids(b.Ranked(at, nil)); len(got) != 1 || got[0] != "b" {
		t.Fatalf("a went quiet 5 min ago and must drop off: %v", got)
	}
	if b.Present("a", at) || !b.Present("b", at) {
		t.Fatal("presence")
	}
	// any interaction brings them back with their points
	b.Seen("a", "A", "join", 0, 0, at)
	if st := b.Ranked(at, nil); st[0].ID != "a" || st[0].Points != 50 {
		t.Fatalf("returning viewer keeps points: %+v", st)
	}
}

func TestBoardSkipAndPlayed(t *testing.T) {
	t0 := time.Unix(1_000_000, 0)
	b := NewBoard(5 * time.Minute)
	b.Seen("a", "A", "like", 50, 50, t0)
	b.Seen("b", "B", "like", 5, 5, t0)
	b.Skip("a")
	if got := ids(b.Ranked(t0, nil)); len(got) != 1 || got[0] != "b" {
		t.Fatalf("skipped viewer must be hidden: %v", got)
	}
	b.Seen("a", "A", "like", 1, 1, t0) // a like does not undo the skip
	if got := ids(b.Ranked(t0, nil)); len(got) != 1 {
		t.Fatalf("like must not unskip: %v", got)
	}
	b.Seen("a", "A", "comment", 0, 1, t0)
	if got := ids(b.Ranked(t0, nil)); got[0] != "a" {
		t.Fatalf("a comment unskips: %v", got)
	}
	b.SetReady("a", "A", t0)
	b.Played("a", true)
	if st := b.Ranked(t0, nil); len(st) != 1 || st[0].ID != "b" {
		t.Fatalf("played viewer's points are spent: %v", ids(st))
	}
	if b.Ready("a", t0) {
		t.Fatal("played clears ready")
	}
}

func TestBoardRisesOnlyByOwnPoints(t *testing.T) {
	t0 := time.Unix(1_000_000, 0)
	b := NewBoard(5 * time.Minute)
	b.Seen("a", "A", "like", 30, 30, t0)
	b.Seen("b", "B", "like", 20, 20, t0)
	b.Seen("c", "C", "like", 10, 10, t0)
	b.Update(t0, nil, 8) // everyone enters
	// c overtakes b by liking
	b.Seen("c", "C", "like", 15, 15, t0.Add(time.Second))
	r := b.Update(t0.Add(time.Second), nil, 8)
	if len(r) != 1 || r[0].ID != "c" || r[0].Rank != 2 {
		t.Fatalf("rises: %+v", r)
	}
	// a leaves (presence expiry): b moves up without earning points → no rise
	b.Seen("b", "B", "join", 0, 0, t0.Add(5*time.Minute))
	b.Seen("c", "C", "join", 0, 0, t0.Add(5*time.Minute))
	r = b.Update(t0.Add(5*time.Minute+2*time.Second), nil, 8)
	if len(r) != 0 {
		t.Fatalf("moving up because someone left is not a climb: %+v", r)
	}
}

func TestBoardPraiseCandidate(t *testing.T) {
	t0 := time.Unix(1_000_000, 0)
	b := NewBoard(5 * time.Minute)
	b.Seen("a", "A", "like", 30, 30, t0)
	b.Seen("b", "B", "like", 20, 20, t0)
	b.Update(t0, nil, 8)
	b.Seen("b", "B", "like", 20, 20, t0.Add(time.Second)) // b → #1
	b.Update(t0.Add(time.Second), nil, 8)
	r, ok := b.PraiseCandidate(t0.Add(2*time.Second), t0.Add(500*time.Millisecond), nil, 8)
	if !ok || r.ID != "b" || r.Rank != 1 {
		t.Fatalf("praise: %+v %v", r, ok)
	}
	if _, ok := b.PraiseCandidate(t0.Add(3*time.Second), time.Time{}, nil, 8); ok {
		t.Fatal("same climb must not be praised twice")
	}
}

func TestCleanName(t *testing.T) {
	cases := map[string]string{
		"Nguyễn Văn A":               "Nguyễn Văn A",
		"🔥🔥ken_99🔥":                  "ken_99",
		"a\u200bb\u202ec\x07":        "abc",
		"   lots   of   space   ":    "lots of space",
		"💖💖💖":                        "",
		"abcdefghijklmnopqrstuvwxyz": "abcdefghijklmnopqrst",
	}
	for in, want := range cases {
		if got := CleanName(in, 20); got != want {
			t.Errorf("CleanName(%q) = %q, want %q", in, got, want)
		}
	}
}
