package host

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"
	"unicode/utf8"

	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
)

type Feed interface {
	Events() <-chan protocol.Event
	Close()
}

type HostCalls interface {
	Listen(pkg string, types []string) Feed
	Call(ctx context.Context, pkg string, method string, params json.RawMessage) (json.RawMessage, *llm.Error)
}

const (
	maxQueuedEvents    = 64
	hostCallLimit      = time.Minute
	hostGenerateLimit  = 5 * time.Minute
	unansweredCallNote = "a host call passed its time limit of %s"
)

func ServesHostCalls(info protocol.Info) bool {
	return Attaches(info) && info.ProtocolMinor >= protocol.HostMinor
}

func (e *Extension) listen() {
	types := e.manifest.Listens()
	if len(types) == 0 || e.opts.Host == nil || e.attach == nil {
		return
	}
	feed := e.opts.Host.Listen(e.manifest.ID, types)
	a := e.attach
	go func() {
		defer feed.Close()
		for {
			select {
			case <-a.done:
				return
			case ev, open := <-feed.Events():
				if !open {
					return
				}
				if !a.sendWait(protocol.AttachFrame{Type: protocol.TypeEvent, ID: e.nextID(), Event: &ev}) {
					return
				}
			}
		}
	}()
}

func (a *attachment) sendWait(f protocol.AttachFrame) bool {
	a.mu.Lock()
	for !a.closed && len(a.queue) >= maxQueuedEvents {
		a.room.Wait()
	}
	closed := a.closed
	a.mu.Unlock()
	if closed {
		return false
	}
	a.send(f)
	return true
}

func (a *attachment) hostCall(f protocol.AttachFrame) {
	e := a.ext
	reply := func(result json.RawMessage, err *llm.Error) {
		a.send(protocol.AttachFrame{Type: protocol.TypeHostResult, ID: f.ID, Result: result, Error: err})
	}
	if f.ID == "" || len(f.ID) > protocol.MaxHostCallID || !utf8.ValidString(f.ID) {
		e.out.core(fmt.Sprintf("sent a host call whose id is empty or longer than %d bytes; skipping it", protocol.MaxHostCallID))
		return
	}
	need, known := protocol.HostPermission(f.Method)
	switch {
	case !known:
		reply(nil, &llm.Error{Code: llm.CodeUnsupported, Message: fmt.Sprintf("this core has no host call %q", e.held.String(f.Method))})
		return
	case need != "" && !e.manifest.Allows(need):
		reply(nil, &llm.Error{Code: protocol.CodePermissionDenied, Message: fmt.Sprintf("%s did not list the permission %s, which %s needs", e.manifest.ID, need, f.Method)})
		return
	case e.opts.Host == nil:
		reply(nil, &llm.Error{Code: llm.CodeUnavailable, Message: "this core takes no host calls"})
		return
	}
	a.mu.Lock()
	if a.calls >= protocol.MaxHostCallsWaiting {
		a.mu.Unlock()
		reply(nil, &llm.Error{Code: llm.CodeRateLimit, Message: fmt.Sprintf("%d host calls are waiting for their results already", protocol.MaxHostCallsWaiting)})
		return
	}
	a.calls++
	a.mu.Unlock()
	limit := hostCallLimit
	if f.Method == protocol.HostGenerate {
		limit = hostGenerateLimit
	}
	params := a.cleanParams(f.Method, f.Params)
	go func() {
		defer func() {
			a.mu.Lock()
			a.calls--
			a.mu.Unlock()
		}()
		ctx, cancel := context.WithTimeout(a.ctx, limit)
		defer cancel()
		result, err := e.opts.Host.Call(ctx, e.manifest.ID, f.Method, params)
		if err != nil && errors.Is(ctx.Err(), context.DeadlineExceeded) {
			err = &llm.Error{Code: llm.CodeUnavailable, Message: fmt.Sprintf(unansweredCallNote, limit)}
		}
		if a.ctx.Err() != nil {
			return
		}
		if err != nil {
			result = nil
		}
		reply(result, err)
	}()
}

func (a *attachment) cleanParams(method string, params json.RawMessage) json.RawMessage {
	held := &a.ext.held
	switch method {
	case protocol.HostNotify:
		var n protocol.Notify
		if json.Unmarshal(params, &n) != nil {
			return params
		}
		n.Title, n.Body = held.String(n.Title), held.String(n.Body)
		b, err := json.Marshal(n)
		if err != nil {
			return params
		}
		return b
	case protocol.HostEventsEmit:
		var em protocol.Emit
		if json.Unmarshal(params, &em) != nil {
			return params
		}
		r, _ := held.redactor()
		em.Data = r.Raw(em.Data)
		b, err := json.Marshal(em)
		if err != nil {
			return params
		}
		return b
	}
	return params
}
