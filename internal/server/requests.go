package server

import (
	"cmp"
	"context"
	"net/http"
	"net/netip"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/stdotwork/pluxy/internal/host"
	"github.com/stdotwork/pluxy/internal/route"
	"github.com/stdotwork/pluxy/internal/usage"
	"github.com/stdotwork/pluxy/management"
	"github.com/stdotwork/pluxy/sdk/llm"
)

type requestLinkKey struct{}

func WithRequestLink(ctx context.Context, generation uint64) context.Context {
	return context.WithValue(ctx, requestLinkKey{}, generation)
}

func RequestLink(ctx context.Context) (uint64, bool) {
	generation, ok := ctx.Value(requestLinkKey{}).(uint64)
	return generation, ok
}

func RequestLinkChanged(src Source) func(context.Context) bool {
	return func(ctx context.Context) bool {
		origin, ok := RequestLink(ctx)
		return ok && origin != linkGeneration(src)
	}
}

type Requests struct {
	mu    sync.Mutex
	open  map[string]*running
	added uint64

	onChange func()

	link uploadLink
}

func NewRequests() *Requests { return &Requests{open: map[string]*running{}} }

func (q *Requests) OnChange(f func()) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.onChange = f
}

func (q *Requests) changed() {
	q.mu.Lock()
	f := q.onChange
	q.mu.Unlock()
	if f != nil {
		f()
	}
}

func (q *Requests) Len() int {
	q.mu.Lock()
	defer q.mu.Unlock()
	return len(q.open)
}

type running struct {
	id       string
	seq      uint64
	linkGen  uint64
	start    time.Time
	endpoint string
	client   netip.Addr
	keyID    string
	cancel   context.CancelFunc
	changed  func()

	stopped atomic.Bool

	mu          sync.Mutex
	homeKey     *usage.Key
	format      string
	model       string
	stream      bool
	account     string
	accountName string
	provider    string
	upstream    string
	attempts    int

	progressed atomic.Int64
	replying   atomic.Bool
	link       *uploadLink
	uploadSlow func(time.Time)
	upload     requestUpload
}

func (q *Requests) begin(r *http.Request, g *Generation, f clientFormat, origin uint64) (*http.Request, *trace, *running) {
	if q == nil {
		r, t := requestTrace(r)
		return r, t, nil
	}
	t := traceOf(r)
	ctx := r.Context()
	if t == nil {
		t = newTrace()
		if s := accessStateOf(r); s != nil {
			s.trace = t
		}
		ctx = context.WithValue(ctx, traceKey{}, t)
	}
	ctx, cancel := context.WithCancel(WithRequestLink(ctx, origin))
	e := &running{id: t.id, linkGen: origin, start: time.Now(), endpoint: r.URL.Path, client: ClientIP(r),
		cancel: cancel, format: f.format}
	e.keyID, e.homeKey = g.usageKeys(clientToken(r, f.googleKeys))
	t.running = e
	q.add(e)
	return r.WithContext(host.WithProgress(ctx, e.progress)), t, e
}

func (q *Requests) beginTurn(r *http.Request, g *Generation, t *trace, start time.Time, model string, cancel context.CancelFunc, origin uint64) *running {
	if q == nil {
		return nil
	}
	e := &running{id: t.id, linkGen: origin, start: start, endpoint: r.URL.Path, client: ClientIP(r),
		cancel: cancel, format: llm.FormatOpenAIResponses, model: model, stream: true}
	e.keyID, e.homeKey = g.usageKeys(clientToken(r, false))
	t.running = e
	q.add(e)
	return e
}

func (q *Requests) add(e *running) {
	q.mu.Lock()
	q.added++
	e.seq = q.added
	q.open[e.id] = e
	e.changed = q.changed
	e.link, e.uploadSlow = &q.link, q.uploadSlow
	q.mu.Unlock()
	q.changed()
}

func (q *Requests) end(e *running) {
	if e == nil {
		return
	}
	q.mu.Lock()
	if q.open[e.id] == e {
		delete(q.open, e.id)
	}
	q.mu.Unlock()
	e.cancel()
	q.changed()
}

func (e *running) describe(req *llm.Request, home *usage.Key) {
	if e == nil {
		return
	}
	e.mu.Lock()
	if req == nil && e.homeKey == home {
		e.mu.Unlock()
		return
	}
	e.homeKey = home
	if req != nil {
		e.model, e.stream = req.Model, req.Stream
		if req.Native != nil && req.Native.Format != "" {
			e.format = req.Native.Format
		}
	}
	e.mu.Unlock()
	if e.changed != nil {
		e.changed()
	}
}

func (e *running) attempt(a route.Attempt) {
	if e == nil {
		return
	}
	e.mu.Lock()
	e.account, e.accountName, e.provider, e.upstream = a.Account, a.Name, a.Extension, a.Model
	e.attempts++
	e.progressed.Store(time.Now().UnixNano())
	e.replying.Store(false)
	e.upload = requestUpload{}
	e.mu.Unlock()
	if e.changed != nil {
		e.changed()
	}
}

func (e *running) progress(p host.Progress) {
	if e == nil {
		return
	}
	now := time.Now()
	e.progressed.Store(now.UnixNano())
	if p.Replying && !e.replying.Load() {
		e.replying.Store(true)
	}
	if p.Upload != nil {
		e.uploaded(*p.Upload, now)
	}
}

func (e *running) byOperator() bool { return e != nil && e.stopped.Load() }

func (e *running) view() (management.RunningRequest, *usage.Key) {
	v := management.RunningRequest{ID: e.id, StartedAt: e.start.UTC(), Endpoint: e.endpoint, KeyID: e.keyID}
	if e.client.IsValid() {
		v.ClientIP = e.client.String()
	}
	e.mu.Lock()
	v.Format, v.Model, v.Stream = e.format, e.model, e.stream
	v.Account, v.AccountName, v.Provider, v.UpstreamModel, v.Attempts = e.account, e.accountName, e.provider, e.upstream, e.attempts
	upload, home := e.upload, e.homeKey
	e.mu.Unlock()
	if at := e.progressed.Load(); at != 0 {
		v.ProgressAt, v.Replying = new(time.Unix(0, at).UTC()), e.replying.Load()
	}
	v.State = management.RequestWaiting
	switch {
	case v.Replying:
		v.State = management.RequestReplying
	case upload.running():
		v.State, v.Upload = management.RequestUploading, &management.RequestUpload{Sent: upload.sent, Size: upload.size}
	}
	return v, home
}

func (q *Requests) List() []management.RunningRequest {
	out := []management.RunningRequest{}
	q.Visit(func(r management.RunningRequest, _ uint64, _ *usage.Key) { out = append(out, r) })
	return out
}

func (q *Requests) Visit(visit func(management.RunningRequest, uint64, *usage.Key)) {
	if q == nil {
		return
	}
	q.mu.Lock()
	es := make([]*running, 0, len(q.open))
	for _, e := range q.open {
		es = append(es, e)
	}
	q.mu.Unlock()
	slices.SortFunc(es, func(a, b *running) int {
		return cmp.Or(a.start.Compare(b.start), cmp.Compare(a.seq, b.seq))
	})
	for _, e := range es {
		request, home := e.view()
		visit(request, e.linkGen, home)
	}
}

func (q *Requests) Cancel(id string) (management.RunningRequest, bool) {
	if q == nil {
		return management.RunningRequest{}, false
	}
	q.mu.Lock()
	e := q.open[id]
	q.mu.Unlock()
	if e == nil {
		return management.RunningRequest{}, false
	}
	v, _ := e.view()
	e.stopped.Store(true)
	e.cancel()
	return v, true
}

func cancelledError() *llm.Error {
	return &llm.Error{Code: llm.CodeCancelled, Message: "the request was cancelled"}
}

func (g *Generation) cancelledUnread(w http.ResponseWriter, r *http.Request, f clientFormat, arrived time.Time, metered bool) {
	t := traceOf(r)
	if t == nil || !t.running.byOperator() {
		return
	}
	var m *meter
	if metered {
		m = g.newMeter(r, arrived, llm.Request{}, clientToken(r, f.googleKeys))
	}
	e := cancelledError()
	m.fail(e, f.writeError(w, e))
}

func cancelledBeforeRouting(w http.ResponseWriter, r *http.Request, f clientFormat, m *meter) bool {
	if r.Context().Err() == nil {
		return false
	}
	noteClientLeft(r)
	e := cancelledError()
	m.fail(e, f.writeError(w, e))
	return true
}
