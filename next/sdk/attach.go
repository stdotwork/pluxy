package sdk

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"sync"

	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
)

var (
	configureLogMu sync.Mutex
	configureLog   io.Writer = os.Stderr
)

func (s *server) attach(conn net.Conn, call protocol.Call) {
	if s.ext.Configure == nil {
		_ = protocol.WriteFrame(conn, protocol.AttachFrame{Type: llm.EventError, Error: &llm.Error{
			Code: llm.CodeUnsupported, Message: "this extension takes no settings", Scope: llm.ScopeRequest}})
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s.mu.Lock()
	if s.done {
		s.mu.Unlock()
		return
	}
	s.conns[conn] = &callState{cancel: func() {
		cancel()
		conn.Close()
	}}
	s.mu.Unlock()
	q := &settingsQueue{wake: make(chan struct{}, 1)}
	done := make(chan struct{})
	go func() {
		defer close(done)
		s.configure(ctx, conn, call.Settings, q)
	}()
	frames := protocol.NewFrameReader(conn)
	for {
		var f protocol.AttachFrame
		if err := frames.Read(&f); err != nil {
			break
		}
		if f.Type == protocol.TypeConfigure {
			q.put(f.Settings)
		}
	}
	cancel()
	<-done
}

type settingsQueue struct {
	mu      sync.Mutex
	next    json.RawMessage
	pending bool
	wake    chan struct{}
}

func (q *settingsQueue) put(settings json.RawMessage) {
	q.mu.Lock()
	q.next, q.pending = settings, true
	q.mu.Unlock()
	select {
	case q.wake <- struct{}{}:
	default:
	}
}

func (q *settingsQueue) take() (json.RawMessage, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if !q.pending {
		return nil, false
	}
	settings := q.next
	q.next, q.pending = nil, false
	return settings, true
}

func (s *server) configure(ctx context.Context, conn net.Conn, first json.RawMessage, q *settingsQueue) {
	err := runConfigure(ctx, s.ext.Configure, first)
	switch {
	case ctx.Err() != nil:
		return
	case err != nil:
		_ = protocol.WriteFrame(conn, protocol.AttachFrame{Type: llm.EventError, Error: asError(ctx, err)})
		conn.Close()
		return
	}
	if protocol.WriteFrame(conn, protocol.AttachFrame{Type: protocol.TypeAttachReady}) != nil {
		conn.Close()
		return
	}
	for {
		select {
		case <-ctx.Done():
			return
		case <-q.wake:
		}
		for settings, ok := q.take(); ok; settings, ok = q.take() {
			err := runConfigure(ctx, s.ext.Configure, settings)
			switch {
			case ctx.Err() != nil:
				return
			case err != nil:
				logConfigure(err)
				conn.Close()
				return
			}
		}
	}
}

func logConfigure(err error) {
	configureLogMu.Lock()
	defer configureLogMu.Unlock()
	fmt.Fprintf(configureLog, "configure: %v; closing the settings connection\n", err)
}

func runConfigure(ctx context.Context, h func(context.Context, json.RawMessage) error, settings json.RawMessage) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = &llm.Error{Code: llm.CodeInternal, Message: fmt.Sprintf("the extension panicked: %v", r)}
		}
	}()
	if len(settings) == 0 {
		settings = json.RawMessage(`{}`)
	}
	return h(ctx, settings)
}
