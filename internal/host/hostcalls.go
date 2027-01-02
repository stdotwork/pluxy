package host

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"
	"unicode/utf8"

	"github.com/stdotwork/pluxy/sdk/llm"
	"github.com/stdotwork/pluxy/sdk/protocol"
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
	maxQueuedFrames    = 64
	maxQueuedBytes     = 4 << 20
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
				if ev.Type == protocol.EventRequestFinished && e.info.ProtocolMinor < protocol.UsageDetailsMinor {
					ev.Data = downgradeFinished(ev.Data)
				}
				if !a.sendWait(protocol.AttachFrame{Type: protocol.TypeEvent, ID: e.nextID(), Event: &ev}) {
					return
				}
			}
		}
	}()
}

func downgradeFinished(data json.RawMessage) json.RawMessage {
	var record protocol.UsageRecord
	if json.Unmarshal(data, &record) != nil {
		return nil
	}
	downgradeUsageRecord(&record)
	b, _ := json.Marshal(record)
	return b
}

func downgradeUsagePage(data json.RawMessage) (json.RawMessage, *llm.Error) {
	var page protocol.UsagePage
	if err := json.Unmarshal(data, &page); err != nil {
		return nil, &llm.Error{Code: llm.CodeInternal, Message: err.Error()}
	}
	for i := range page.Events {
		downgradeUsageRecord(&page.Events[i])
	}
	b, _ := json.Marshal(page)
	return b, nil
}

func downgradeUsageRecord(r *protocol.UsageRecord) {
	r.ChainModel = ""
	r.ReplyNote = ""
	r.PinnedAccount = ""
	r.CostEstimated = false
}

var paramsLimit = map[string]int{
	protocol.HostNotify:     16 << 10,
	protocol.HostEventsEmit: protocol.MaxEmitData + 16<<10,
}

func frameWeight(f protocol.AttachFrame) int {
	return protocol.JSONSize(f)
}

func (a *attachment) sendWait(f protocol.AttachFrame) bool {
	return a.sendWhile(context.Background(), f)
}

func (a *attachment) sendWhile(ctx context.Context, f protocol.AttachFrame) bool {
	stop := context.AfterFunc(ctx, func() {
		a.mu.Lock()
		a.room.Broadcast()
		a.mu.Unlock()
	})
	defer stop()
	w := frameWeight(f)
	a.mu.Lock()
	for !a.closed && ctx.Err() == nil && len(a.queue) > 0 && (len(a.queue) >= maxQueuedFrames || a.queued+w > maxQueuedBytes) {
		a.room.Wait()
	}
	if a.closed || ctx.Err() != nil {
		a.mu.Unlock()
		return false
	}
	a.enqueue(f)
	a.mu.Unlock()
	a.poke()
	return true
}

type hostAnswer struct {
	result json.RawMessage
	err    *llm.Error
}

func (a *attachment) hostCall(f protocol.AttachFrame) {
	e := a.ext
	reply := func(result json.RawMessage, err *llm.Error) {
		a.sendWait(protocol.AttachFrame{Type: protocol.TypeHostResult, ID: f.ID, Result: result, Error: err})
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
	case paramsLimit[f.Method] > 0 && len(f.Params) > paramsLimit[f.Method]:
		reply(nil, &llm.Error{Code: protocol.CodeTooLarge, Message: fmt.Sprintf("the params of %s are %d bytes, more than the %d core reads", f.Method, len(f.Params), paramsLimit[f.Method])})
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
	limit := cmp.Or(e.opts.hostCallLimit, hostCallLimit)
	if f.Method == protocol.HostGenerate {
		limit = cmp.Or(e.opts.hostCallLimit, hostGenerateLimit)
	}
	go a.serveHostCall(f.Method, a.cleanParams(f.Method, f.Params), limit, reply)
}

func (a *attachment) serveHostCall(method string, params json.RawMessage, limit time.Duration, reply func(json.RawMessage, *llm.Error)) {
	defer func() {
		a.mu.Lock()
		a.calls--
		a.mu.Unlock()
	}()
	e := a.ext
	ctx, cancel := context.WithTimeout(a.ctx, limit)
	defer cancel()
	answered := make(chan hostAnswer, 1)
	go func() {
		result, err := e.opts.Host.Call(ctx, e.manifest.ID, method, params)
		if err == nil && method == protocol.HostUsageQuery && e.info.ProtocolMinor < protocol.UsageDetailsMinor {
			result, err = downgradeUsagePage(result)
		}
		answered <- hostAnswer{result, err}
	}()
	late := &llm.Error{Code: llm.CodeUnavailable, Message: fmt.Sprintf(unansweredCallNote, limit)}
	select {
	case ans := <-answered:
		switch {
		case a.ctx.Err() != nil:
		case ans.err != nil && errors.Is(ctx.Err(), context.DeadlineExceeded):
			reply(nil, late)
		case ans.err != nil:
			reply(nil, ans.err)
		default:
			reply(ans.result, nil)
		}
	case <-ctx.Done():
		if a.ctx.Err() == nil {
			reply(nil, late)
		}
		<-answered
	}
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
