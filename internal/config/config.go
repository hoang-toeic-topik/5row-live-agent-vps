// Package config holds the agent's local settings (no secrets: the agent
// token and the TTS key live in the secret store, see package secret).
package config

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

// Points is the single interaction-point table (points only, never money).
type Points struct {
	Like       int `json:"like"`       // per like
	GiftPerDia int `json:"giftPerDia"` // per diamond
	Share      int `json:"share"`
	Follow     int `json:"follow"`
	Comment    int `json:"comment"`
	Join       int `json:"join"`
}

type Templates struct {
	Welcome    string `json:"welcome"`
	ThankGift  string `json:"thankGift"`
	ThankShare string `json:"thankShare"`
	Queued     string `json:"queued"`
	MatchStart string `json:"matchStart"`
	YourTurn   string `json:"yourTurn"`
	Win        string `json:"win"`
	Draw       string `json:"draw"`
	Waiting    string `json:"waiting"`
	Promo      string `json:"promo"`  // every PromoEverySec while live
	Leader     string `json:"leader"` // appended to Promo when someone leads
	// Leaderboard ("Bảng xếp hạng vào trận tiếp theo").
	Thanks      string `json:"thanks"`      // batched like/share thanks: {names}, {action}
	Invite      string `json:"invite"`      // calling #1 into the next match: {username}, {seconds}
	RankUp      string `json:"rankUp"`      // {username}, {rank}
	RankUpFirst string `json:"rankUpFirst"` // {username} climbed to #1
	VsAI        string `json:"vsAI"`        // match start vs the AI after the wait: {username}
	IdleInvite  string `json:"idleInvite"`  // nobody in line: every IdleInviteEverySec
}

type Config struct {
	APIBaseURL   string `json:"apiBaseUrl"`
	TikFinityURL string `json:"tikfinityUrl"`
	// SimulatorAllowRemote: the operator confirms the token is a sandbox
	// token, so the simulator may talk to a non-local backend.
	SimulatorAllowRemote bool `json:"simulatorAllowRemote"`

	Points    Points    `json:"points"`
	Templates Templates `json:"templates"`

	TurnSecondsDisplay int  `json:"turnSecondsDisplay"` // fallback when the View has no turnSeconds
	QueueLimit         int  `json:"queueLimit"`
	AllowAI            bool `json:"allowAI"`       // 1 queued viewer → labelled vs-AI match
	AIWaitSeconds      int  `json:"aiWaitSeconds"` // wait for a second human first
	WelcomeCooldownSec int  `json:"welcomeCooldownSec"`
	ThankCooldownSec   int  `json:"thankCooldownSec"` // per user
	AudioGapMs         int  `json:"audioGapMs"`       // silence between clips
	AudioMaxAgeSec     int  `json:"audioMaxAgeSec"`   // drop stale lines
	AudioQueueLimit    int  `json:"audioQueueLimit"`
	PromoEverySec      int  `json:"promoEverySec"` // 0 = off

	AudioDir   string            `json:"audioDir"`
	AudioClips map[string]string `json:"audioClips"` // event → file in AudioDir (move, gift, win, start, join)
	TTS        string            `json:"tts"`        // auto | elevenlabs | system | off
	Voice      string            `json:"voice"`      // ElevenLabs voice id / SAPI voice name / espeak voice
	Volume     int               `json:"volume"`     // 0–100 (overlay <audio> volume)
	Rate       float64           `json:"rate"`       // 0.7–1.3
	Muted      bool              `json:"muted"`
	BadWords   []string          `json:"badWords"`

	// VoiceX / VoiceO: optional ElevenLabs voice ids for the lines about the X
	// player (drawn as the girl) and the O player (the boy): your turn, winner.
	// Empty = Voice. SAPI/espeak have one Vietnamese voice and ignore them.
	VoiceX string `json:"voiceX"`
	VoiceO string `json:"voiceO"`

	// Background music in the audio overlay: a quiet loop under the voice,
	// ducked to MusicDuck % of MusicVolume while a line plays. MusicFile is a
	// file in AudioDir (e.g. a licensed track); empty = the built-in loop.
	// Muted silences the music too.
	Music       bool   `json:"music"`
	MusicVolume int    `json:"musicVolume"` // 0–100
	MusicDuck   int    `json:"musicDuck"`   // 0–100, % of MusicVolume while speaking
	MusicFile   string `json:"musicFile"`

	// The board on the overlay, as on 5row.online: neon (the old look), light,
	// dark, oak (gỗ đậm) or maple (gỗ nhạt); A–O / 1–19 around it (coords) or a
	// number in every cell (cells, then a comment "137" means cell 137).
	BoardTheme     string `json:"boardTheme"`
	BoardNumbering string `json:"boardNumbering"`
	// CamSlot keeps the bottom-right corner of the overlay for the streamer's
	// webcam (with a 5row.online banner above it); CamLive shows the webcam
	// there through the browser, otherwise the slot is see-through so the
	// LIVE Studio camera source can sit under it.
	CamSlot bool `json:"camSlot"`
	CamLive bool `json:"camLive"`

	// Leaderboard for the next match. A viewer is present while their last
	// interaction is younger than PresenceMinutes (TikTok sends no reliable
	// "left" event); stale viewers drop off. Rank #1 (points since they last
	// played) is called next: a viewer who has not commented 5row gets
	// InviteSeconds to comment anything, else the next one is called
	// (0 = call without waiting). BoardResetOnPlay spends their points.
	PresenceMinutes  int  `json:"presenceMinutes"`
	InviteSeconds    int  `json:"inviteSeconds"`
	BoardSize        int  `json:"boardSize"` // rows on the overlay
	BoardResetOnPlay bool `json:"boardResetOnPlay"`
	// Like/share thanks: one on-screen batch at most every ThanksBatchSec,
	// each viewer at most once per ThanksViewerCooldownSec (per kind), and a
	// spoken line at most every ThanksSpeakCooldownSec (0 = never spoken).
	ThanksBatchSec          int `json:"thanksBatchSec"`
	ThanksViewerCooldownSec int `json:"thanksViewerCooldownSec"`
	ThanksSpeakCooldownSec  int `json:"thanksSpeakCooldownSec"`
	// RankPraiseEverySec: at most this often, praise who just climbed (0 = off).
	RankPraiseEverySec int `json:"rankPraiseEverySec"`
	// IdleInviteEverySec: with no match and nobody in line (no AI or bot
	// game is started then), the IdleInvite line plays this often (0 = off).
	IdleInviteEverySec int `json:"idleInviteEverySec"`

	// Voice pack: fixed lines pre-generated with ElevenLabs in
	// <AudioDir>/voicepack (tools/gen_voicepack.py), names read by Piper.
	// Off, or no pack installed = the TTS templates above.
	Voicepack bool `json:"voicepack"`
	// Piper (offline TTS for names only). Empty PiperPath/PiperModel = look
	// for piper(.exe) and vi_VN-*.onnx in <AudioDir>/piper. PiperArgs go
	// before -m (e.g. ["-m","piper"] when PiperPath is python.exe).
	// PiperSpeakerNam/Nu: speaker ids for multi-speaker models ("" = default).
	PiperPath       string   `json:"piperPath"`
	PiperArgs       []string `json:"piperArgs"`
	PiperModel      string   `json:"piperModel"`
	PiperSpeakerNam string   `json:"piperSpeakerNam"`
	PiperSpeakerNu  string   `json:"piperSpeakerNu"`

	// OverlayWindow: at start the agent opens the overlay in its own
	// Chrome/Edge app window with autoplay allowed (sound without a click;
	// separate browser profile in <configDir>/overlay-browser). Capture that
	// window in TikTok LIVE Studio. The -no-overlay-window flag overrides it.
	OverlayWindow bool `json:"overlayWindow"`
}

// BoardThemes are the overlay's board looks, BoardNumberings its two numberings.
var (
	BoardThemes     = []string{"neon", "light", "dark", "oak", "maple"}
	BoardNumberings = []string{"coords", "cells"}
)

func oneOf(v string, list []string) bool {
	for _, s := range list {
		if v == s {
			return true
		}
	}
	return false
}

func Default() Config {
	return Config{
		APIBaseURL:   "https://api.5row.online",
		TikFinityURL: "ws://127.0.0.1:21213/",
		Points:       Points{Like: 1, GiftPerDia: 10, Share: 5, Follow: 5, Comment: 1, Join: 0},
		Templates: Templates{
			Welcome:     "Chào mừng {username}! Thả tim, chia sẻ để lên hạng 1 và đánh ván tiếp theo nhé.",
			ThankGift:   "Cảm ơn {username} đã tặng {gift}!",
			ThankShare:  "Cảm ơn {username} đã chia sẻ live!",
			Queued:      "{username} đang xếp hạng {pos}.",
			MatchStart:  "Trận mới: {x} cầm X, {o} cầm O. {x} đi trước!",
			YourTurn:    "{prev} đã đánh {cell}. Mời bạn {username} đánh nước tiếp theo!",
			Win:         "Chúc mừng {username} đã chiến thắng!",
			Draw:        "Trận đấu hòa!",
			Waiting:     "Thả tim, chia sẻ để lên hạng 1 và vào trận tiếp theo!",
			Promo:       "Ai thả tim, chia sẻ, tặng quà nhiều nhất sẽ xếp hạng 1 và được vào trận tiếp theo!",
			Leader:      "Hiện tại {username} đang dẫn đầu với {points} điểm.",
			Thanks:      "Cảm ơn {names} đã {action}!",
			Invite:      "Mời {username} vào trận tiếp theo! Comment bất kỳ trong {seconds} giây để nhận lượt nhé.",
			RankUp:      "{username} vừa lên hạng {rank}, cố lên!",
			RankUpFirst: "{username} vừa lên hạng 1, trận tiếp theo là của bạn!",
			VsAI:        "Chưa có đối thủ nên {username} sẽ đấu với máy nhé. Cố lên!",
			IdleInvite:  "Mời mọi người vào chơi! Thả tim, chia sẻ để lên hạng 1, ai xếp hạng 1 sẽ được đánh ván tiếp theo.",
		},
		PresenceMinutes:         5,
		InviteSeconds:           20,
		BoardSize:               8,
		BoardResetOnPlay:        true,
		ThanksBatchSec:          5,
		ThanksViewerCooldownSec: 30,
		ThanksSpeakCooldownSec:  45,
		RankPraiseEverySec:      75,
		IdleInviteEverySec:      60,
		PromoEverySec:           60,
		TurnSecondsDisplay:      60,
		QueueLimit:              30,
		AllowAI:                 true,
		AIWaitSeconds:           60,
		WelcomeCooldownSec:      8,
		ThankCooldownSec:        10,
		AudioGapMs:              300,
		AudioMaxAgeSec:          20,
		AudioQueueLimit:         12,
		AudioClips:              map[string]string{"move": "move.mp3", "gift": "gift.mp3", "win": "win.mp3", "start": "start.mp3"},
		TTS:                     "auto",
		Volume:                  90,
		Rate:                    1.0,
		Music:                   true,
		MusicVolume:             40,
		MusicDuck:               25,
		BoardTheme:              "maple",
		BoardNumbering:          "coords",
		CamSlot:                 true,
		CamLive:                 true,
		Voicepack:               true,
		OverlayWindow:           true,
		BadWords:                []string{"đm", "dm", "vcl", "vkl", "cặc", "lồn", "địt", "fuck", "shit", "bitch", "nigger"},
	}
}

// Dir is os.UserConfigDir()/5row_tiktok_live (created on demand).
func Dir() (string, error) {
	base, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	d := filepath.Join(base, "5row_tiktok_live")
	return d, os.MkdirAll(d, 0o700)
}

// Store loads and saves config.json.
type Store struct {
	Path string
	mu   sync.Mutex
	cur  Config
}

func Open(path string) (*Store, error) {
	s := &Store{Path: path, cur: Default()}
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		if s.cur.AudioDir == "" {
			s.cur.AudioDir = filepath.Join(filepath.Dir(path), "audio")
		}
		return s, s.save(s.cur)
	}
	if err != nil {
		return nil, err
	}
	c := Default()
	if err := json.Unmarshal(b, &c); err != nil {
		return nil, err
	}
	if c.AudioDir == "" {
		c.AudioDir = filepath.Join(filepath.Dir(path), "audio")
	}
	s.cur = c.Sanitised()
	return s, nil
}

func (s *Store) Get() Config {
	s.mu.Lock()
	defer s.mu.Unlock()
	c := s.cur
	c.AudioClips = cloneMap(s.cur.AudioClips)
	// never nil: the operator UI reads JSON null as a text field and would send
	// back a string, which the PUT /api/config decoder rejects
	c.BadWords = append([]string{}, s.cur.BadWords...)
	c.PiperArgs = append([]string{}, s.cur.PiperArgs...)
	return c
}

func (s *Store) Set(c Config) error {
	c = c.Sanitised()
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.save(c); err != nil {
		return err
	}
	s.cur = c
	return nil
}

func (s *Store) save(c Config) error {
	b, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(s.Path), 0o700); err != nil {
		return err
	}
	tmp := s.Path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, s.Path)
}

// Sanitised clamps values to safe ranges.
func (c Config) Sanitised() Config {
	clamp := func(v *int, lo, hi int) {
		if *v < lo {
			*v = lo
		}
		if *v > hi {
			*v = hi
		}
	}
	clamp(&c.QueueLimit, 2, 500)
	clamp(&c.TurnSecondsDisplay, 5, 600)
	clamp(&c.AIWaitSeconds, 0, 600)
	if c.AIWaitSeconds == 20 || c.AIWaitSeconds == 45 { // old defaults: wait a full minute for a second human
		c.AIWaitSeconds = 60
	}
	clamp(&c.WelcomeCooldownSec, 0, 3600)
	clamp(&c.ThankCooldownSec, 0, 3600)
	clamp(&c.AudioGapMs, 0, 5000)
	clamp(&c.AudioMaxAgeSec, 3, 300)
	clamp(&c.AudioQueueLimit, 1, 100)
	clamp(&c.Volume, 0, 100)
	clamp(&c.MusicVolume, 0, 100)
	clamp(&c.MusicDuck, 0, 100)
	if c.MusicFile = strings.TrimSpace(c.MusicFile); c.MusicFile != "" {
		c.MusicFile = filepath.Base(c.MusicFile) // a name inside AudioDir only
		if strings.HasPrefix(c.MusicFile, ".") {
			c.MusicFile = ""
		}
	}
	c.VoiceX, c.VoiceO = strings.TrimSpace(c.VoiceX), strings.TrimSpace(c.VoiceO)
	c.PiperPath, c.PiperModel = strings.TrimSpace(c.PiperPath), strings.TrimSpace(c.PiperModel)
	for _, sp := range []*string{&c.PiperSpeakerNam, &c.PiperSpeakerNu} {
		*sp = strings.TrimSpace(*sp)
		for _, r := range *sp {
			if r < '0' || r > '9' {
				*sp = ""
				break
			}
		}
	}
	if len(c.PiperArgs) > 8 {
		c.PiperArgs = c.PiperArgs[:8]
	}
	clamp(&c.PromoEverySec, 0, 3600)
	if c.Templates.YourTurn == "Đến lượt {username}, bạn hãy đánh tiếp nhé!" { // old default
		c.Templates.YourTurn = Default().Templates.YourTurn
	}
	switch c.Templates.Waiting { // old defaults: joining no longer needs a 5row comment
	case "Comment 5row để vào chơi!", "Comment ss để vào chơi!":
		c.Templates.Waiting = Default().Templates.Waiting
	}
	switch c.Templates.Welcome { // old defaults: joining is by rank, not a 5row comment
	case "Chào mừng {username}! Comment 5row để vào chơi nhé.", "Chào mừng {username}! Comment play hoặc ss để vào chơi nhé.":
		c.Templates.Welcome = Default().Templates.Welcome
	}
	if c.Templates.Queued == "{username} đã vào hàng chờ, vị trí {pos}." || c.Templates.Queued == "{username} đã sẵn sàng, đang xếp hạng {pos}." { // old default: {pos} is now the rank
		c.Templates.Queued = Default().Templates.Queued
	}
	if c.Templates.Promo == "Ai thả tim, chia sẻ, tặng quà nhiều nhất sẽ xếp hạng 1 và được vào trận tiếp theo. Nhớ comment 5row nhé!" {
		c.Templates.Promo = Default().Templates.Promo
	}
	clamp(&c.PresenceMinutes, 1, 120)
	clamp(&c.InviteSeconds, 0, 120)
	clamp(&c.BoardSize, 3, 10)
	clamp(&c.ThanksBatchSec, 1, 60)
	clamp(&c.ThanksViewerCooldownSec, 0, 3600)
	clamp(&c.ThanksSpeakCooldownSec, 0, 3600)
	if c.ThanksSpeakCooldownSec > 0 && c.ThanksSpeakCooldownSec < 30 {
		c.ThanksSpeakCooldownSec = 30 // spoken thanks stay rare
	}
	clamp(&c.IdleInviteEverySec, 0, 3600)
	if c.IdleInviteEverySec > 0 && c.IdleInviteEverySec < 30 {
		c.IdleInviteEverySec = 30
	}
	clamp(&c.RankPraiseEverySec, 0, 3600)
	if c.RankPraiseEverySec > 0 && c.RankPraiseEverySec < 30 {
		c.RankPraiseEverySec = 30
	}
	for _, t := range []*string{&c.Templates.Promo, &c.Templates.Leader} { // old join keywords
		*t = strings.ReplaceAll(*t, "comment play hoặc ss để đăng ký nhé", "comment 5row nhé")
		*t = strings.ReplaceAll(*t, "comment play hoặc ss", "comment 5row")
	}
	for _, p := range []*int{&c.Points.Like, &c.Points.GiftPerDia, &c.Points.Share, &c.Points.Follow, &c.Points.Comment, &c.Points.Join} {
		clamp(p, 0, 10000)
	}
	if c.Rate < 0.5 || c.Rate > 2 {
		c.Rate = 1
	}
	switch c.TTS {
	case "auto", "elevenlabs", "system", "off":
	default:
		c.TTS = "auto"
	}
	if c.AudioClips == nil {
		c.AudioClips = map[string]string{}
	}
	if !oneOf(c.BoardTheme, BoardThemes) {
		c.BoardTheme = "maple"
	}
	if !oneOf(c.BoardNumbering, BoardNumberings) {
		c.BoardNumbering = "coords"
	}
	return c
}

func cloneMap(m map[string]string) map[string]string {
	out := make(map[string]string, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}
