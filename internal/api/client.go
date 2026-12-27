// Package api is the HTTP client for the backend's /v1/tiktok/agent API
// (be/docs/tiktok_live_contract.md).
package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

type Player struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	AI   bool   `json:"ai,omitempty"`
}

// View is the match view.
type View struct {
	ID         string   `json:"id"`
	AgentID    string   `json:"agentId"`
	SessionID  string   `json:"sessionId"`
	Test       bool     `json:"test"`
	Status     string   `json:"status"` // PLAYING|FINISHED|CANCELLED
	X          Player   `json:"x"`
	O          Player   `json:"o"`
	Moves      [][2]int `json:"moves"`
	Turn       string   `json:"turn"`
	TurnSec    int      `json:"turnSeconds"`
	DeadlineAt int64    `json:"deadlineAt"`
	StartedAt  int64    `json:"startedAt"`
	EndedAt    int64    `json:"endedAt"`
	Winner     string   `json:"winner"`
	Reason     string   `json:"reason"`
	Line       [][2]int `json:"line"`
	HoldUntil  int64    `json:"holdUntil"`
	TwoEnd     bool     `json:"twoEnd"`
	Version    int      `json:"version"`
	LastMoveAt int64    `json:"lastMoveAt"`
	Position   string   `json:"position"`
	Board      string   `json:"board"`
}

const (
	StatusPlaying   = "PLAYING"
	StatusFinished  = "FINISHED"
	StatusCancelled = "CANCELLED"
)

// Mover returns the player whose turn it is.
func (v *View) Mover() Player {
	if v.Turn == "o" {
		return v.O
	}
	return v.X
}

type Settings struct {
	Enabled           bool `json:"enabled"`
	TurnSeconds       int  `json:"turnSeconds"`
	ResultHoldSeconds int  `json:"resultHoldSeconds"`
	MaxPointsPerEvent int  `json:"maxPointsPerEvent"`
	MaxEventsPerBatch int  `json:"maxEventsPerBatch"`
	AllowAI           bool `json:"allowAI"`
	TwoEnd            bool `json:"twoEnd"`
}

type Heartbeat struct {
	Mode       string            `json:"mode"`
	SessionID  string            `json:"sessionId"`
	Version    string            `json:"version"`
	Components map[string]string `json:"components"`
	EventCount int64             `json:"eventCount"`
	QueueLen   int               `json:"queueLen"`
	LastError  string            `json:"lastError"`
	LatencyMs  int64             `json:"latencyMs"`
}

type HeartbeatReply struct {
	ServerTime int64    `json:"serverTime"`
	Command    string   `json:"command,omitempty"`
	Settings   Settings `json:"settings"`
}

type Event struct {
	ID     string `json:"id"`
	Type   string `json:"type"`
	UserID string `json:"userId"`
	Name   string `json:"name"`
	Points int    `json:"points"`
}

type ScoreRow struct {
	UserID string `json:"userId"`
	Name   string `json:"name"`
	Points int64  `json:"points"`
}

type EventsReply struct {
	Accepted   int        `json:"accepted"`
	Duplicates int        `json:"duplicates"`
	Top        []ScoreRow `json:"top"`
}

// Error is the backend error shape {"error":{"code","message"}}.
type Error struct {
	Status  int
	Code    string `json:"code"`
	Message string `json:"message"`
}

func (e *Error) Error() string {
	if e.Code == "" {
		return fmt.Sprintf("http %d: %s", e.Status, e.Message)
	}
	return fmt.Sprintf("%s: %s", e.Code, e.Message)
}

// Code extracts the backend error code ("" when err is not an *Error).
func Code(err error) string {
	var e *Error
	if errors.As(err, &e) {
		return e.Code
	}
	return ""
}

type Client struct {
	BaseURL string
	Token   string
	HTTP    *http.Client
}

func New(base, token string) *Client {
	return &Client{BaseURL: strings.TrimRight(base, "/"), Token: token, HTTP: &http.Client{Timeout: 8 * time.Second}}
}

func (c *Client) do(ctx context.Context, method, path string, in, out any) error {
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.BaseURL+path, body)
	if err != nil {
		return err
	}
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("Authorization", "Bearer "+c.Token)
	req.Header.Set("User-Agent", "5row_tiktok_live")
	resp, err := c.HTTP.Do(req)
	if err != nil {
		// Never leak the token: url.Error contains only the URL.
		return err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if resp.StatusCode >= 400 {
		var env struct {
			Error Error `json:"error"`
		}
		e := &Error{Status: resp.StatusCode}
		if json.Unmarshal(raw, &env) == nil && env.Error.Code != "" {
			e.Code, e.Message = env.Error.Code, env.Error.Message
		} else {
			msg := strings.TrimSpace(string(raw))
			if len(msg) > 200 {
				msg = msg[:200]
			}
			e.Message = msg
		}
		return e
	}
	if out == nil || resp.StatusCode == http.StatusNoContent || len(raw) == 0 {
		return nil
	}
	return json.Unmarshal(raw, out)
}

func (c *Client) Heartbeat(ctx context.Context, hb Heartbeat) (HeartbeatReply, error) {
	var r HeartbeatReply
	err := c.do(ctx, http.MethodPost, "/v1/tiktok/agent/heartbeat", hb, &r)
	return r, err
}

func (c *Client) Events(ctx context.Context, session string, evs []Event) (EventsReply, error) {
	var r EventsReply
	err := c.do(ctx, http.MethodPost, "/v1/tiktok/agent/events", map[string]any{"sessionId": session, "events": evs}, &r)
	return r, err
}

func (c *Client) Leaderboard(ctx context.Context, session string) ([]ScoreRow, error) {
	var r struct {
		Top []ScoreRow `json:"top"`
	}
	err := c.do(ctx, http.MethodGet, "/v1/tiktok/agent/leaderboard?sessionId="+url.QueryEscape(session), nil, &r)
	return r.Top, err
}

func (c *Client) CreateMatch(ctx context.Context, session string, x, o Player) (*View, error) {
	var v View
	err := c.do(ctx, http.MethodPost, "/v1/tiktok/agent/matches", map[string]any{"sessionId": session, "x": x, "o": o}, &v)
	if err != nil {
		return nil, err
	}
	return &v, nil
}

func (c *Client) Current(ctx context.Context) (*View, error) {
	var r struct {
		Match *View `json:"match"`
	}
	err := c.do(ctx, http.MethodGet, "/v1/tiktok/agent/matches/current", nil, &r)
	return r.Match, err
}

func (c *Client) Move(ctx context.Context, id, playerID, cell string) (*View, error) {
	var v View
	err := c.do(ctx, http.MethodPost, "/v1/tiktok/agent/matches/"+url.PathEscape(id)+"/moves", map[string]any{"playerId": playerID, "cell": cell}, &v)
	if err != nil {
		return nil, err
	}
	return &v, nil
}

func (c *Client) End(ctx context.Context, id, reason string) (*View, error) {
	var v View
	err := c.do(ctx, http.MethodPost, "/v1/tiktok/agent/matches/"+url.PathEscape(id)+"/end", map[string]any{"reason": reason}, &v)
	if err != nil {
		return nil, err
	}
	return &v, nil
}

func (c *Client) Release(ctx context.Context, id string) error {
	return c.do(ctx, http.MethodPost, "/v1/tiktok/agent/matches/"+url.PathEscape(id)+"/release", nil, nil)
}
