package audio

import (
	"testing"
	"time"
)

func TestSpeakableName(t *testing.T) {
	bad := []string{"dm", "fuck"}
	cases := map[string]string{"alice_99": "alice 99", "x.y-z": "x y z", "<b>hi</b>": "bhib", "dm_lol": "bạn", "FUCKer": "bạn", "": "bạn", "🎉🎉": "bạn"}
	for in, want := range cases {
		if got := SpeakableName(in, bad); got != want {
			t.Errorf("SpeakableName(%q)=%q want %q", in, got, want)
		}
	}
	if HasBadWord("admin", bad) {
		t.Error("short words match whole words only")
	}
}

func TestQueuePriorityAndCooldown(t *testing.T) {
	m := NewManager(Settings{QueueMax: 3, MaxAge: time.Minute})
	m.Enqueue(Item{Text: "low", Priority: PrioLow}, 0)
	m.Enqueue(Item{Text: "high", Priority: PrioHigh}, 0)
	m.Enqueue(Item{Text: "norm", Priority: PrioNormal}, 0)
	if m.Enqueue(Item{Text: "low2", Priority: PrioLow}, 0) {
		t.Error("full queue should reject an equal-or-lower item")
	}
	if !m.Enqueue(Item{Text: "top", Priority: PrioTop}, 0) {
		t.Error("full queue should evict for a higher item")
	}
	var order []string
	for it := m.next(); it != nil; it = m.next() {
		order = append(order, it.Text)
	}
	if len(order) != 3 || order[0] != "top" || order[1] != "high" || order[2] != "norm" {
		t.Fatalf("order %v", order)
	}
	if !m.Enqueue(Item{Text: "a", Key: "k"}, time.Hour) || m.Enqueue(Item{Text: "b", Key: "k"}, time.Hour) {
		t.Error("cooldown")
	}
	m.SetMuted(true)
	if m.Enqueue(Item{Text: "c"}, 0) || m.next() != nil {
		t.Error("muted must drop")
	}
}

func TestStaleDropped(t *testing.T) {
	m := NewManager(Settings{QueueMax: 3, MaxAge: 10 * time.Millisecond})
	m.Enqueue(Item{Text: "old"}, 0)
	time.Sleep(20 * time.Millisecond)
	if m.next() != nil {
		t.Fatal("stale audio must not play")
	}
}
