// Package tikfinity reads TikFinity Desktop's local WebSocket events and
// turns them into normalised interaction events. The simulator produces the
// same raw JSON, so both sources share Parse and the streak/dedup logic.
package tikfinity

import (
	"bytes"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"sync"
)

// Normalised event types (they match the backend's /events "type" values).
const (
	TypeComment = "comment"
	TypeLike    = "like"
	TypeGift    = "gift"
	TypeShare   = "share"
	TypeFollow  = "follow"
	TypeJoin    = "join"
)

// Room-state signals (not interactions).
const (
	RoomLive    = "live"    // roomUser / connected: TikFinity says the room is live
	RoomEnded   = "ended"   // streamEnd
	RoomUnknown = "unknown" // disconnected from TikTok
)

// Raw is the envelope TikFinity sends: {"event":"chat","data":{...}}.
type Raw struct {
	Event string  `json:"event"`
	Data  RawData `json:"data"`
}

// RawData holds the fields we use. TikFinity forwards TikTok-Live-Connector
// payloads, where several ids may arrive as numbers or strings.
type RawData struct {
	UniqueID       string   `json:"uniqueId"`
	UserID         flexStr  `json:"userId"`
	Nickname       string   `json:"nickname"`
	Comment        string   `json:"comment"`
	LikeCount      flexInt  `json:"likeCount"`
	TotalLikeCount flexInt  `json:"totalLikeCount"`
	DiamondCount   flexInt  `json:"diamondCount"`
	RepeatCount    flexInt  `json:"repeatCount"`
	RepeatEnd      flexBool `json:"repeatEnd"`
	GiftID         flexStr  `json:"giftId"`
	GiftType       flexInt  `json:"giftType"`
	GiftName       string   `json:"giftName"`
	GroupID        flexStr  `json:"groupId"`
	MsgID          flexStr  `json:"msgId"`
	CreateTime     flexStr  `json:"createTime"`
	ViewerCount    flexInt  `json:"viewerCount"`
}

// Event is a normalised interaction.
type Event struct {
	ID       string `json:"id"`   // dedup key (msgId or synthetic)
	Type     string `json:"type"` // comment|like|gift|share|follow|join
	UserID   string `json:"userId"`
	Name     string `json:"name"`
	Comment  string `json:"comment,omitempty"`
	Likes    int    `json:"likes,omitempty"`
	Diamonds int    `json:"diamonds,omitempty"` // total for the gift (per-gift diamonds × repeat count)
	GiftName string `json:"giftName,omitempty"`
	Repeat   int    `json:"repeat,omitempty"`
}

// Result of parsing one frame.
type Result struct {
	Event   *Event // set for an interaction that should be counted
	Room    string // set for room-state signals
	Pending bool   // gift streak still running (counted at repeatEnd)
	Ignored string // why the frame was ignored (unknown type, missing user…)
}

// Parse decodes one TikFinity frame.
func Parse(raw []byte) (Result, error) {
	var r Raw
	if err := json.Unmarshal(raw, &r); err != nil {
		return Result{}, fmt.Errorf("tikfinity: bad json: %w", err)
	}
	return Normalise(r), nil
}

// Normalise maps a decoded frame to a Result.
func Normalise(r Raw) Result {
	ev := strings.ToLower(strings.TrimSpace(r.Event))
	d := r.Data
	switch ev {
	case "roomuser", "connected":
		return Result{Room: RoomLive}
	case "streamend", "livestreamend":
		return Result{Room: RoomEnded}
	case "disconnected":
		return Result{Room: RoomUnknown}
	}
	user := strings.TrimSpace(d.UniqueID)
	if user == "" {
		user = strings.TrimSpace(string(d.UserID))
	}
	if user == "" {
		return Result{Ignored: "no user"}
	}
	name := strings.TrimSpace(d.UniqueID)
	if name == "" {
		name = strings.TrimSpace(d.Nickname)
	}
	e := &Event{UserID: user, Name: name}
	switch ev {
	case "chat", "comment":
		e.Type = TypeComment
		e.Comment = strings.TrimSpace(d.Comment)
		if e.Comment == "" {
			return Result{Ignored: "empty comment"}
		}
	case "like":
		e.Type = TypeLike
		e.Likes = int(d.LikeCount)
		if e.Likes <= 0 {
			e.Likes = 1
		}
	case "gift":
		// Streakable gifts (giftType 1) send one frame per repeat; only the
		// frame with repeatEnd carries the final count.
		if int(d.GiftType) == 1 && !bool(d.RepeatEnd) {
			return Result{Pending: true}
		}
		e.Type = TypeGift
		rep := int(d.RepeatCount)
		if rep <= 0 {
			rep = 1
		}
		e.Repeat = rep
		e.Diamonds = int(d.DiamondCount) * rep
		e.GiftName = d.GiftName
	case "share", "social":
		e.Type = TypeShare
	case "follow":
		e.Type = TypeFollow
	case "member", "join":
		e.Type = TypeJoin
	default:
		return Result{Ignored: "event " + ev}
	}
	e.ID = eventID(ev, d, e)
	return Result{Event: e}
}

func eventID(ev string, d RawData, e *Event) string {
	if e.Type == TypeGift {
		// A streak's msgId may differ per repeat frame; the streak itself is
		// identified by user + gift + groupId (falls back to msgId).
		if d.GroupID != "" {
			return "gift:" + e.UserID + ":" + string(d.GiftID) + ":" + string(d.GroupID)
		}
	}
	if d.MsgID != "" && d.MsgID != "0" {
		return ev + ":" + string(d.MsgID)
	}
	// No msgId: hash the frame contents. Identical frames dedup, which is
	// what we want for re-delivered frames.
	h := sha1.New()
	fmt.Fprintf(h, "%s|%s|%s|%d|%d|%s|%s|%s", ev, e.UserID, e.Comment, e.Likes, e.Repeat, d.GiftID, d.CreateTime, d.TotalLikeCount.String())
	return ev + ":h:" + hex.EncodeToString(h.Sum(nil))[:16]
}

// Dedup remembers the last N ids.
type Dedup struct {
	mu   sync.Mutex
	seen map[string]struct{}
	ring []string
	pos  int
}

func NewDedup(n int) *Dedup {
	if n <= 0 {
		n = 4096
	}
	return &Dedup{seen: make(map[string]struct{}, n), ring: make([]string, n)}
}

// Seen reports whether id was seen before and records it.
func (d *Dedup) Seen(id string) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	if _, ok := d.seen[id]; ok {
		return true
	}
	if old := d.ring[d.pos]; old != "" {
		delete(d.seen, old)
	}
	d.ring[d.pos] = id
	d.pos = (d.pos + 1) % len(d.ring)
	d.seen[id] = struct{}{}
	return false
}

func (d *Dedup) Reset() {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.seen = make(map[string]struct{}, len(d.ring))
	d.ring = make([]string, len(d.ring))
	d.pos = 0
}

// --- lenient JSON scalars ---

type flexStr string

func (f *flexStr) UnmarshalJSON(b []byte) error {
	b = bytes.TrimSpace(b)
	if len(b) == 0 || string(b) == "null" {
		*f = ""
		return nil
	}
	if b[0] == '"' {
		var s string
		if err := json.Unmarshal(b, &s); err != nil {
			return err
		}
		*f = flexStr(s)
		return nil
	}
	*f = flexStr(string(b)) // number or bool literal as text
	return nil
}

type flexInt int64

func (f flexInt) String() string { return strconv.FormatInt(int64(f), 10) }

func (f *flexInt) UnmarshalJSON(b []byte) error {
	b = bytes.TrimSpace(b)
	s := strings.Trim(string(b), `"`)
	if s == "" || s == "null" {
		*f = 0
		return nil
	}
	if n, err := strconv.ParseInt(s, 10, 64); err == nil {
		*f = flexInt(n)
		return nil
	}
	if x, err := strconv.ParseFloat(s, 64); err == nil {
		*f = flexInt(int64(x))
		return nil
	}
	*f = 0
	return nil
}

type flexBool bool

func (f *flexBool) UnmarshalJSON(b []byte) error {
	s := strings.ToLower(strings.Trim(strings.TrimSpace(string(b)), `"`))
	*f = flexBool(s == "true" || s == "1")
	return nil
}
