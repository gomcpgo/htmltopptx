// SPDX-License-Identifier: Apache-2.0

package cdp

import (
	"bufio"
	"io"
	"sync"
)

// PipeTransport speaks the --remote-debugging-pipe framing: each message is
// one JSON object terminated by a NUL byte.
type PipeTransport struct {
	w  io.WriteCloser
	r  io.ReadCloser
	br *bufio.Reader
	mu sync.Mutex
}

// NewPipeTransport wraps the parent ends of Chrome's fd 3 (w) and fd 4 (r).
func NewPipeTransport(w io.WriteCloser, r io.ReadCloser) *PipeTransport {
	return &PipeTransport{w: w, r: r, br: bufio.NewReaderSize(r, 1<<16)}
}

func (p *PipeTransport) Send(msg []byte) error {
	buf := make([]byte, len(msg)+1)
	copy(buf, msg)
	p.mu.Lock()
	defer p.mu.Unlock()
	_, err := p.w.Write(buf)
	return err
}

func (p *PipeTransport) Recv() ([]byte, error) {
	b, err := p.br.ReadBytes(0)
	if err != nil {
		return nil, err
	}
	return b[:len(b)-1], nil
}

func (p *PipeTransport) Close() error {
	err := p.w.Close()
	if e := p.r.Close(); err == nil {
		err = e
	}
	return err
}
