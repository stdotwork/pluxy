package host

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"slices"
	"sync"
	"time"

	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
)

const AttachMinor = 39

func Attaches(info protocol.Info) bool {
	return info.ProtocolMinor >= AttachMinor && slices.Contains(info.Operations, protocol.OpAttach)
}

type Settings struct {
	Values  json.RawMessage
	Secrets []string
	Rev     uint64
}

var noSettings = json.RawMessage(`{}`)

const packageSettings = "\x00package"

func (e *Extension) settings() (Settings, error) {
	if e.opts.Settings == nil {
		return Settings{Values: noSettings}, nil
	}
	s, err := e.opts.Settings(e.manifest)
	if err != nil {
		return Settings{}, err
	}
	if len(s.Values) == 0 {
		s.Values = noSettings
	}
	return s, nil
}

func (e *Extension) holdPackageSettings(s Settings) {
	if e.held.addSettings(packageSettings, secretsCredential(s.Secrets)) {
		e.held.pkgRev.Add(1)
	}
}

func (h *held) packageSecrets() []*protocol.Credential {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.packageCredentials()
}

func (h *held) packageCredentials() []*protocol.Credential {
	list := h.settings[packageSettings]
	out := make([]*protocol.Credential, len(list))
	for i, hc := range list {
		out[i] = hc.c
	}
	return out
}

func (h *held) packageRedactor() *lateRedactor {
	h.mu.Lock()
	defer h.mu.Unlock()
	rev := h.pkgRev.Load()
	if h.pkgLate == nil || h.pkgLate.rev != rev {
		h.pkgLate = &lateRedactor{rev: rev, r: protocol.NewRedactor(h.packageCredentials()...)}
	}
	return h.pkgLate
}

func (e *Extension) attachTo(deadline time.Time) error {
	err := e.attachCall(deadline)
	var ne net.Error
	if errors.As(err, &ne) && ne.Timeout() {
		return e.startLimitError("did not answer attach", "read in time")
	}
	return err
}

func (e *Extension) attachCall(deadline time.Time) error {
	s, err := e.settings()
	if err != nil {
		return fmt.Errorf("extension %s: reading its settings: %w", e.manifest.ID, err)
	}
	e.holdPackageSettings(s)
	d := net.Dialer{Deadline: deadline}
	conn, err := d.Dial("unix", e.socket)
	if err != nil {
		return fmt.Errorf("extension %s: attach: %w", e.manifest.ID, err)
	}
	_ = conn.SetDeadline(deadline)
	call := protocol.Call{Type: protocol.TypeCall, ID: e.nextID(), Op: protocol.OpAttach, Settings: s.Values, Generation: e.opts.generation}
	var reply protocol.AttachFrame
	if err = protocol.WriteFrame(conn, call); err == nil {
		err = protocol.ReadFrame(conn, &reply)
	}
	switch {
	case err != nil:
		err = fmt.Errorf("extension %s: attach: %w", e.manifest.ID, err)
	case reply.Type == llm.EventError && reply.Error != nil:
		err = fmt.Errorf("extension %s refused attach: %s", e.manifest.ID, e.held.String(reply.Error.Message))
	case reply.Type != protocol.TypeAttachReady:
		err = fmt.Errorf("extension %s: attach returned %q", e.manifest.ID, e.held.String(reply.Type))
	}
	if err != nil {
		conn.Close()
		return err
	}
	_ = conn.SetDeadline(time.Time{})
	e.attach = newAttachment(e, conn)
	e.listen()
	return nil
}

func (e *Extension) configure(s Settings) {
	e.holdPackageSettings(s)
	if e.attach != nil {
		e.attach.send(protocol.AttachFrame{Type: protocol.TypeConfigure, ID: e.nextID(), Settings: s.Values})
	}
}

func (e *Extension) detach() {
	if e.attach != nil {
		e.attach.close()
	}
}

func (e *Extension) fail(reason string) {
	e.failOnce.Do(func() {
		e.failure.Store(&reason)
		e.Kill()
	})
}

func (e *Extension) Failure() string {
	if r := e.failure.Load(); r != nil {
		return *r
	}
	return ""
}

type attachment struct {
	ext    *Extension
	conn   net.Conn
	wake   chan struct{}
	done   chan struct{}
	ctx    context.Context
	cancel context.CancelFunc
	mu     sync.Mutex
	room   *sync.Cond
	queue  []protocol.AttachFrame
	queued int
	closed bool
	skips  int
	calls  int
	pieces map[string]chan pieceAnswer
	strays int
}

func newAttachment(e *Extension, conn net.Conn) *attachment {
	a := &attachment{ext: e, conn: conn, wake: make(chan struct{}, 1), done: make(chan struct{})}
	a.room = sync.NewCond(&a.mu)
	a.ctx, a.cancel = context.WithCancel(context.Background())
	go a.write()
	go a.read()
	return a
}

func (a *attachment) send(f protocol.AttachFrame) {
	a.mu.Lock()
	if a.closed {
		a.mu.Unlock()
		return
	}
	if f.Type == protocol.TypeConfigure {
		a.queue = slices.DeleteFunc(a.queue, func(q protocol.AttachFrame) bool {
			if q.Type != protocol.TypeConfigure {
				return false
			}
			a.queued -= frameWeight(q)
			return true
		})
	}
	a.enqueue(f)
	a.mu.Unlock()
	a.poke()
}

func (a *attachment) enqueue(f protocol.AttachFrame) {
	a.queue = append(a.queue, f)
	a.queued += frameWeight(f)
}

func (a *attachment) poke() {
	select {
	case a.wake <- struct{}{}:
	default:
	}
}

func (a *attachment) next() (protocol.AttachFrame, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.closed || len(a.queue) == 0 {
		return protocol.AttachFrame{}, false
	}
	f := a.queue[0]
	a.queue = a.queue[1:]
	a.queued -= frameWeight(f)
	a.room.Broadcast()
	return f, true
}

func (a *attachment) write() {
	for {
		select {
		case <-a.wake:
		case <-a.done:
			return
		}
		for f, ok := a.next(); ok; f, ok = a.next() {
			limit := cmp.Or(a.ext.opts.controlLimit, defaultControlLimit)
			_ = a.conn.SetWriteDeadline(time.Now().Add(limit))
			if err := protocol.WriteFrame(piecewise{a.conn}, f); err != nil {
				var ne net.Error
				if errors.As(err, &ne) && ne.Timeout() {
					a.broken(fmt.Sprintf("did not take a %s frame on its attach connection within %s", f.Type, limit))
				} else {
					a.broken(fmt.Sprintf("could not be sent a %s frame on its attach connection: %v", f.Type, err))
				}
				return
			}
		}
	}
}

// Winsock completes a send of any size while the socket is within its SO_SNDBUF quota, so a
// program that stops reading holds up only a later write:
// https://learn.microsoft.com/en-us/previous-versions/troubleshoot/windows/win32/data-segment-tcp-winsock
const writePiece = 64 << 10

type piecewise struct{ w io.Writer }

func (p piecewise) Write(b []byte) (int, error) {
	n := 0
	for len(b) > 0 {
		k, err := p.w.Write(b[:min(len(b), writePiece)])
		n, b = n+k, b[k:]
		if err != nil {
			return n, err
		}
	}
	return n, nil
}

func (a *attachment) read() {
	frames := protocol.NewFrameReader(a.conn)
	for {
		var f protocol.AttachFrame
		if err := frames.Read(&f); err != nil {
			a.broken(readFailure(err))
			return
		}
		a.dispatch(f)
	}
}

func readFailure(err error) string {
	var se *json.SyntaxError
	var te *json.UnmarshalTypeError
	switch {
	case errors.Is(err, io.EOF):
		return "closed its attach connection"
	case errors.Is(err, protocol.ErrFrameTooLarge) || errors.As(err, &se) || errors.As(err, &te):
		return fmt.Sprintf("sent a bad frame on its attach connection: %v", err)
	}
	return fmt.Sprintf("broke its attach connection: %v", err)
}

func (a *attachment) dispatch(f protocol.AttachFrame) {
	switch {
	case f.Type == protocol.TypeHost && ServesHostCalls(a.ext.info):
		a.hostCall(f)
		return
	case f.Type == protocol.TypeUIDataResult && ServesPieces(a.ext.info):
		a.pieceResult(f)
		return
	}
	a.mu.Lock()
	a.skips++
	first := a.skips == 1
	a.mu.Unlock()
	if first {
		a.ext.out.core(fmt.Sprintf("sent a %q frame on its attach connection, which this core does not take; skipping such frames", a.ext.held.String(f.Type)))
	}
}

func (a *attachment) broken(reason string) {
	if a.close() {
		a.ext.fail(reason)
	}
}

func (a *attachment) close() bool {
	a.mu.Lock()
	if a.closed {
		a.mu.Unlock()
		return false
	}
	a.closed, a.queue, a.queued = true, nil, 0
	waiting := a.pieces
	a.pieces = nil
	close(a.done)
	a.room.Broadcast()
	a.mu.Unlock()
	a.cancel()
	a.conn.Close()
	for _, answer := range waiting {
		answer <- pieceAnswer{err: pieceConnectionClosed()}
	}
	return true
}
