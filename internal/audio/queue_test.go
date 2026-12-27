package audio

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"
)

type fakeTTS struct {
	mu     sync.Mutex
	voices []string
}

func (*fakeTTS) Name() string    { return "fake" }
func (*fakeTTS) Available() bool { return true }
func (f *fakeTTS) Synth(_ context.Context, text string, opt Options, _ string) (string, error) {
	f.mu.Lock()
	f.voices = append(f.voices, opt.Voice)
	f.mu.Unlock()
	return "x.wav", nil
}

// One line at a time: the next cue is sent only after the overlay reports the
// current one ended, a mute toggled while idle must not cut the next line
// short, and Item.Voice overrides the default voice.
func TestOneLineAtATimeAndVoice(t *testing.T) {
	m := NewManager(Settings{QueueMax: 5, MaxAge: time.Minute, TTSMode: "system", Voice: "def"})
	f := &fakeTTS{}
	m.System = f
	cues := make(chan Cue, 4)
	m.Play = func(c Cue) int { cues <- c; return 1 }
	m.SetMuted(true) // leaves a stop signal behind while nothing plays
	m.SetMuted(false)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go m.Run(ctx)
	m.Enqueue(Item{Text: "lượt của X", Voice: "girl", Priority: PrioHigh}, 0)
	m.Enqueue(Item{Text: "khuyến mãi", Priority: PrioLow}, 0)
	var first Cue
	select {
	case first = <-cues:
	case <-time.After(2 * time.Second):
		t.Fatal("first cue not played")
	}
	select {
	case c := <-cues:
		t.Fatalf("second cue %q started before the first ended", c.Text)
	case <-time.After(400 * time.Millisecond):
	}
	m.Done(first.ID)
	select {
	case <-cues:
	case <-time.After(2 * time.Second):
		t.Fatal("second cue not played after the first ended")
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if strings.Join(f.voices, ",") != "girl,def" {
		t.Fatalf("voices %v", f.voices)
	}
}

func TestPlayTimeout(t *testing.T) {
	if d := playTimeout("ngắn", 1); d != 15*time.Second {
		t.Errorf("short line %v", d)
	}
	long := strings.Repeat("a", 200) // ~15 s of speech
	if d := playTimeout(long, 1); d < 25*time.Second || d > 40*time.Second {
		t.Errorf("long line %v", d)
	}
	if playTimeout(long, 0.7) <= playTimeout(long, 1) {
		t.Error("slower speech waits longer")
	}
	if d := playTimeout(strings.Repeat("a", 5000), 1); d != 90*time.Second {
		t.Errorf("cap %v", d)
	}
}
