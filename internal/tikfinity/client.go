package tikfinity

import (
	"context"
	"sync"
	"time"

	"github.com/coder/websocket"
)

// Client connects to TikFinity's local WebSocket and hands every frame to
// Handle. It reconnects with exponential backoff (1 s … 30 s) until Stop.
type Client struct {
	URL    string
	Handle func(raw []byte)
	Logf   func(format string, args ...any)

	mu        sync.Mutex
	connected bool
	lastErr   string
	lastFrame time.Time
	cancel    context.CancelFunc
	done      chan struct{}
}

type ClientStatus struct {
	Running   bool   `json:"running"`
	Connected bool   `json:"connected"`
	LastError string `json:"lastError,omitempty"`
	LastFrame int64  `json:"lastFrame,omitempty"`
}

func (c *Client) Start() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.cancel != nil {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	c.cancel = cancel
	c.done = make(chan struct{})
	go c.run(ctx, c.done)
}

func (c *Client) Stop() {
	c.mu.Lock()
	cancel, done := c.cancel, c.done
	c.cancel = nil
	c.mu.Unlock()
	if cancel != nil {
		cancel()
		<-done
	}
}

func (c *Client) Status() ClientStatus {
	c.mu.Lock()
	defer c.mu.Unlock()
	s := ClientStatus{Running: c.cancel != nil, Connected: c.connected, LastError: c.lastErr}
	if !c.lastFrame.IsZero() {
		s.LastFrame = c.lastFrame.UnixMilli()
	}
	return s
}

func (c *Client) logf(f string, a ...any) {
	if c.Logf != nil {
		c.Logf(f, a...)
	}
}

func (c *Client) run(ctx context.Context, done chan struct{}) {
	defer close(done)
	backoff := time.Second
	for ctx.Err() == nil {
		err := c.once(ctx, &backoff)
		c.mu.Lock()
		c.connected = false
		if err != nil && ctx.Err() == nil {
			c.lastErr = err.Error()
		}
		c.mu.Unlock()
		if ctx.Err() != nil {
			return
		}
		c.logf("tikfinity: disconnected (%v); retry in %s", err, backoff)
		select {
		case <-ctx.Done():
			return
		case <-time.After(backoff):
		}
		backoff *= 2
		if backoff > 30*time.Second {
			backoff = 30 * time.Second
		}
	}
}

func (c *Client) once(ctx context.Context, backoff *time.Duration) error {
	dctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	conn, _, err := websocket.Dial(dctx, c.URL, nil)
	cancel()
	if err != nil {
		return err
	}
	defer conn.CloseNow()
	conn.SetReadLimit(1 << 20)
	c.mu.Lock()
	c.connected = true
	c.lastErr = ""
	c.mu.Unlock()
	c.logf("tikfinity: connected to %s", c.URL)
	*backoff = time.Second
	for {
		_, data, err := conn.Read(ctx)
		if err != nil {
			return err
		}
		c.mu.Lock()
		c.lastFrame = time.Now()
		c.mu.Unlock()
		if c.Handle != nil {
			c.Handle(data)
		}
	}
}
