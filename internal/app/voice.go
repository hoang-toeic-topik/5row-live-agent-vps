package app

import (
	"time"

	"github.com/caroarena/5row_tiktok_live/internal/api"
	"github.com/caroarena/5row_tiktok_live/internal/audio"
)

// line is one voice-pack situation inside a spoken sequence.
type line struct {
	sit  string
	side string // "x" -> female line, "o" -> male line, "" -> any
	vars audio.Vars
}

// say speaks the lines back-to-back from the voice pack (one overlay cue).
// If the pack is missing or any line has no usable variant, the TTS fallback
// text is spoken instead ("" = say nothing). Returns false when dropped.
//
// Other features (batched like/share thanks, rank-up praise, "#1 goes next")
// call it the same way, e.g.
//
//	a.say("", "", audio.PrioLow, "thanks", 5*time.Second,
//		line{sit: audio.SitThanksLike, vars: audio.Vars{Names: []audio.Who{{Name: "Lan"}, {Name: "Hùng"}}}})
func (a *App) say(fallback, ttsVoice string, prio int, key string, cool time.Duration, lines ...line) bool {
	var parts []audio.Part
	ok := false
	if vp := a.Audio.Pack(); vp != nil && len(lines) > 0 {
		ok = true
		for _, l := range lines {
			p, good := vp.Build(l.sit, l.side, l.vars)
			if !good {
				ok = false
				break
			}
			parts = append(parts, p...)
		}
	}
	if ok {
		return a.speak(audio.Item{Parts: parts, Text: fallback, Voice: ttsVoice, Priority: prio, Key: key}, cool)
	}
	if fallback == "" {
		return false
	}
	return a.speak(audio.Item{Text: fallback, Voice: ttsVoice, Priority: prio, Key: key}, cool)
}

func who(p api.Player) audio.Who { return audio.Who{Name: p.Name, AI: p.AI} }

func sideOf(m *api.View, pid string) string {
	if m != nil && pid == m.O.ID {
		return "o"
	}
	return "x"
}

// sampleVars fill the operator's "test a line" call.
func sampleVars() audio.Vars {
	return audio.Vars{Name: audio.Who{Name: "Minh Anh"}, X: audio.Who{Name: "Minh Anh"}, O: audio.Who{Name: "Tuấn"},
		Cell: "H8", Names: []audio.Who{{Name: "Lan"}, {Name: "Hùng"}}}
}
