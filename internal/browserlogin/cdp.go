package browserlogin

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
)

// transport carries CDP messages to and from the browser.
type transport interface {
	send(ctx context.Context, msg []byte) error
	recv() ([]byte, error)
	close()
}

// pipeTransport talks to a browser started with --remote-debugging-pipe:
// commands go to its fd 3, replies come from its fd 4, each message ended by
// a NUL byte. Nothing listens on the network, so no other local user or
// process can attach to the sign-in window.
type pipeTransport struct {
	sem chan struct{} // one writer at a time; acquiring it honours ctx
	w   *os.File
	r   *bufio.Reader
	rf  *os.File
}

func newPipeTransport(w, r *os.File) *pipeTransport {
	return &pipeTransport{sem: make(chan struct{}, 1), w: w, r: bufio.NewReaderSize(r, 1<<20), rf: r}
}

// send writes one message. A browser that stops reading fills the pipe, so
// the write ends when ctx does; the stream may then hold half a message, so
// the transport is closed.
func (p *pipeTransport) send(ctx context.Context, msg []byte) error {
	select {
	case p.sem <- struct{}{}:
	case <-ctx.Done():
		return ctx.Err()
	}
	defer func() { <-p.sem }()
	done, watcher := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(watcher)
		select {
		case <-ctx.Done():
			_ = p.w.SetWriteDeadline(time.Unix(1, 0))
		case <-done:
		}
	}()
	_, err := p.w.Write(append(msg, 0))
	close(done)
	<-watcher
	if err != nil {
		if ctx.Err() != nil {
			p.close()
			return ctx.Err()
		}
		return err
	}
	_ = p.w.SetWriteDeadline(time.Time{})
	return nil
}

// maxMessage matches the websocket transport's read limit.
const maxMessage = 64 << 20

func (p *pipeTransport) recv() ([]byte, error) {
	var msg []byte
	for {
		chunk, err := p.r.ReadSlice(0)
		if len(msg)+len(chunk) > maxMessage {
			p.close()
			return nil, errors.New("browser sent a message over 64 MiB")
		}
		msg = append(msg, chunk...)
		switch {
		case err == bufio.ErrBufferFull:
			continue
		case err != nil:
			return nil, err
		}
		return msg[:len(msg)-1], nil
	}
}

func (p *pipeTransport) close() { _ = p.w.Close(); _ = p.rf.Close() }

// wsTransport talks to the browser's DevTools websocket (Windows, where Go
// cannot hand a child process the extra pipes).
type wsTransport struct{ conn *websocket.Conn }

func (w wsTransport) send(ctx context.Context, msg []byte) error {
	return w.conn.Write(ctx, websocket.MessageText, msg)
}

func (w wsTransport) recv() ([]byte, error) {
	_, data, err := w.conn.Read(context.Background())
	return data, err
}

func (w wsTransport) close() { _ = w.conn.Close(websocket.StatusNormalClosure, "") }

// cdp is a minimal Chrome DevTools Protocol client, using flattened sessions
// so one connection drives every tab.
type cdp struct {
	t       transport
	nextID  atomic.Int64
	mu      sync.Mutex
	pending map[int64]chan cdpMsg
	// onEvent is called from the read loop; it must not block or call c.call.
	onEvent func(method, sessionID string, params json.RawMessage)
	done    chan struct{}
	err     error
}

type cdpError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type cdpMsg struct {
	ID        int64           `json:"id,omitempty"`
	Method    string          `json:"method,omitempty"`
	Params    json.RawMessage `json:"params,omitempty"`
	SessionID string          `json:"sessionId,omitempty"`
	Result    json.RawMessage `json:"result,omitempty"`
	Error     *cdpError       `json:"error,omitempty"`
}

func dialCDP(ctx context.Context, wsURL string, onEvent func(string, string, json.RawMessage)) (*cdp, error) {
	conn, _, err := websocket.Dial(ctx, wsURL, nil)
	if err != nil {
		return nil, err
	}
	conn.SetReadLimit(maxMessage)
	return newCDP(wsTransport{conn}, onEvent), nil
}

func newCDP(t transport, onEvent func(string, string, json.RawMessage)) *cdp {
	c := &cdp{t: t, pending: map[int64]chan cdpMsg{}, onEvent: onEvent, done: make(chan struct{})}
	go c.readLoop()
	return c
}

func (c *cdp) readLoop() {
	defer close(c.done)
	for {
		data, err := c.t.recv()
		if err != nil {
			c.mu.Lock()
			c.err = err
			for id, ch := range c.pending {
				close(ch)
				delete(c.pending, id)
			}
			c.mu.Unlock()
			return
		}
		var msg cdpMsg
		if json.Unmarshal(data, &msg) != nil {
			continue
		}
		if msg.ID != 0 {
			c.mu.Lock()
			ch := c.pending[msg.ID]
			delete(c.pending, msg.ID)
			c.mu.Unlock()
			if ch != nil {
				ch <- msg
			}
			continue
		}
		if c.onEvent != nil && msg.Method != "" {
			c.onEvent(msg.Method, msg.SessionID, msg.Params)
		}
	}
}

// call sends a command and decodes its result into out (which may be nil).
func (c *cdp) call(ctx context.Context, sessionID, method string, params, out any) error {
	id := c.nextID.Add(1)
	raw, err := json.Marshal(params)
	if err != nil {
		return err
	}
	if params == nil {
		raw = []byte("{}")
	}
	ch := make(chan cdpMsg, 1)
	c.mu.Lock()
	if c.err != nil {
		c.mu.Unlock()
		return c.err
	}
	c.pending[id] = ch
	c.mu.Unlock()
	data, _ := json.Marshal(cdpMsg{ID: id, Method: method, Params: raw, SessionID: sessionID})
	if err := c.t.send(ctx, data); err != nil {
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
		return err
	}
	select {
	case msg, ok := <-ch:
		if !ok {
			return errors.New("browser connection closed")
		}
		if msg.Error != nil {
			return fmt.Errorf("%s: %s", method, msg.Error.Message)
		}
		if out != nil && len(msg.Result) > 0 {
			return json.Unmarshal(msg.Result, out)
		}
		return nil
	case <-ctx.Done():
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
		return ctx.Err()
	}
}

func (c *cdp) close() { c.t.close() }
