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
	if !s.ext.attaches() {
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
	h := newHost(conn)
	defer h.close()
	ctx = withHost(ctx, h)
	q := &settingsQueue{wake: make(chan struct{}, 1)}
	events := &eventQueue{wake: make(chan struct{}, 1)}
	var running sync.WaitGroup
	running.Add(1)
	go func() {
		defer running.Done()
		s.configure(ctx, h, call.Settings, q, func() {
			if s.ext.Attached == nil {
				return
			}
			running.Add(1)
			go func() {
				defer running.Done()
				runListener("attached", func() { s.ext.Attached(ctx, h) })
			}()
		})
	}()
	if s.ext.Events != nil {
		running.Add(1)
		go func() {
			defer running.Done()
			s.deliverEvents(ctx, events)
		}()
	}
	frames := protocol.NewFrameReader(conn)
	for {
		var f protocol.AttachFrame
		if err := frames.Read(&f); err != nil {
			break
		}
		switch f.Type {
		case protocol.TypeConfigure:
			if s.ext.Configure != nil {
				q.put(f.Settings)
			}
		case protocol.TypeEvent:
			if s.ext.Events != nil && f.Event != nil {
				events.put(*f.Event)
			}
		case protocol.TypeHostResult:
			h.deliver(f)
		case protocol.TypeUIData:
			running.Add(1)
			go func() {
				defer running.Done()
				s.answerPiece(ctx, h, f)
			}()
		}
	}
	cancel()
	h.close()
	running.Wait()
}

const maxQueuedEvents = 1024

type eventQueue struct {
	mu    sync.Mutex
	items []protocol.Event
	lost  uint64
	wake  chan struct{}
}

func (q *eventQueue) put(ev protocol.Event) {
	q.mu.Lock()
	if len(q.items) >= maxQueuedEvents {
		q.lost += 1 + ev.Lost
		q.mu.Unlock()
		return
	}
	ev.Lost += q.lost
	q.lost = 0
	q.items = append(q.items, ev)
	q.mu.Unlock()
	select {
	case q.wake <- struct{}{}:
	default:
	}
}

func (q *eventQueue) take() (protocol.Event, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if len(q.items) == 0 {
		return protocol.Event{}, false
	}
	ev := q.items[0]
	q.items[0] = protocol.Event{}
	q.items = q.items[1:]
	return ev, true
}

func (s *server) deliverEvents(ctx context.Context, q *eventQueue) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-q.wake:
		}
		for ev, ok := q.take(); ok; ev, ok = q.take() {
			if ctx.Err() != nil {
				return
			}
			runListener("events", func() { s.ext.Events(ctx, ev) })
		}
	}
}

func runListener(name string, h func()) {
	defer func() {
		if r := recover(); r != nil {
			logHandler(name, fmt.Sprintf("the extension panicked: %v", r))
		}
	}()
	h()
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

func (s *server) configure(ctx context.Context, h *Host, first json.RawMessage, q *settingsQueue, ready func()) {
	if s.ext.Configure != nil {
		err := runConfigure(ctx, s.ext.Configure, first)
		switch {
		case ctx.Err() != nil:
			return
		case err != nil:
			_ = h.write(protocol.AttachFrame{Type: llm.EventError, Error: asError(ctx, err)})
			h.conn.Close()
			return
		}
	}
	if h.markReady() != nil {
		h.conn.Close()
		return
	}
	ready()
	if s.ext.Configure == nil {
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
				h.conn.Close()
				return
			}
		}
	}
}

func logConfigure(err error) {
	logHandler("configure", err.Error()+"; closing the settings connection")
}

func logHandler(name, message string) {
	configureLogMu.Lock()
	defer configureLogMu.Unlock()
	fmt.Fprintf(configureLog, "%s: %s\n", name, message)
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
