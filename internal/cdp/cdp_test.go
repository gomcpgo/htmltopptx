// SPDX-License-Identifier: Apache-2.0

package cdp

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"testing"
	"time"
)

// fakePeer is an in-memory Transport that plays Chrome's side from a script.
type fakePeer struct {
	in     chan []byte // messages the client receives
	closed chan struct{}
	handle func(req map[string]any) [][]byte
}

func newFakePeer(handle func(req map[string]any) [][]byte) *fakePeer {
	return &fakePeer{in: make(chan []byte, 16), closed: make(chan struct{}), handle: handle}
}

func (f *fakePeer) Send(msg []byte) error {
	var req map[string]any
	if err := json.Unmarshal(msg, &req); err != nil {
		return err
	}
	for _, out := range f.handle(req) {
		f.in <- out
	}
	return nil
}

func (f *fakePeer) Recv() ([]byte, error) {
	select {
	case m := <-f.in:
		return m, nil
	case <-f.closed:
		return nil, io.EOF
	}
}

func (f *fakePeer) Close() error {
	select {
	case <-f.closed:
	default:
		close(f.closed)
	}
	return nil
}

func answer(req map[string]any, result string) []byte {
	b, _ := json.Marshal(map[string]any{"id": req["id"], "sessionId": req["sessionId"], "result": json.RawMessage(result)})
	return b
}

func TestCallAndEvents(t *testing.T) {
	peer := newFakePeer(func(req map[string]any) [][]byte {
		switch req["method"] {
		case "Browser.getVersion":
			return [][]byte{answer(req, `{"product":"Chrome/131.0.0.0"}`)}
		case "Page.navigate":
			return [][]byte{
				[]byte(`{"method":"Page.loadEventFired","sessionId":"S1","params":{"timestamp":1}}`),
				[]byte(`{"method":"Page.loadEventFired","sessionId":"OTHER","params":{"timestamp":2}}`),
				answer(req, `{"frameId":"F"}`),
			}
		case "Bad.method":
			b, _ := json.Marshal(map[string]any{"id": req["id"], "error": map[string]any{"code": -32601, "message": "'Bad.method' wasn't found"}})
			return [][]byte{b}
		}
		return nil // never answered
	})
	c := NewConn(peer)
	ctx := context.Background()

	var v struct{ Product string }
	if err := c.Call(ctx, "", "Browser.getVersion", nil, &v); err != nil || v.Product != "Chrome/131.0.0.0" {
		t.Fatalf("getVersion: %v %+v", err, v)
	}

	events := make(chan string, 4)
	remove := c.On("S1", func(method string, params json.RawMessage) { events <- method + string(params) })
	var nav struct{ FrameID string }
	if err := c.Call(ctx, "S1", "Page.navigate", map[string]any{"url": "about:blank"}, &nav); err != nil || nav.FrameID != "F" {
		t.Fatalf("navigate: %v %+v", err, nav)
	}
	select {
	case e := <-events:
		if e != `Page.loadEventFired{"timestamp":1}` {
			t.Fatalf("event = %s", e)
		}
	case <-time.After(time.Second):
		t.Fatal("no event")
	}
	if len(events) != 0 {
		t.Fatal("received an event for another session")
	}
	remove()

	var pe *Error
	if err := c.Call(ctx, "", "Bad.method", nil, nil); !errors.As(err, &pe) || pe.Code != -32601 || pe.Method != "Bad.method" {
		t.Fatalf("want protocol error, got %v", err)
	}

	cctx, cancel := context.WithTimeout(ctx, 30*time.Millisecond)
	defer cancel()
	if err := c.Call(cctx, "", "Never.answered", nil, nil); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("want deadline exceeded, got %v", err)
	}

	// Closing the transport fails pending and future calls.
	done := make(chan error, 1)
	go func() { done <- c.Call(ctx, "", "Never.answered", nil, nil) }()
	time.Sleep(20 * time.Millisecond)
	c.Close()
	if err := <-done; !errors.Is(err, ErrClosed) {
		t.Fatalf("pending call: want ErrClosed, got %v", err)
	}
	<-c.Done()
	if err := c.Call(ctx, "", "Browser.getVersion", nil, nil); !errors.Is(err, ErrClosed) {
		t.Fatalf("call after close: want ErrClosed, got %v", err)
	}
}

func TestPipeFraming(t *testing.T) {
	cr, cw := io.Pipe() // client -> chrome
	sr, sw := io.Pipe() // chrome -> client
	p := NewPipeTransport(cw, sr)
	go func() {
		buf := make([]byte, 64)
		n, _ := cr.Read(buf)
		// echo the frame back followed by a second message in the same write
		sw.Write(append(append([]byte{}, buf[:n]...), []byte("{\"b\":2}\x00")...))
	}()
	if err := p.Send([]byte(`{"a":1}`)); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`{"a":1}`, `{"b":2}`} {
		got, err := p.Recv()
		if err != nil || string(got) != want {
			t.Fatalf("Recv = %q, %v; want %q", got, err, want)
		}
	}
}
