// Package audio is a single-voice priority queue. Clips (static files from
// the audio dir) and TTS lines are resolved to files and played by the
// audio-enabled overlay page, one at a time, so LIVE Studio captures them
// exactly once through the overlay browser source.
package audio

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
)

// Priorities (higher plays first).
const (
	PrioLow    = 1 // welcome, like thanks
	PrioNormal = 5 // gifts, shares, queue
	PrioHigh   = 8 // turn prompts, match start
	PrioTop    = 10
)

type Item struct {
	Text  string // spoken via TTS (already filtered)
	Clip  string // static clip file name in the audio dir
	Voice string // TTS voice for this line ("" = Settings.Voice)
	// Parts, when set, is a voice-pack sequence played back-to-back; Text is
	// then only the fallback spoken by TTS if a clip is missing.
	Parts    []Part
	Priority int
	Key      string // cooldown key ("" = none)
	created  time.Time
	seq      int64
}

// Cue is what the overlay receives.
type Cue struct {
	ID     string   `json:"id"`
	URL    string   `json:"url"`
	URLs   []string `json:"urls,omitempty"` // a sequence: play back-to-back, report "ended" after the last
	Text   string   `json:"text,omitempty"`
	Volume float64  `json:"volume"`
}

type Settings struct {
	Muted    bool
	Volume   int
	Rate     float64
	Voice    string
	Gap      time.Duration
	MaxAge   time.Duration
	QueueMax int
	AudioDir string
	CacheDir string
	TTSMode  string // auto|elevenlabs|system|off
	BadWords []string
	// PackDir is the voice pack dir (<AudioDir>/voicepack); NameSpeakers maps
	// a pack voice (nam/nu) to a Piper speaker id for multi-speaker models.
	PackDir      string
	NameSpeakers map[string]string
}

type Status struct {
	Muted      bool   `json:"muted"`
	TTS        string `json:"tts"`
	TTSOK      bool   `json:"ttsOk"`
	NameTTS    string `json:"nameTts"`   // piper | sapi | espeak | generic (names in voice-pack lines)
	PackLines  int    `json:"packLines"` // usable voice-pack lines (0 = TTS only)
	Queue      int    `json:"queue"`
	Playing    string `json:"playing,omitempty"`
	Played     int64  `json:"played"`
	Dropped    int64  `json:"dropped"`
	LastError  string `json:"lastError,omitempty"`
	NoListener int64  `json:"noListener"` // cues with no audio overlay connected
}

type Manager struct {
	ElevenLabs *ElevenLabs
	System     TTS
	// Names reads viewer names inside voice-pack lines (Piper); System is its
	// fallback, then the pack's generic "bạn mới" clip.
	Names TTS
	// Play hands a cue to the overlay; returns how many clients got it.
	Play func(Cue) int
	Logf func(string, ...any)

	mu          sync.Mutex
	elDownUntil time.Time
	set         Settings
	items       []*Item
	cool        map[string]time.Time
	seq         int64
	wake        chan struct{}
	done        chan string
	st          Status
	playing     string
	stopping    chan struct{}
	pack        *Voicepack
}

// SetPack installs (or, with nil, removes) the voice pack.
func (m *Manager) SetPack(v *Voicepack) {
	m.mu.Lock()
	m.pack = v
	m.mu.Unlock()
}

// Pack is the installed voice pack (nil = none).
func (m *Manager) Pack() *Voicepack {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.pack
}

func NewManager(s Settings) *Manager {
	return &Manager{set: s, cool: map[string]time.Time{}, wake: make(chan struct{}, 1), done: make(chan string, 4), stopping: make(chan struct{}, 1)}
}

func (m *Manager) logf(f string, a ...any) {
	if m.Logf != nil {
		m.Logf(f, a...)
	}
}

func (m *Manager) Configure(s Settings) {
	m.mu.Lock()
	m.set = s
	m.mu.Unlock()
}

func (m *Manager) SetMuted(v bool) {
	m.mu.Lock()
	m.set.Muted = v
	if v {
		m.items = nil
	}
	m.mu.Unlock()
	if v {
		select {
		case m.stopping <- struct{}{}:
		default:
		}
	}
}

func (m *Manager) Muted() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.set.Muted
}

// Enqueue adds an item unless muted, rate-limited by its cooldown key, or the
// queue is full (then the lowest-priority item is dropped if lower).
func (m *Manager) Enqueue(it Item, cooldown time.Duration) bool {
	it.Text = Pronounce(it.Text)
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.set.Muted {
		return false
	}
	now := time.Now()
	if it.Key != "" && cooldown > 0 {
		if t, ok := m.cool[it.Key]; ok && now.Sub(t) < cooldown {
			return false
		}
		m.cool[it.Key] = now
		if len(m.cool) > 2000 {
			for k, t := range m.cool {
				if now.Sub(t) > time.Hour {
					delete(m.cool, k)
				}
			}
		}
	}
	m.seq++
	it.created, it.seq = now, m.seq
	max := m.set.QueueMax
	if max <= 0 {
		max = 12
	}
	if len(m.items) >= max {
		sort.Slice(m.items, func(i, j int) bool { return less(m.items[i], m.items[j]) })
		last := m.items[len(m.items)-1]
		if last.Priority >= it.Priority {
			m.st.Dropped++
			return false
		}
		m.items = m.items[:len(m.items)-1]
		m.st.Dropped++
	}
	m.items = append(m.items, &it)
	select {
	case m.wake <- struct{}{}:
	default:
	}
	return true
}

func less(a, b *Item) bool {
	if a.Priority != b.Priority {
		return a.Priority > b.Priority
	}
	return a.seq < b.seq
}

// Clear drops everything queued.
func (m *Manager) Clear() {
	m.mu.Lock()
	m.items = nil
	m.mu.Unlock()
}

// Done is called when the overlay reports a cue ended.
func (m *Manager) Done(id string) {
	select {
	case m.done <- id:
	default:
	}
}

func (m *Manager) next() *Item {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now()
	for len(m.items) > 0 {
		sort.Slice(m.items, func(i, j int) bool { return less(m.items[i], m.items[j]) })
		it := m.items[0]
		m.items = m.items[1:]
		if m.set.Muted {
			continue
		}
		if now.Sub(it.created) > m.set.MaxAge {
			m.st.Dropped++ // stale: never replay old audio
			continue
		}
		return it
	}
	return nil
}

func (m *Manager) tts(s Settings) TTS {
	switch s.TTSMode {
	case "off":
		return LogOnly{}
	case "elevenlabs":
		if m.ElevenLabs != nil && m.ElevenLabs.Available() && !m.elDown() {
			return m.ElevenLabs
		}
		if m.System != nil && m.System.Available() {
			return m.System
		}
	case "system":
		if m.System != nil && m.System.Available() {
			return m.System
		}
	default:
		if m.ElevenLabs != nil && m.ElevenLabs.Available() && !m.elDown() {
			return m.ElevenLabs
		}
		if m.System != nil && m.System.Available() {
			return m.System
		}
	}
	return LogOnly{}
}

func (m *Manager) elDown() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return time.Now().Before(m.elDownUntil)
}

// Status snapshot.
func (m *Manager) Status() Status {
	m.mu.Lock()
	s := m.st
	s.Muted = m.set.Muted
	s.Queue = len(m.items)
	s.Playing = m.playing
	set := m.set
	m.mu.Unlock()
	t := m.tts(set)
	s.TTS = t.Name()
	s.TTSOK = t.Name() != "log-only"
	s.NameTTS = m.nameTTS(set).Name()
	s.PackLines = m.Pack().Lines()
	return s
}

// Run plays items until ctx ends.
func (m *Manager) Run(ctx context.Context) {
	for {
		it := m.next()
		if it == nil {
			select {
			case <-ctx.Done():
				return
			case <-m.wake:
			case <-time.After(time.Second):
			}
			continue
		}
		m.playOne(ctx, it)
		m.mu.Lock()
		gap := m.set.Gap
		m.mu.Unlock()
		select {
		case <-ctx.Done():
			return
		case <-time.After(gap):
		}
	}
}

func (m *Manager) setErr(err error) {
	m.mu.Lock()
	m.st.LastError = err.Error()
	m.mu.Unlock()
	m.logf("audio: %v", err)
}

func (m *Manager) playOne(ctx context.Context, it *Item) {
	m.mu.Lock()
	set := m.set
	m.mu.Unlock()
	var url string
	var urls []string
	if len(it.Parts) > 0 {
		if u, ok := m.resolveParts(ctx, set, it.Parts); ok {
			urls, url = u, u[0]
		} else {
			m.logf("audio: voice-pack clip missing, falling back to TTS: %s", it.Text)
		}
	}
	if url != "" {
		// voice-pack sequence resolved
	} else if it.Clip != "" {
		name := filepath.Base(it.Clip)
		if st, err := os.Stat(filepath.Join(set.AudioDir, name)); err != nil || st.IsDir() {
			return // clip not installed: silently skip (TTS line follows separately)
		}
		url = "/media/clip/" + name
	} else if it.Text != "" {
		t := m.tts(set)
		sctx, cancel := context.WithTimeout(ctx, 25*time.Second)
		voice := set.Voice
		if it.Voice != "" {
			voice = it.Voice
		}
		name, err := t.Synth(sctx, it.Text, Options{Voice: voice, Rate: set.Rate}, set.CacheDir)
		cancel()
		if err != nil && t.Name() == "elevenlabs" && m.System != nil && m.System.Available() {
			// ElevenLabs down / key rejected: never go silent, fall back to the system voice.
			m.setErr(err)
			m.mu.Lock()
			m.elDownUntil = time.Now().Add(5 * time.Minute)
			m.mu.Unlock()
			t = m.System
			sctx, cancel = context.WithTimeout(ctx, 25*time.Second)
			name, err = t.Synth(sctx, it.Text, Options{Rate: set.Rate}, set.CacheDir)
			cancel()
		}
		if err != nil {
			if t.Name() != "log-only" {
				m.setErr(err)
			}
			m.logf("say (not played): %s", it.Text)
			return
		}
		url = "/media/tts/" + name
	} else {
		return
	}
	m.mu.Lock()
	m.seq++
	id := strconv.FormatInt(m.seq, 10)
	m.playing = it.Text + it.Clip
	m.mu.Unlock()
	defer func() {
		m.mu.Lock()
		m.playing = ""
		m.mu.Unlock()
	}()
	select { // a stale stop (mute while idle) must not cut this cue short
	case <-m.stopping:
	default:
	}
	n := 0
	if m.Play != nil {
		n = m.Play(Cue{ID: id, URL: url, URLs: urls, Text: it.Text, Volume: float64(set.Volume) / 100})
	}
	if n == 0 {
		m.mu.Lock()
		m.st.NoListener++
		m.mu.Unlock()
		m.logf("audio: no audio overlay connected; dropped %q", it.Text+it.Clip)
		return
	}
	m.mu.Lock()
	m.st.Played++
	m.mu.Unlock()
	m.logf("audio: playing %s", url)
	// Never block the queue on a lost "ended", but never start the next line
	// while this one may still be playing (the overlay would cut it off).
	wait := playTimeout(it.Text, set.Rate)
	if len(urls) > 0 {
		wait = seqTimeout(len(urls))
	}
	timeout := time.NewTimer(wait)
	defer timeout.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timeout.C:
			return
		case <-m.stopping:
			return
		case d := <-m.done:
			if d == id {
				return
			}
		}
	}
}

// playTimeout is how long to wait for the overlay's "ended": 15 s for clips
// and short lines, longer for long lines (Vietnamese TTS ≈ 12–15 chars/s).
func playTimeout(text string, rate float64) time.Duration {
	if rate < 0.5 {
		rate = 0.5
	}
	d := 5*time.Second + time.Duration(float64(len([]rune(text)))/8/rate*float64(time.Second))
	if d < 15*time.Second {
		d = 15 * time.Second
	}
	if d > 90*time.Second {
		d = 90 * time.Second
	}
	return d
}

// seqTimeout: a voice-pack sequence of n clips (each a few seconds at most).
func seqTimeout(n int) time.Duration {
	d := 5*time.Second + time.Duration(n)*2500*time.Millisecond
	if d < 15*time.Second {
		d = 15 * time.Second
	}
	if d > 90*time.Second {
		d = 90 * time.Second
	}
	return d
}

// nameTTS: Piper when installed, else the system voice, else none (the
// generic clip is used).
func (m *Manager) nameTTS(s Settings) TTS {
	if m.Names != nil && m.Names.Available() {
		return m.Names
	}
	if s.TTSMode != "off" && m.System != nil && m.System.Available() {
		return m.System
	}
	return genericOnly{}
}

type genericOnly struct{}

func (genericOnly) Name() string    { return "generic" }
func (genericOnly) Available() bool { return false }
func (genericOnly) Synth(context.Context, string, Options, string) (string, error) {
	return "", errors.New("no name TTS")
}

// resolveParts turns a voice-pack sequence into overlay URLs. ok=false when a
// pack clip is missing on disk (the caller falls back to TTS for the line).
func (m *Manager) resolveParts(ctx context.Context, s Settings, parts []Part) ([]string, bool) {
	if s.PackDir == "" {
		return nil, false
	}
	clipURL := func(rel string) (string, bool) {
		if !validRel(rel) {
			return "", false
		}
		st, err := os.Stat(filepath.Join(s.PackDir, filepath.FromSlash(rel)))
		if err != nil || st.IsDir() {
			return "", false
		}
		return "/media/vp/" + rel, true
	}
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if p.Clip != "" {
			u, ok := clipURL(p.Clip)
			if !ok {
				return nil, false
			}
			out = append(out, u)
			continue
		}
		if p.Name == "" {
			return nil, false
		}
		if u := m.synthName(ctx, s, p); u != "" {
			out = append(out, u)
			continue
		}
		u, ok := clipURL(p.Fallback)
		if !ok {
			return nil, false
		}
		out = append(out, u)
	}
	return out, len(out) > 0
}

// synthName reads a (sanitised) name with Piper, else the system voice; ""
// when neither works.
func (m *Manager) synthName(ctx context.Context, s Settings, p Part) string {
	try := func(t TTS, opt Options) string {
		if t == nil || !t.Available() {
			return ""
		}
		sctx, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		name, err := t.Synth(sctx, p.Name, opt, s.CacheDir)
		if err != nil {
			m.setErr(err)
			return ""
		}
		return "/media/tts/" + name
	}
	if u := try(m.Names, Options{Voice: s.NameSpeakers[p.Voice]}); u != "" {
		return u
	}
	if s.TTSMode == "off" {
		return ""
	}
	return try(m.System, Options{Rate: s.Rate})
}

// --- text helpers ---

// SpeakableName makes a TikTok handle safe to speak: bad words → "bạn",
// separators → spaces, max 24 runes.
func SpeakableName(name string, bad []string) string {
	if HasBadWord(name, bad) {
		return "bạn"
	}
	var b strings.Builder
	n := 0
	for _, r := range name {
		switch {
		case r == '_' || r == '.' || r == '-':
			b.WriteRune(' ')
		case unicode.IsLetter(r) || unicode.IsDigit(r) || r == ' ':
			b.WriteRune(r)
		default:
			continue
		}
		n++
		if n >= 24 {
			break
		}
	}
	s := strings.Join(strings.Fields(b.String()), " ")
	if s == "" {
		return "bạn"
	}
	return s
}

// HasBadWord: case-insensitive match on word boundaries for short words and
// substring for longer ones.
func HasBadWord(s string, bad []string) bool {
	low := strings.ToLower(s)
	fields := strings.FieldsFunc(low, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
	for _, w := range bad {
		w = strings.ToLower(strings.TrimSpace(w))
		if w == "" {
			continue
		}
		if len([]rune(w)) <= 3 {
			for _, f := range fields {
				if f == w {
					return true
				}
			}
			continue
		}
		if strings.Contains(low, w) {
			return true
		}
	}
	return false
}

// Fill replaces {key} placeholders.
func Fill(tpl string, vars map[string]string) string {
	for k, v := range vars {
		tpl = strings.ReplaceAll(tpl, "{"+k+"}", v)
	}
	return tpl
}

var pronounceRe = regexp.MustCompile(`(?i)\b5\s?row(\.online)?\b`)

// Pronounce rewrites brand words so Vietnamese TTS reads them right:
// "5row.online" -> "five row chấm online", "5row" -> "five row".
func Pronounce(text string) string {
	return pronounceRe.ReplaceAllStringFunc(text, func(m string) string {
		if strings.HasSuffix(strings.ToLower(m), ".online") {
			return "five row chấm online"
		}
		return "five row"
	})
}
