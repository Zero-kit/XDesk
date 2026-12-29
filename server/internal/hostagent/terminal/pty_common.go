// Package terminal manages independent shells sharing one control transport.
// The caller handles authentication, authorization and message delivery.
package terminal

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"log"
	"runtime"
	"strconv"
	"strings"
	"sync"

	"xdesk/server/internal/messages"
)

type Manager struct {
	rootCtx context.Context
	service bool
	send    func([]byte)
	audit   func(string)
	ptyMu   sync.Mutex
	ptys    map[string]*ptySession
}

func New(ctx context.Context, service bool, send func([]byte), audit func(string)) *Manager {
	return &Manager{rootCtx: ctx, service: service, send: send, audit: audit}
}

// A terminal window multiplexes independent shells over one peer. Bound the
// number of child processes and their per-PTY input queues, including opens.
const maxPeerPTYs = 16

type ptyHandle interface {
	io.ReadWriteCloser
	Resize(cols, rows int) error
	Wait() int
	Shell() string
}

type ptySession struct {
	id         string
	handle     ptyHandle
	once       sync.Once
	done       chan struct{}
	input      chan []byte
	closeError string
}

func (p *ptySession) closed() bool {
	select {
	case <-p.done:
		return true
	default:
		return false
	}
}

func (p *ptySession) close() {
	p.closeWithError("")
}

func (p *ptySession) closeWithError(code string) {
	p.once.Do(func() {
		p.closeError = code
		close(p.done)
		if p.handle != nil {
			go p.handle.Close()
		}
	})
}

func (ps *Manager) CloseAll() {
	ps.ptyMu.Lock()
	items := make([]*ptySession, 0, len(ps.ptys))
	for _, s := range ps.ptys {
		items = append(items, s)
	}
	ps.ptys = nil
	ps.ptyMu.Unlock()
	for _, s := range items {
		s.close()
	}
}

func (ps *Manager) Open(id string, cols, rows int) {
	id = strings.TrimSpace(id)
	if id == "" {
		id = "default"
	}
	if cols <= 0 {
		cols = 80
	}
	if rows <= 0 {
		rows = 24
	}
	cols = min(500, max(20, cols))
	rows = min(200, max(5, rows))

	ps.ptyMu.Lock()
	if ps.rootCtx.Err() != nil || ps.ptys[id] != nil {
		ps.ptyMu.Unlock()
		return
	}
	if len(ps.ptys) >= maxPeerPTYs {
		ps.ptyMu.Unlock()
		raw, _ := messages.Marshal(map[string]any{
			"type": "pty.exit", "id": id, "code": -1,
			"error": "pty_limit", "error_args": []string{strconv.Itoa(maxPeerPTYs)},
		})
		ps.send(raw)
		return
	}
	if ps.ptys == nil {
		ps.ptys = make(map[string]*ptySession)
	}
	pending := &ptySession{id: id, done: make(chan struct{})}
	ps.ptys[id] = pending
	ps.ptyMu.Unlock()
	// A slow shell launch must not block input or hangup for existing tabs.
	go ps.startPTY(pending, cols, rows, startLocalPTY)
}

func (ps *Manager) startPTY(pending *ptySession, cols, rows int, start func(int, int, bool) (ptyHandle, error)) {
	id := pending.id
	defer func() {
		ps.ptyMu.Lock()
		if ps.ptys[id] == pending {
			delete(ps.ptys, id)
		}
		ps.ptyMu.Unlock()
	}()
	select {
	case <-ps.rootCtx.Done():
		return
	case <-pending.done:
		return
	default:
	}
	h, err := start(cols, rows, ps.service)
	ps.ptyMu.Lock()
	if ps.ptys[id] != pending || ps.rootCtx.Err() != nil || pending.closed() {
		ps.ptyMu.Unlock()
		if err == nil {
			_ = h.Close()
			h.Wait()
		}
		return
	}
	if err != nil {
		delete(ps.ptys, id)
		ps.ptyMu.Unlock()
		ps.audit("terminal.failed")
		log.Printf("[pty] open id=%s failed: %v", id, err)
		raw, _ := messages.Marshal(map[string]any{
			"type":  "pty.exit",
			"id":    id,
			"code":  -1,
			"error": err.Error(),
		})
		ps.send(raw)
		return
	}

	sess := &ptySession{id: id, handle: h, done: make(chan struct{}), input: make(chan []byte, 32)}
	ps.ptys[id] = sess
	ps.ptyMu.Unlock()
	// Keep the WS reader available for hangup even if the child stops reading.
	go func() {
		for {
			select {
			case <-sess.done:
				return
			case <-ps.rootCtx.Done():
				return
			case data := <-sess.input:
				select {
				case <-sess.done:
					return
				default:
				}
				n, err := h.Write(data)
				if err != nil || n != len(data) {
					sess.close()
					return
				}
			}
		}
	}()

	ps.audit("terminal.open")
	log.Printf("[pty] opened id=%s shell=%s size=%dx%d", id, h.Shell(), cols, rows)
	opened, _ := json.Marshal(map[string]any{
		"type":  "pty.opened",
		"id":    id,
		"shell": h.Shell(),
		"os":    runtime.GOOS,
	})
	ps.send(opened)

	go func() {
		defer func() {
			sess.close()
			ps.ptyMu.Lock()
			if ps.ptys[id] == sess {
				delete(ps.ptys, id)
			}
			ps.ptyMu.Unlock()
		}()
		buf := make([]byte, 8192)
		for {
			n, rerr := h.Read(buf)
			if n > 0 && ps.rootCtx.Err() == nil {
				out, _ := json.Marshal(map[string]any{
					"type": "pty.output",
					"id":   id,
					"data": base64.StdEncoding.EncodeToString(buf[:n]),
				})
				ps.send(out)
			}
			if rerr != nil {
				break
			}
		}
		code := h.Wait()
		sess.close()
		ps.audit("terminal.close")
		ps.ptyMu.Lock()
		current := ps.ptys[id] == sess
		if current {
			delete(ps.ptys, id)
		}
		ps.ptyMu.Unlock()
		if current && ps.rootCtx.Err() == nil {
			exit := map[string]any{
				"type": "pty.exit",
				"id":   id,
				"code": code,
			}
			if sess.closeError != "" {
				exit["error"] = sess.closeError
			}
			exitMsg, _ := messages.Marshal(exit)
			ps.send(exitMsg)
		}
		log.Printf("[pty] closed id=%s code=%d", id, code)
	}()
}

func (ps *Manager) Input(id, b64Data string) {
	if b64Data == "" {
		return
	}
	id = strings.TrimSpace(id)
	if id == "" {
		id = "default"
	}
	ps.ptyMu.Lock()
	sess := ps.ptys[id]
	ps.ptyMu.Unlock()
	if sess == nil || sess.handle == nil {
		return
	}
	data, err := base64.StdEncoding.DecodeString(b64Data)
	if err != nil || len(data) == 0 {
		return
	}
	select {
	case <-sess.done:
		return
	case <-ps.rootCtx.Done():
		return
	default:
	}
	select {
	case sess.input <- data:
	case <-sess.done:
	case <-ps.rootCtx.Done():
	default:
		// Never skip input and continue with a partial command.
		sess.closeWithError("pty_input_overflow")
	}
}

func (ps *Manager) Resize(id string, cols, rows int) {
	if cols <= 0 || rows <= 0 {
		return
	}
	id = strings.TrimSpace(id)
	if id == "" {
		id = "default"
	}
	ps.ptyMu.Lock()
	sess := ps.ptys[id]
	ps.ptyMu.Unlock()
	if sess == nil || sess.handle == nil {
		return
	}
	_ = sess.handle.Resize(min(500, max(20, cols)), min(200, max(5, rows)))
}

func (ps *Manager) Close(id string) {
	id = strings.TrimSpace(id)
	if id == "" {
		id = "default"
	}
	ps.ptyMu.Lock()
	sess := ps.ptys[id]
	if sess != nil {
		if sess.handle == nil {
			// Keep a cancelled launch counted until the OS returns and the
			// child is reaped. Close cannot block while no handle exists.
			sess.close()
			ps.ptyMu.Unlock()
			return
		}
		delete(ps.ptys, id)
	}
	ps.ptyMu.Unlock()
	if sess != nil {
		sess.close()
	}
}
