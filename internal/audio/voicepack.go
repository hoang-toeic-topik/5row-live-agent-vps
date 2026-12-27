package audio

// Voice pack: fixed lines pre-generated with ElevenLabs (two voices, "nam"
// and "nu", see tools/gen_voicepack.py) and played back-to-back by the
// overlay with the dynamic parts — viewer names from a small offline TTS
// (Piper) and board cells assembled from letter/number clips.
//
// Layout in the audio dir:
//
//	<AudioDir>/voicepack/manifest.json
//	<AudioDir>/voicepack/nam/<id>[.<k>].mp3
//	<AudioDir>/voicepack/nu/<id>[.<k>].mp3

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"math/rand"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Voices of the pack.
const (
	VoiceNam = "nam" // male: lines about the O player
	VoiceNu  = "nu"  // female: lines about the X player
)

// VoiceOfSide maps a board side to the pack voice ("" for neutral lines).
func VoiceOfSide(side string) string {
	switch strings.ToLower(side) {
	case "x":
		return VoiceNu
	case "o":
		return VoiceNam
	}
	return ""
}

// Situations spoken by the agent (lines.json "situation").
const (
	SitWelcome     = "welcome"
	SitPromo       = "promo"
	SitQueued      = "queued"
	SitNextUp      = "next_up" // the #1 on the leaderboard plays next
	SitMatchStart  = "match_start"
	SitVsAI        = "vs_ai"
	SitChampion    = "champion_stays"
	SitYourTurn    = "your_turn"
	SitMovePlayed  = "move_played"
	SitInvalidMove = "invalid_move"
	SitCellTaken   = "cell_taken"
	SitNotYourTurn = "not_your_turn"
	SitTimeoutWarn = "timeout_warn"
	SitTimeoutLoss = "timeout_loss"
	SitWin         = "win"
	SitLose        = "lose"
	SitDraw        = "draw"
	SitThanksLike  = "thanks_like"  // batched: Vars.Names
	SitThanksShare = "thanks_share" // batched: Vars.Names
	SitThanksGift  = "thanks_gift"
	SitFollow      = "follow"
	SitRankUp      = "rank_up"
	SitRankTop     = "rank_top"
	SitWaiting     = "waiting"
	SitCancelled   = "game_cancelled"
	SitGoodbye     = "goodbye"
)

// Shared clips, generated in both voices.
const (
	clipNameGeneric = "name.generic" // "bạn mới": unpronounceable / offensive names
	clipNameAI      = "name.ai"      // "5Row AI"
	clipAnd         = "join.and"     // "và"
	clipAndOthers   = "join.others"  // "và mọi người"
	maxNames        = 3              // {names}: at most 3 names, then "và mọi người"
)

// Who is a dynamic name.
type Who struct {
	Name string
	AI   bool
}

// Vars fill a line's placeholders.
type Vars struct {
	Name  Who    // {name}
	X, O  Who    // {x} {o}
	Cell  string // {cell}, portrait notation "H8" (A–O, 1–19)
	Names []Who  // {names}
}

// Part is one piece of a spoken sequence: a pack clip (path relative to the
// voicepack dir), or a name to synthesise with the name TTS (with a pack clip
// to use if that fails).
type Part struct {
	Clip     string `json:"clip,omitempty"`
	Name     string `json:"name,omitempty"`
	Fallback string `json:"fallback,omitempty"`
	Voice    string `json:"voice,omitempty"` // pack voice of the line (picks the Piper speaker)
}

type vpSeg struct {
	File   string `json:"file,omitempty"`
	Text   string `json:"text,omitempty"`
	SHA256 string `json:"sha256,omitempty"`
	Slot   string `json:"slot,omitempty"`
}

type vpLine struct {
	ID        string  `json:"id"`
	Situation string  `json:"situation"`
	Voice     string  `json:"voice"`
	Text      string  `json:"text"`
	Seq       []vpSeg `json:"seq"`
}

type vpManifest struct {
	Version int      `json:"version"`
	Model   string   `json:"model"`
	Lines   []vpLine `json:"lines"`
}

// Voicepack picks and assembles lines. Safe for concurrent use.
type Voicepack struct {
	Dir      string // label: the disk dir, or "embedded"
	FS       fs.FS  // pack root: manifest.json, nam/, nu/
	BadWords []string

	mu     sync.Mutex
	bySit  map[string][]*vpLine
	shared map[string]*vpLine // voice + "/" + id
	last   map[string]string  // choice key -> last line id
	rnd    *rand.Rand
	lines  int
}

// LoadVoicepack reads <dir>/manifest.json; lines whose clips are missing or
// do not match their sha256 are left out (those situations fall back to TTS).
func LoadVoicepack(dir string) (*Voicepack, error) {
	return LoadVoicepackFS(os.DirFS(dir), dir)
}

// LoadVoicepackFS loads a pack from any file system (e.g. the embedded one).
func LoadVoicepackFS(fsys fs.FS, label string) (*Voicepack, error) {
	dir := label
	b, err := fs.ReadFile(fsys, "manifest.json")
	if err != nil {
		return nil, err
	}
	var m vpManifest
	if err := json.Unmarshal(b, &m); err != nil {
		return nil, fmt.Errorf("voicepack manifest: %w", err)
	}
	v := &Voicepack{Dir: dir, FS: fsys, bySit: map[string][]*vpLine{}, shared: map[string]*vpLine{}, last: map[string]string{},
		rnd: rand.New(rand.NewSource(time.Now().UnixNano()))}
	bad := 0
	for i := range m.Lines {
		ln := &m.Lines[i]
		if (ln.Voice != VoiceNam && ln.Voice != VoiceNu) || ln.ID == "" || !v.filesOK(ln) {
			bad++
			continue
		}
		v.lines++
		v.shared[ln.Voice+"/"+ln.ID] = ln
		v.bySit[ln.Situation] = append(v.bySit[ln.Situation], ln)
	}
	if v.lines == 0 {
		return nil, fmt.Errorf("voicepack: no usable lines in %s (%d broken)", dir, bad)
	}
	return v, nil
}

func (v *Voicepack) filesOK(ln *vpLine) bool {
	for _, s := range ln.Seq {
		if s.Slot != "" {
			continue
		}
		if !validRel(s.File) {
			return false
		}
		f, err := v.FS.Open(s.File)
		if err != nil {
			return false
		}
		h := sha256.New()
		_, err = io.Copy(h, f)
		f.Close()
		if err != nil || (s.SHA256 != "" && !strings.EqualFold(hex.EncodeToString(h.Sum(nil)), s.SHA256)) {
			return false
		}
	}
	return true
}

// validRel accepts "nam/<file>.mp3" / "nu/<file>.mp3" only.
func validRel(rel string) bool {
	voice, name, ok := strings.Cut(rel, "/")
	return ok && (voice == VoiceNam || voice == VoiceNu) && name != "" && !strings.ContainsAny(name, `/\`) &&
		!strings.HasPrefix(name, ".") && strings.HasSuffix(strings.ToLower(name), ".mp3")
}

// SetBadWords updates the word filter used for names.
func (v *Voicepack) SetBadWords(bad []string) {
	v.mu.Lock()
	v.BadWords = append([]string(nil), bad...)
	v.mu.Unlock()
}

// HasClip: the pack file exists (checked again at play time).
func (v *Voicepack) HasClip(rel string) bool {
	if v == nil || !validRel(rel) {
		return false
	}
	st, err := fs.Stat(v.FS, rel)
	return err == nil && !st.IsDir()
}

// Lines is how many usable lines were loaded.
func (v *Voicepack) Lines() int {
	if v == nil {
		return 0
	}
	return v.lines
}

// Build picks a variant for the situation and returns its parts. side "x"/"o"
// prefers the female/male lines; "" picks among all. ok=false when no usable
// variant exists (the caller then speaks its TTS fallback).
func (v *Voicepack) Build(sit, side string, vars Vars) ([]Part, bool) {
	if v == nil {
		return nil, false
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	var cands []*vpLine
	want := VoiceOfSide(side)
	for _, ln := range v.bySit[sit] {
		if (want == "" || ln.Voice == want) && v.satisfiable(ln, vars) {
			cands = append(cands, ln)
		}
	}
	if len(cands) == 0 && want != "" { // no line in that voice: take any
		for _, ln := range v.bySit[sit] {
			if v.satisfiable(ln, vars) {
				cands = append(cands, ln)
			}
		}
	}
	if len(cands) == 0 {
		return nil, false
	}
	key := sit + "|" + want
	ln := pickNoRepeat(v.rnd, cands, v.last[key])
	v.last[key] = ln.ID
	return v.assemble(ln, vars)
}

func pickNoRepeat(r *rand.Rand, cands []*vpLine, last string) *vpLine {
	if len(cands) > 1 {
		pool := cands[:0:0]
		for _, c := range cands {
			if c.ID != last {
				pool = append(pool, c)
			}
		}
		if len(pool) > 0 {
			cands = pool
		}
	}
	return cands[r.Intn(len(cands))]
}

// satisfiable: every slot has a value and the shared clips it needs exist.
func (v *Voicepack) satisfiable(ln *vpLine, vars Vars) bool {
	for _, s := range ln.Seq {
		switch s.Slot {
		case "":
		case "name", "x", "o":
			if v.shared[ln.Voice+"/"+clipNameGeneric] == nil {
				return false // a name may need the generic clip
			}
		case "names":
			if len(vars.Names) == 0 || v.shared[ln.Voice+"/"+clipNameGeneric] == nil || v.shared[ln.Voice+"/"+clipAnd] == nil {
				return false
			}
			if len(vars.Names) > maxNames && v.shared[ln.Voice+"/"+clipAndOthers] == nil {
				return false
			}
		case "cell":
			l, n, ok := splitCell(vars.Cell)
			if !ok || v.shared[ln.Voice+"/letter."+l] == nil || v.shared[ln.Voice+"/num."+n] == nil {
				return false
			}
		default:
			return false
		}
	}
	return true
}

func (v *Voicepack) sharedClip(voice, id string) string {
	if ln := v.shared[voice+"/"+id]; ln != nil && len(ln.Seq) == 1 && ln.Seq[0].File != "" {
		return ln.Seq[0].File
	}
	return ""
}

func (v *Voicepack) namePart(voice string, w Who) Part {
	generic := v.sharedClip(voice, clipNameGeneric)
	if w.AI {
		if c := v.sharedClip(voice, clipNameAI); c != "" {
			return Part{Clip: c, Voice: voice}
		}
	}
	name, ok := SanitizeName(w.Name, v.BadWords)
	if !ok {
		return Part{Clip: generic, Voice: voice}
	}
	return Part{Name: name, Fallback: generic, Voice: voice}
}

func (v *Voicepack) assemble(ln *vpLine, vars Vars) ([]Part, bool) {
	var out []Part
	for _, s := range ln.Seq {
		switch s.Slot {
		case "":
			out = append(out, Part{Clip: s.File, Voice: ln.Voice})
		case "name":
			out = append(out, v.namePart(ln.Voice, vars.Name))
		case "x":
			out = append(out, v.namePart(ln.Voice, vars.X))
		case "o":
			out = append(out, v.namePart(ln.Voice, vars.O))
		case "names":
			names := vars.Names
			more := len(names) > maxNames
			if more {
				names = names[:maxNames]
			}
			for i, w := range names {
				if i > 0 && i == len(names)-1 && !more {
					out = append(out, Part{Clip: v.sharedClip(ln.Voice, clipAnd), Voice: ln.Voice})
				}
				out = append(out, v.namePart(ln.Voice, w))
			}
			if more {
				out = append(out, Part{Clip: v.sharedClip(ln.Voice, clipAndOthers), Voice: ln.Voice})
			}
		case "cell":
			l, n, _ := splitCell(vars.Cell)
			out = append(out, Part{Clip: v.sharedClip(ln.Voice, "letter."+l), Voice: ln.Voice}, Part{Clip: v.sharedClip(ln.Voice, "num."+n), Voice: ln.Voice})
		}
	}
	for _, p := range out {
		if p.Clip == "" && p.Name == "" {
			return nil, false
		}
	}
	return out, len(out) > 0
}

// splitCell "H8" -> ("H", "8"); letters A–O, numbers 1–19.
func splitCell(c string) (string, string, bool) {
	c = strings.ToUpper(strings.TrimSpace(c))
	if len(c) < 2 || c[0] < 'A' || c[0] > 'O' {
		return "", "", false
	}
	n, err := strconv.Atoi(c[1:])
	if err != nil || n < 1 || n > 19 {
		return "", "", false
	}
	return c[:1], strconv.Itoa(n), true
}
