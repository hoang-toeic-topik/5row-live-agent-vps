// Package fakebackend is a tiny in-memory implementation of the agent half
// of be/docs/tiktok_live_contract.md, for tests and the -fake-backend dev
// mode on machines without the real backend. It is NOT the game engine:
// five or more in a row wins, no one-end/two-end subtleties.
package fakebackend

import (
	"encoding/json"
	"math/rand"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/caroarena/5row_tiktok_live/internal/api"
)

const (
	Rows = 15 // engine rows (portrait columns A–O)
	Cols = 19 // engine cols (portrait rows 1–19)
)

type Server struct {
	Token    string
	Sandbox  bool
	Settings api.Settings

	mu         sync.Mutex
	lastHB     time.Time
	Heartbeats []api.Heartbeat
	stopCmd    bool
	seen       map[string]bool
	scores     map[string]map[string]*api.ScoreRow // session → user → row
	match      *api.View
	board      [Rows][Cols]byte
	Created    int
	Released   int
	MoveErrors map[string]int
	rnd        *rand.Rand
	stop       chan struct{}
}

func New(token string) *Server {
	s := &Server{
		Token: token, Sandbox: true,
		Settings: api.Settings{Enabled: true, TurnSeconds: 60, ResultHoldSeconds: 2, MaxPointsPerEvent: 5000, MaxEventsPerBatch: 50, AllowAI: true},
		seen:     map[string]bool{}, scores: map[string]map[string]*api.ScoreRow{}, MoveErrors: map[string]int{},
		rnd: rand.New(rand.NewSource(1)), stop: make(chan struct{}),
	}
	go s.loop()
	return s
}

// Close stops the background ticker.
func (s *Server) Close() { close(s.stop) }

// RequestStop makes the next heartbeat reply carry command "stop".
func (s *Server) RequestStop() {
	s.mu.Lock()
	s.stopCmd = true
	s.mu.Unlock()
}

func (s *Server) Stats() (created, released int, moveErrs map[string]int, hbs int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	m := map[string]int{}
	for k, v := range s.MoveErrors {
		m[k] = v
	}
	return s.Created, s.Released, m, len(s.Heartbeats)
}

func (s *Server) LastHeartbeat() (api.Heartbeat, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.Heartbeats) == 0 {
		return api.Heartbeat{}, false
	}
	return s.Heartbeats[len(s.Heartbeats)-1], true
}

func (s *Server) Top(session string) []api.ScoreRow {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.topLocked(session)
}

func now() int64 { return time.Now().UnixMilli() }

func errJSON(w http.ResponseWriter, status int, code, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(map[string]any{"error": map[string]string{"code": code, "message": msg}})
}

func okJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Authorization") != "Bearer "+s.Token {
		errJSON(w, 401, "AGENT_TOKEN_INVALID", "agent token is missing, wrong or revoked")
		return
	}
	p := strings.TrimPrefix(r.URL.Path, "/v1/tiktok/agent")
	if p == r.URL.Path {
		errJSON(w, 404, "NOT_FOUND", "not found")
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	switch {
	case r.Method == "POST" && p == "/heartbeat":
		var hb api.Heartbeat
		if json.NewDecoder(r.Body).Decode(&hb) != nil {
			errJSON(w, 400, "BAD_JSON", "bad json")
			return
		}
		s.lastHB = time.Now()
		s.Heartbeats = append(s.Heartbeats, hb)
		rep := api.HeartbeatReply{ServerTime: now(), Settings: s.Settings}
		if s.stopCmd {
			rep.Command, s.stopCmd = "stop", false
			s.cancelLocked("stopped by admin")
		}
		okJSON(w, 200, rep)
	case r.Method == "POST" && p == "/events":
		var in struct {
			SessionID string      `json:"sessionId"`
			Events    []api.Event `json:"events"`
		}
		if json.NewDecoder(r.Body).Decode(&in) != nil || in.SessionID == "" {
			errJSON(w, 400, "BAD_EVENTS", "bad events")
			return
		}
		if len(in.Events) > s.Settings.MaxEventsPerBatch {
			errJSON(w, 400, "TOO_MANY_EVENTS", "batch too large")
			return
		}
		acc, dup := 0, 0
		for _, e := range in.Events {
			k := in.SessionID + "|" + e.ID
			if s.seen[k] {
				dup++
				continue
			}
			s.seen[k] = true
			acc++
			pts := e.Points
			if pts > s.Settings.MaxPointsPerEvent {
				pts = s.Settings.MaxPointsPerEvent
			}
			if pts <= 0 {
				continue
			}
			sess := s.scores[in.SessionID]
			if sess == nil {
				sess = map[string]*api.ScoreRow{}
				s.scores[in.SessionID] = sess
			}
			row := sess[e.UserID]
			if row == nil {
				row = &api.ScoreRow{UserID: e.UserID, Name: e.Name}
				sess[e.UserID] = row
			}
			row.Points += int64(pts)
		}
		okJSON(w, 200, api.EventsReply{Accepted: acc, Duplicates: dup, Top: s.topLocked(in.SessionID)})
	case r.Method == "GET" && p == "/leaderboard":
		okJSON(w, 200, map[string]any{"top": s.topLocked(r.URL.Query().Get("sessionId"))})
	case r.Method == "POST" && p == "/matches":
		s.create(w, r)
	case r.Method == "GET" && p == "/matches/current":
		okJSON(w, 200, map[string]any{"match": s.viewLocked()})
	case r.Method == "POST" && strings.HasPrefix(p, "/matches/"):
		parts := strings.Split(strings.TrimPrefix(p, "/matches/"), "/")
		if len(parts) != 2 || s.match == nil || s.match.ID != parts[0] {
			errJSON(w, 404, "TIKTOK_MATCH_NOT_FOUND", "no such TikTok match")
			return
		}
		switch parts[1] {
		case "moves":
			s.move(w, r)
		case "end":
			var in struct {
				Reason string `json:"reason"`
			}
			json.NewDecoder(r.Body).Decode(&in)
			if s.match.Status == api.StatusPlaying {
				s.finishLocked("", "CANCELLED: "+in.Reason, api.StatusCancelled)
			}
			okJSON(w, 200, s.viewLocked())
		case "release":
			if s.match.Status == api.StatusPlaying {
				errJSON(w, 409, "TIKTOK_MATCH_PLAYING", "end the match first")
				return
			}
			s.match = nil
			s.Released++
			w.WriteHeader(204)
		default:
			errJSON(w, 404, "NOT_FOUND", "not found")
		}
	default:
		errJSON(w, 404, "NOT_FOUND", "not found")
	}
}

func (s *Server) topLocked(session string) []api.ScoreRow {
	out := []api.ScoreRow{}
	for _, r := range s.scores[session] {
		out = append(out, *r)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Points != out[j].Points {
			return out[i].Points > out[j].Points
		}
		return out[i].UserID < out[j].UserID
	})
	if len(out) > 10 {
		out = out[:10]
	}
	return out
}

func (s *Server) create(w http.ResponseWriter, r *http.Request) {
	var in struct {
		SessionID string     `json:"sessionId"`
		X         api.Player `json:"x"`
		O         api.Player `json:"o"`
	}
	if json.NewDecoder(r.Body).Decode(&in) != nil || in.SessionID == "" {
		errJSON(w, 400, "BAD_SESSION", "sessionId is required")
		return
	}
	if time.Since(s.lastHB) > 2*time.Minute {
		errJSON(w, 409, "AGENT_OFFLINE", "send a heartbeat before creating a match")
		return
	}
	norm := func(p *api.Player) bool {
		if p.AI {
			if !s.Settings.AllowAI {
				return false
			}
			p.ID, p.Name = "ai", "5Row AI"
			return true
		}
		if p.ID == "" {
			return false
		}
		if !strings.HasPrefix(p.ID, "tt:") {
			p.ID = "tt:" + p.ID
		}
		return true
	}
	if !norm(&in.X) || !norm(&in.O) || in.X.ID == in.O.ID {
		errJSON(w, 400, "BAD_PLAYERS", "two different players are required")
		return
	}
	if s.match != nil && s.match.Status == api.StatusPlaying {
		errJSON(w, 409, "TIKTOK_MATCH_BUSY", "the agent already has a match in progress")
		return
	}
	t := now()
	s.Created++
	s.board = [Rows][Cols]byte{}
	s.match = &api.View{
		ID: "00000000-0000-4000-8000-" + strconv.FormatInt(1e11+int64(s.Created), 10)[:12], AgentID: "fake-agent", SessionID: in.SessionID,
		Test: s.Sandbox, Status: api.StatusPlaying, X: in.X, O: in.O, Moves: [][2]int{}, Turn: "x",
		TurnSec: s.Settings.TurnSeconds, DeadlineAt: t + int64(s.Settings.TurnSeconds)*1000, StartedAt: t, LastMoveAt: t,
		Version: 1, Board: "19x15",
	}
	okJSON(w, 201, s.viewLocked())
}

// ParseCell: portrait letter A–O = engine row, number 1–19 = engine col+1.
func ParseCell(c string) (int, int, bool) {
	c = strings.ToUpper(strings.TrimSpace(c))
	if len(c) < 2 || len(c) > 3 || c[0] < 'A' || c[0] >= 'A'+Rows {
		return 0, 0, false
	}
	n, err := strconv.Atoi(c[1:])
	if err != nil || n < 1 || n > Cols {
		return 0, 0, false
	}
	return int(c[0] - 'A'), n - 1, true
}

func (s *Server) move(w http.ResponseWriter, r *http.Request) {
	var in struct {
		PlayerID string `json:"playerId"`
		Cell     string `json:"cell"`
	}
	json.NewDecoder(r.Body).Decode(&in)
	fail := func(status int, code, msg string) {
		s.MoveErrors[code]++
		errJSON(w, status, code, msg)
	}
	row, col, ok := ParseCell(in.Cell)
	if !ok {
		fail(400, "BAD_CELL", "cell must look like H8 (A–O, 1–19)")
		return
	}
	m := s.match
	if m.Status != api.StatusPlaying {
		fail(409, "TIKTOK_MATCH_OVER", "the match is over")
		return
	}
	pid := in.PlayerID
	if !strings.HasPrefix(pid, "tt:") {
		pid = "tt:" + pid
	}
	if pid != m.X.ID && pid != m.O.ID {
		fail(403, "NOT_A_PLAYER", "only the two seated players can move")
		return
	}
	if pid != m.Mover().ID {
		fail(409, "WRONG_TURN", "it is not this player's turn")
		return
	}
	if s.board[row][col] != 0 {
		fail(409, "CELL_OCCUPIED", "that cell is taken")
		return
	}
	s.applyLocked(row, col)
	okJSON(w, 200, s.viewLocked())
}

func (s *Server) applyLocked(row, col int) {
	m := s.match
	ch := byte('x')
	if m.Turn == "o" {
		ch = 'o'
	}
	s.board[row][col] = ch
	m.Moves = append(m.Moves, [2]int{row, col})
	m.Version++
	m.LastMoveAt = now()
	if line := s.five(row, col, ch); line != nil {
		m.Line = line
		s.finishLocked(m.Turn, "FIVE", api.StatusFinished)
		return
	}
	if len(m.Moves) == Rows*Cols {
		s.finishLocked("", "BOARD_FULL", api.StatusFinished)
		return
	}
	if m.Turn == "x" {
		m.Turn = "o"
	} else {
		m.Turn = "x"
	}
	m.DeadlineAt = now() + int64(m.TurnSec)*1000
}

func (s *Server) five(r, c int, ch byte) [][2]int {
	for _, d := range [][2]int{{0, 1}, {1, 0}, {1, 1}, {1, -1}} {
		line := [][2]int{{r, c}}
		for _, sg := range []int{1, -1} {
			rr, cc := r+sg*d[0], c+sg*d[1]
			for rr >= 0 && rr < Rows && cc >= 0 && cc < Cols && s.board[rr][cc] == ch {
				line = append(line, [2]int{rr, cc})
				rr, cc = rr+sg*d[0], cc+sg*d[1]
			}
		}
		if len(line) >= 5 {
			return line
		}
	}
	return nil
}

func (s *Server) finishLocked(winner, reason, status string) {
	m := s.match
	m.Status, m.Winner, m.Reason = status, winner, reason
	m.EndedAt = now()
	m.DeadlineAt = 0
	m.HoldUntil = m.EndedAt + int64(s.Settings.ResultHoldSeconds)*1000
	m.Version++
}

func (s *Server) cancelLocked(why string) {
	if s.match != nil && s.match.Status == api.StatusPlaying {
		s.finishLocked("", "CANCELLED: "+why, api.StatusCancelled)
	}
}

func (s *Server) viewLocked() *api.View {
	if s.match == nil {
		return nil
	}
	v := *s.match
	v.Moves = append([][2]int{}, s.match.Moves...)
	pos := make([]byte, Rows*Cols)
	for r := 0; r < Rows; r++ {
		for c := 0; c < Cols; c++ {
			b := s.board[r][c]
			if b == 0 {
				b = '.'
			}
			pos[r*Cols+c] = b
		}
	}
	v.Position = string(pos)
	return &v
}

// loop: AI moves, turn timeouts, agent staleness, hold expiry.
func (s *Server) loop() {
	t := time.NewTicker(200 * time.Millisecond)
	defer t.Stop()
	for {
		select {
		case <-s.stop:
			return
		case <-t.C:
		}
		s.mu.Lock()
		m := s.match
		n := now()
		switch {
		case m == nil:
		case m.Status != api.StatusPlaying:
			if n >= m.HoldUntil+60_000 { // the agent normally releases first
				s.match = nil
			}
		case time.Since(s.lastHB) > 2*time.Minute:
			s.cancelLocked("agent offline")
		case m.DeadlineAt > 0 && n >= m.DeadlineAt:
			w := "x"
			if m.Turn == "x" {
				w = "o"
			}
			s.finishLocked(w, "TIMEOUT", api.StatusFinished)
		case m.Mover().AI && n-m.LastMoveAt >= 900:
			s.aiMoveLocked()
		}
		s.mu.Unlock()
	}
}

func (s *Server) aiMoveLocked() {
	if len(s.match.Moves) == 0 {
		s.applyLocked(Rows/2, Cols/2)
		return
	}
	// Random empty neighbour of the last move, else any empty cell.
	last := s.match.Moves[len(s.match.Moves)-1]
	var cand [][2]int
	for dr := -1; dr <= 1; dr++ {
		for dc := -1; dc <= 1; dc++ {
			r, c := last[0]+dr, last[1]+dc
			if r >= 0 && r < Rows && c >= 0 && c < Cols && s.board[r][c] == 0 {
				cand = append(cand, [2]int{r, c})
			}
		}
	}
	if len(cand) == 0 {
		for r := 0; r < Rows; r++ {
			for c := 0; c < Cols; c++ {
				if s.board[r][c] == 0 {
					cand = append(cand, [2]int{r, c})
				}
			}
		}
	}
	if len(cand) == 0 {
		s.finishLocked("", "BOARD_FULL", api.StatusFinished)
		return
	}
	p := cand[s.rnd.Intn(len(cand))]
	s.applyLocked(p[0], p[1])
}
