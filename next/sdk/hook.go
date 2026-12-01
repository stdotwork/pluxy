package sdk

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"sync"
	"time"

	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
)

// HookCall is one call to a hook (protocol minor version 41), as core sends it.
type HookCall struct {
	ID string
	// Hook is the hook's id in the manifest; it is the key of Extension.Hooks that got the call.
	Hook  string
	Phase string
	Mode  string
	// Request is what core knows of the client's request.
	Request protocol.HookRequest
	// Account is the account an attempt hook runs for; nil for request and reply hooks.
	Account *protocol.HookAccount
	// Fields holds the parts of the parsed request the hook declares in its manifest, by field
	// name, each as the internal model's JSON.
	Fields map[string]json.RawMessage
	// Events are a reply's events, in order, for a reply hook; the last call of a reply ends with
	// its terminal event.
	Events []llm.Event
	// BudgetMS is how long core waits for the result, from when it sent the call. ctx ends then.
	BudgetMS int64
	// Body is the client's request body, in Request.Format, for a request transform hook; nil for
	// every other hook. The handler owns it.
	Body []byte
}

// HookResult answers a HookCall. Build it with Continue, Replace, Refuse and SetHeaders.
type HookResult struct {
	// Action is protocol.HookContinue, protocol.HookReplace or protocol.HookRefuse.
	Action string
	// Status, Code and Message are a refusal's: Status is 400 to 599 and Message is shown to the
	// client.
	Status  int
	Code    string
	Message string
	// Headers are an attempt transform hook's upstream headers for this attempt, where an empty
	// value removes the header.
	Headers map[string]string
	// Body is a request transform hook's new request body, with Action replace.
	Body []byte
}

// Continue lets the request on unchanged. Every observe hook answers it, and so does any other
// hook with nothing to say.
func Continue() *HookResult { return &HookResult{Action: protocol.HookContinue} }

// Replace is a request transform hook's answer: body, which must not be empty, becomes the
// client's request body.
func Replace(body []byte) *HookResult {
	return &HookResult{Action: protocol.HookReplace, Body: body}
}

// Refuse is a gate's answer: the request goes no further, and the client gets status (400 to 599)
// with message, and code as the provider code when it is not empty. An attempt gate's refusal
// skips the account instead.
func Refuse(status int, code, message string) *HookResult {
	return &HookResult{Action: protocol.HookRefuse, Status: status, Code: code, Message: message}
}

// SetHeaders is an attempt transform hook's answer: it continues, and core sets headers on this
// attempt's upstream request. A header with an empty value is removed.
func SetHeaders(headers map[string]string) *HookResult {
	return &HookResult{Action: protocol.HookContinue, Headers: headers}
}

// HookHandler runs one hook. ctx ends when the call's budget (call.BudgetMS) has passed since core
// sent it, when core closes the connection, or when the SDK shuts down. Return a result built with
// Continue, Replace, Refuse or SetHeaders. An error, a panic or a nil result is logged to stderr
// and closes the connection, which core counts as the hook failing: use it for a hook that could
// not run, never to refuse a request.
//
// Each connection runs its calls one at a time, in order; connections run concurrently, so a
// handler may run for many calls at once.
type HookHandler func(ctx context.Context, call *HookCall) (*HookResult, error)

var (
	hookLogMu sync.Mutex
	hookLog   io.Writer = os.Stderr
)

type hookWork struct {
	call  protocol.HookCall
	route *protocol.RouteCall
	body  []byte
	at    time.Time
}

func (w hookWork) name() string {
	if w.route != nil {
		return w.route.Router
	}
	return w.call.Hook
}

func (s *server) hook(conn net.Conn) {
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
	work := make(chan hookWork, 1)
	go readHookCalls(ctx, bufio.NewReader(conn), work, cancel)
	w := bufio.NewWriter(conn)
	for {
		var next hookWork
		select {
		case <-ctx.Done():
			return
		case next = <-work:
		}
		if err := s.runHook(ctx, w, next); err != nil {
			if ctx.Err() == nil {
				logHook(next.name(), err)
			}
			return
		}
	}
}

func readHookCalls(ctx context.Context, r *bufio.Reader, work chan<- hookWork, end context.CancelFunc) {
	defer end()
	for {
		var raw json.RawMessage
		if err := protocol.ReadFrame(r, &raw); err != nil {
			if !errors.Is(err, io.EOF) && ctx.Err() == nil {
				logHook("", err)
			}
			return
		}
		var head struct {
			Type string `json:"type"`
		}
		if err := json.Unmarshal(raw, &head); err != nil {
			logHook("", err)
			return
		}
		if head.Type == protocol.TypeRouteCall {
			var rc protocol.RouteCall
			if err := json.Unmarshal(raw, &rc); err != nil {
				logHook("", err)
				return
			}
			select {
			case work <- hookWork{route: &rc, at: time.Now()}:
				continue
			case <-ctx.Done():
				return
			}
		}
		var c protocol.HookCall
		if err := json.Unmarshal(raw, &c); err != nil {
			logHook("", err)
			return
		}
		w := hookWork{call: c, at: time.Now()}
		switch {
		case c.Type != protocol.TypeHookCall:
			logHook(c.Hook, fmt.Errorf("a %q frame where a %q or %q call was expected", c.Type, protocol.TypeHookCall, protocol.TypeRouteCall))
			return
		case c.BodyBytes < 0:
			logHook(c.Hook, errors.New("a call with a negative body_bytes"))
			return
		case c.BodyBytes > 0:
			body, err := protocol.ReadRaw(r, c.BodyBytes)
			if err != nil {
				logHook(c.Hook, err)
				return
			}
			w.body = body
		}
		select {
		case work <- w:
		case <-ctx.Done():
			return
		}
	}
}

func (s *server) runHook(ctx context.Context, w *bufio.Writer, work hookWork) error {
	if work.route != nil {
		return s.runRoute(ctx, w, work)
	}
	h := s.ext.Hooks[work.call.Hook]
	if h == nil {
		return fmt.Errorf("no handler for hook %q", work.call.Hook)
	}
	hctx, stop := ctx, context.CancelFunc(func() {})
	if work.call.BudgetMS > 0 {
		hctx, stop = context.WithDeadline(ctx, work.at.Add(time.Duration(work.call.BudgetMS)*time.Millisecond))
	}
	defer stop()
	c := work.call
	res, err := runHookHandler(hctx, h, &HookCall{ID: c.ID, Hook: c.Hook, Phase: c.Phase, Mode: c.Mode, Request: c.Request,
		Account: c.Account, Fields: c.Fields, Events: c.Events, BudgetMS: c.BudgetMS, Body: work.body})
	if err != nil {
		return err
	}
	if res == nil {
		return errors.New("the handler returned no result")
	}
	if len(res.Body) > protocol.MaxFrame {
		return fmt.Errorf("the handler's body is %d bytes, over the frame limit", len(res.Body))
	}
	out := protocol.HookResult{Type: protocol.TypeHookResult, ID: c.ID, Action: res.Action, Status: res.Status, Code: res.Code,
		Message: res.Message, Headers: res.Headers, BodyBytes: len(res.Body)}
	if err := protocol.WriteFrame(w, out); err != nil {
		return err
	}
	if len(res.Body) > 0 {
		if err := protocol.WriteRaw(w, res.Body); err != nil {
			return err
		}
	}
	return w.Flush()
}

func runHookHandler(ctx context.Context, h HookHandler, call *HookCall) (res *HookResult, err error) {
	defer func() {
		if r := recover(); r != nil {
			res, err = nil, fmt.Errorf("the handler panicked: %v", r)
		}
	}()
	return h(ctx, call)
}

func logHook(hook string, err error) {
	hookLogMu.Lock()
	defer hookLogMu.Unlock()
	if hook == "" {
		fmt.Fprintf(hookLog, "hook: %v; closing the connection\n", err)
		return
	}
	fmt.Fprintf(hookLog, "hook %s: %v; closing the connection\n", hook, err)
}
