// SPDX-License-Identifier: Apache-2.0

// Package cdp is a minimal Chrome DevTools Protocol client. It supports the
// pipe transport (--remote-debugging-pipe) and a WebSocket transport, request
// and response correlation, events, and flattened sessions.
package cdp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
)

// Transport carries whole CDP messages.
type Transport interface {
	// Send writes one JSON message. It must be safe for concurrent use.
	Send(msg []byte) error
	// Recv blocks until the next JSON message arrives.
	Recv() ([]byte, error)
	Close() error
}

// Error is a protocol-level error returned by Chrome.
type Error struct {
	Method  string
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    string `json:"data"`
}

func (e *Error) Error() string {
	s := fmt.Sprintf("cdp: %s: %s (%d)", e.Method, e.Message, e.Code)
	if e.Data != "" {
		s += ": " + e.Data
	}
	return s
}

// ErrClosed is returned by calls made after the connection has closed.
var ErrClosed = errors.New("cdp: connection closed")

// Handler receives events. It runs on the read loop and must not block.
type Handler func(method string, params json.RawMessage)

type message struct {
	ID        int64           `json:"id,omitempty"`
	SessionID string          `json:"sessionId,omitempty"`
	Method    string          `json:"method,omitempty"`
	Params    json.RawMessage `json:"params,omitempty"`
	Result    json.RawMessage `json:"result,omitempty"`
	Error     *Error          `json:"error,omitempty"`
}

type reply struct {
	result json.RawMessage
	err    error
}

// Conn is a CDP connection. It is safe for concurrent use.
type Conn struct {
	t      Transport
	nextID atomic.Int64

	mu       sync.Mutex
	pending  map[int64]chan reply
	handlers map[string]map[int64]Handler // sessionID -> handler id -> handler
	nextH    int64
	err      error

	done chan struct{}
}

// NewConn starts the read loop over t.
func NewConn(t Transport) *Conn {
	c := &Conn{
		t:        t,
		pending:  make(map[int64]chan reply),
		handlers: make(map[string]map[int64]Handler),
		done:     make(chan struct{}),
	}
	go c.readLoop()
	return c
}

// Done is closed when the connection ends.
func (c *Conn) Done() <-chan struct{} { return c.done }

// Err returns the error that ended the connection, if any.
func (c *Conn) Err() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.err
}

// Close closes the transport.
func (c *Conn) Close() error { return c.t.Close() }

func (c *Conn) readLoop() {
	var err error
	for {
		var raw []byte
		raw, err = c.t.Recv()
		if err != nil {
			break
		}
		var m message
		if json.Unmarshal(raw, &m) != nil {
			continue
		}
		if m.ID != 0 && m.Method == "" {
			c.mu.Lock()
			ch := c.pending[m.ID]
			delete(c.pending, m.ID)
			c.mu.Unlock()
			if ch != nil {
				if m.Error != nil {
					ch <- reply{err: m.Error}
				} else {
					ch <- reply{result: m.Result}
				}
			}
			continue
		}
		if m.Method != "" {
			c.mu.Lock()
			hs := make([]Handler, 0, len(c.handlers[m.SessionID]))
			for _, h := range c.handlers[m.SessionID] {
				hs = append(hs, h)
			}
			c.mu.Unlock()
			for _, h := range hs {
				h(m.Method, m.Params)
			}
		}
	}
	c.mu.Lock()
	c.err = err
	pending := c.pending
	c.pending = map[int64]chan reply{}
	c.mu.Unlock()
	for _, ch := range pending {
		ch <- reply{err: ErrClosed}
	}
	close(c.done)
}

// Call sends a command and waits for its response. sessionID is "" for
// browser-level commands. params and result may be nil.
func (c *Conn) Call(ctx context.Context, sessionID, method string, params, result any) error {
	id := c.nextID.Add(1)
	m := message{ID: id, SessionID: sessionID, Method: method}
	if params != nil {
		p, err := json.Marshal(params)
		if err != nil {
			return fmt.Errorf("cdp: %s: %w", method, err)
		}
		m.Params = p
	}
	raw, err := json.Marshal(m)
	if err != nil {
		return err
	}
	ch := make(chan reply, 1)
	c.mu.Lock()
	select {
	case <-c.done:
		c.mu.Unlock()
		return ErrClosed
	default:
	}
	c.pending[id] = ch
	c.mu.Unlock()

	if err := c.t.Send(raw); err != nil {
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
		return fmt.Errorf("cdp: %s: %w", method, err)
	}
	select {
	case r := <-ch:
		if r.err != nil {
			var pe *Error
			if errors.As(r.err, &pe) {
				pe.Method = method
			}
			return r.err
		}
		if result != nil && len(r.result) > 0 {
			if err := json.Unmarshal(r.result, result); err != nil {
				return fmt.Errorf("cdp: %s: decode result: %w", method, err)
			}
		}
		return nil
	case <-ctx.Done():
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
		return ctx.Err()
	}
}

// On registers h for every event of the given session ("" = browser level).
// The returned function removes the handler.
func (c *Conn) On(sessionID string, h Handler) (remove func()) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.nextH++
	id := c.nextH
	if c.handlers[sessionID] == nil {
		c.handlers[sessionID] = make(map[int64]Handler)
	}
	c.handlers[sessionID][id] = h
	return func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		delete(c.handlers[sessionID], id)
		if len(c.handlers[sessionID]) == 0 {
			delete(c.handlers, sessionID)
		}
	}
}
