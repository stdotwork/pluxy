package hooks

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/stdotwork/pluxy/internal/breaker"
	"github.com/stdotwork/pluxy/internal/contrib"
	"github.com/stdotwork/pluxy/internal/uipiece"
	"github.com/stdotwork/pluxy/internal/upheader"
	"github.com/stdotwork/pluxy/sdk/llm"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

const (
	MaxHooks        = 32
	DefaultBudgetMS = 200
	MaxBudgetMS     = 2000
	OnErrorPass     = "pass"
	OnErrorRefuse   = "refuse"
	AsyncQueue      = 256
	TapBatch        = 16
	TapWait         = 2 * time.Millisecond
	tapHeld         = 1024
	maxMessage      = 1000
)

const (
	FieldSystem      = "system"
	FieldMessages    = "messages"
	FieldLast        = "messages.last"
	FieldTools       = "tools"
	FieldToolResults = "tool_results"
	FieldParams      = "params"
	FieldRequest     = "request"
	FieldNative      = "native"
)

var Fields = []string{FieldSystem, FieldMessages, FieldLast, FieldTools, FieldToolResults, FieldParams, FieldRequest, FieldNative}

var Formats = []string{llm.FormatOpenAIChat, llm.FormatOpenAIResponses, llm.FormatAnthropicMessages, llm.FormatGeminiGenerate,
	llm.FormatOpenAIResponsesCompact, llm.FormatGeminiInteractions, llm.FormatOpenAIEmbeddings, llm.FormatGeminiEmbedContent,
	llm.FormatGeminiBatchEmbedContents, llm.FormatOpenAIResponsesInputTokens, llm.FormatOpenAIImagesGenerations,
	llm.FormatOpenAIImagesEdits, llm.FormatOpenAIAudioSpeech, llm.FormatOpenAIAudioTranscriptions, llm.FormatOpenAIAudioTranslations,
	llm.FormatCodexAlphaSearch}

type Decl struct {
	ID       string   `json:"id"`
	Phase    string   `json:"phase"`
	Mode     string   `json:"mode"`
	Fields   []string `json:"fields,omitempty"`
	Formats  []string `json:"formats,omitempty"`
	BudgetMS *int     `json:"budget_ms,omitempty"`
	OnError  string   `json:"on_error,omitempty"`
}

func (d *Decl) UnmarshalJSON(b []byte) error {
	type plain Decl
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	var p plain
	if err := dec.Decode(&p); err != nil {
		return fmt.Errorf("a hook: %w", err)
	}
	*d = Decl(p)
	return nil
}

var hookID = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)

func Check(decls []Decl) error {
	if len(decls) > MaxHooks {
		return fmt.Errorf("contributes.hooks lists more than %d hooks", MaxHooks)
	}
	seen := map[string]bool{}
	for i, d := range decls {
		if err := check(d); err != nil {
			name := fmt.Sprintf("contributes.hooks[%d]", i)
			if d.ID != "" {
				name += fmt.Sprintf(" (%s)", d.ID)
			}
			return fmt.Errorf("%s: %w", name, err)
		}
		if seen[d.ID] {
			return fmt.Errorf("contributes.hooks[%d]: the id %q is used twice", i, d.ID)
		}
		seen[d.ID] = true
	}
	return nil
}

func check(d Decl) error {
	if !hookID.MatchString(d.ID) {
		return errors.New("id must be 1 to 64 characters from a-z, 0-9, _ and -, starting with a letter or digit")
	}
	modes := map[string][]string{
		protocol.HookPhaseRequest: {protocol.HookObserve, protocol.HookTransform, protocol.HookGate},
		protocol.HookPhaseAttempt: {protocol.HookObserve, protocol.HookTransform, protocol.HookGate},
		protocol.HookPhaseReply:   {protocol.HookObserve},
	}
	allowed, ok := modes[d.Phase]
	if !ok {
		return fmt.Errorf("phase must be %s, %s or %s", protocol.HookPhaseRequest, protocol.HookPhaseAttempt, protocol.HookPhaseReply)
	}
	if !slices.Contains(allowed, d.Mode) {
		return fmt.Errorf("a %s hook's mode must be %s", d.Phase, strings.Join(allowed, ", "))
	}
	if d.BudgetMS != nil && (*d.BudgetMS < 1 || *d.BudgetMS > MaxBudgetMS) {
		return fmt.Errorf("budget_ms must be 1 to %d", MaxBudgetMS)
	}
	switch d.OnError {
	case "", OnErrorPass, OnErrorRefuse:
	default:
		return fmt.Errorf("on_error must be %s or %s", OnErrorPass, OnErrorRefuse)
	}
	switch {
	case d.Mode == protocol.HookGate && d.OnError == "":
		return fmt.Errorf("a gate must say with on_error what happens to a request when it fails: %s lets the request on unchecked, %s refuses it", OnErrorPass, OnErrorRefuse)
	case d.Mode == protocol.HookObserve && d.OnError != "":
		return errors.New("an observe hook is never waited on, so it takes no on_error")
	}
	transformsBody := d.Phase == protocol.HookPhaseRequest && d.Mode == protocol.HookTransform
	if transformsBody {
		if len(d.Formats) == 0 {
			return fmt.Errorf("a request transform hook edits the client's body, so it must list the client formats it reads in formats (%s)", strings.Join(Formats, ", "))
		}
		if len(d.Fields) > 0 {
			return errors.New("a request transform hook gets the client's whole body; fields are for observe and gate hooks")
		}
	}
	for i, f := range d.Formats {
		if !slices.Contains(Formats, f) {
			return fmt.Errorf("formats[%d]: %q is not a client format (%s)", i, f, strings.Join(Formats, ", "))
		}
	}
	if d.Phase == protocol.HookPhaseReply && len(d.Fields) > 0 {
		return errors.New("a reply hook gets the reply's events; fields are for request and attempt hooks")
	}
	for i, f := range d.Fields {
		if !slices.Contains(Fields, f) {
			return fmt.Errorf("fields[%d]: %q is not a field (%s)", i, f, strings.Join(Fields, ", "))
		}
		if slices.Index(d.Fields, f) != i {
			return fmt.Errorf("fields: %q is listed twice", f)
		}
	}
	return nil
}

func NeedsNativeMinor(decls []Decl) bool {
	return slices.ContainsFunc(decls, func(d Decl) bool {
		transformsBody := d.Phase == protocol.HookPhaseRequest && d.Mode == protocol.HookTransform
		return slices.Contains(d.Fields, FieldNative) || (len(d.Formats) > 0 && !transformsBody)
	})
}

type Failure int

const (
	Failed Failure = iota + 1
	Overloaded
	TimedOut
)

type Error struct {
	Kind Failure
	Err  error
}

func (e *Error) Error() string { return e.Err.Error() }

func Errorf(kind Failure, format string, args ...any) *Error {
	return &Error{Kind: kind, Err: fmt.Errorf(format, args...)}
}

type Caller interface {
	Hook(ctx context.Context, budget time.Duration, call protocol.HookCall, body []byte) (protocol.HookResult, []byte, *Error)
}

type Hook struct {
	decl    Decl
	budget  time.Duration
	onError string
	breaker breaker.Breaker
	stats   counters
	lat     latencies
}

type counters struct {
	calls, passed, replaced, refused, timeouts, overloads, errors, skipped, dropped atomic.Int64
}

type Package struct {
	ID      string
	Title   string
	caller  Caller
	hooks   []*Hook
	async   chan struct{}
	now     func() time.Time
	Pool    func() (open, idle, waiting int)
	MaxBody int
	Count   func(counter string, n int64)
}

func New(pkg, title string, decls []Decl, c Caller) (*Package, error) {
	if err := Check(decls); err != nil {
		return nil, err
	}
	p := &Package{ID: pkg, Title: title, caller: c, async: make(chan struct{}, AsyncQueue), now: time.Now, MaxBody: protocol.MaxFrame}
	for _, d := range decls {
		budget := DefaultBudgetMS
		if d.BudgetMS != nil {
			budget = *d.BudgetMS
		}
		onError := d.OnError
		if onError == "" {
			onError = OnErrorPass
		}
		p.hooks = append(p.hooks, &Hook{decl: d, budget: time.Duration(budget) * time.Millisecond, onError: onError})
	}
	return p, nil
}

func (p *Package) count(counter string) {
	if p.Count != nil {
		p.Count(counter, 1)
	}
}

func (p *Package) name() string {
	if p.Title != "" {
		return p.Title
	}
	return p.ID
}

func (p *Package) of(phase string, modes ...string) []*Hook {
	var out []*Hook
	for _, h := range p.hooks {
		if h.decl.Phase == phase && slices.Contains(modes, h.decl.Mode) {
			out = append(out, h)
		}
	}
	return out
}

func (h *Hook) takes(format string) bool {
	return len(h.decl.Formats) == 0 || slices.Contains(h.decl.Formats, format)
}

type madeByKey struct{}

func MadeBy(ctx context.Context, pkg string) context.Context {
	return context.WithValue(ctx, madeByKey{}, pkg)
}

func madeBy(ctx context.Context) string {
	pkg, _ := ctx.Value(madeByKey{}).(string)
	return pkg
}

func (p *Package) forRequest(ctx context.Context, phase string, modes ...string) []*Hook {
	if pkg := madeBy(ctx); pkg != "" && pkg == p.ID {
		return nil
	}
	format := ""
	if in := contrib.InfoOf(ctx); in != nil {
		format = in.Format
	}
	return slices.DeleteFunc(p.of(phase, modes...), func(h *Hook) bool { return !h.takes(format) })
}

func (p *Package) Steps() contrib.Steps {
	var st contrib.Steps
	if len(p.of(protocol.HookPhaseRequest, protocol.HookTransform)) > 0 {
		st.Body = []contrib.BodyStep{bodyStep{p}}
	}
	if len(p.of(protocol.HookPhaseRequest, protocol.HookGate, protocol.HookObserve)) > 0 {
		st.Request = []contrib.RequestStep{requestStep{p}}
	}
	if len(p.of(protocol.HookPhaseAttempt, protocol.HookObserve, protocol.HookTransform, protocol.HookGate)) > 0 {
		st.Attempt = []contrib.AttemptStep{attemptStep{p}}
	}
	if len(p.of(protocol.HookPhaseReply, protocol.HookObserve)) > 0 {
		st.Reply = []contrib.ReplyStep{replyStep{p}}
	}
	return st
}

type outcome struct {
	res    protocol.HookResult
	body   []byte
	ok     bool
	reason string
}

func (p *Package) call(ctx context.Context, h *Hook, call protocol.HookCall, body []byte) outcome {
	if until, open := h.breaker.Open(p.now()); open {
		h.stats.skipped.Add(1)
		return outcome{reason: fmt.Sprintf("it failed repeatedly, so core stopped calling it for %v", until.Sub(p.now()).Round(time.Second))}
	}
	call.Hook, call.Phase, call.Mode = h.decl.ID, h.decl.Phase, h.decl.Mode
	h.stats.calls.Add(1)
	start := time.Now()
	res, out, err := p.caller.Hook(ctx, h.budget, call, body)
	if err != nil {
		switch {
		case err.Kind == Overloaded:
			h.stats.overloads.Add(1)
			p.count(uipiece.CounterHookOverloads)
			h.breaker.Abandon()
		case ctx.Err() != nil:
			h.breaker.Abandon()
		case err.Kind == TimedOut:
			h.lat.add(time.Since(start))
			h.breaker.Fail(p.now())
			h.stats.timeouts.Add(1)
			p.count(uipiece.CounterHookTimeouts)
		default:
			h.breaker.Fail(p.now())
			h.stats.errors.Add(1)
		}
		return outcome{reason: err.Error()}
	}
	h.lat.add(time.Since(start))
	if why := p.invalid(h, res, out); why != "" {
		h.breaker.Fail(p.now())
		h.stats.errors.Add(1)
		return outcome{reason: why}
	}
	h.breaker.Succeed()
	switch res.Action {
	case protocol.HookReplace:
		h.stats.replaced.Add(1)
	case protocol.HookRefuse:
		h.stats.refused.Add(1)
		p.count(uipiece.CounterHookRefusals)
	default:
		h.stats.passed.Add(1)
		if len(res.Headers) > 0 {
			h.stats.replaced.Add(1)
		}
	}
	return outcome{res: res, body: out, ok: true}
}

func (p *Package) invalid(h *Hook, res protocol.HookResult, body []byte) string {
	transformsBody := h.decl.Phase == protocol.HookPhaseRequest && h.decl.Mode == protocol.HookTransform
	if h.decl.Mode == protocol.HookObserve && (res.Action != protocol.HookContinue || len(res.Headers) > 0) {
		return fmt.Sprintf("an observe hook answers continue with nothing else, and it answered %q", res.Action)
	}
	if len(res.Headers) > 0 && (h.decl.Phase != protocol.HookPhaseAttempt || h.decl.Mode != protocol.HookTransform) {
		return "only an attempt transform hook may set headers"
	}
	switch res.Action {
	case protocol.HookContinue:
		if len(body) > 0 {
			return "it answered continue with a body"
		}
		if len(res.Headers) > 0 {
			return checkHeaders(res.Headers)
		}
	case protocol.HookReplace:
		if !transformsBody {
			return "only a request transform hook may answer replace"
		}
		if len(body) == 0 {
			return "it answered replace without a body"
		}
		if len(body) > p.MaxBody {
			return fmt.Sprintf("its body is larger than %d bytes", p.MaxBody)
		}
	case protocol.HookRefuse:
		if h.decl.Mode != protocol.HookGate {
			return "only a gate may answer refuse"
		}
		if len(body) > 0 {
			return "it answered refuse with a body"
		}
		if res.Status < 400 || res.Status > 599 {
			return fmt.Sprintf("its refusal has status %d, not 400 to 599", res.Status)
		}
		if res.Message == "" || utf8.RuneCountInString(res.Message) > maxMessage || !utf8.ValidString(res.Message) {
			return fmt.Sprintf("its refusal needs a message of 1 to %d characters", maxMessage)
		}
	default:
		return fmt.Sprintf("it answered %q, not continue, replace or refuse", res.Action)
	}
	return ""
}

func checkHeaders(h map[string]string) string {
	set := map[string]string{}
	seen := map[string]bool{}
	for k, v := range h {
		name := http.CanonicalHeaderKey(k)
		if seen[name] {
			return fmt.Sprintf("it named header %s twice, and names that differ only in letter case are the same header", name)
		}
		seen[name] = true
		if upheader.Secret(k) {
			return fmt.Sprintf("it set header %s, which carries credentials", k)
		}
		if v == "" {
			if err := upheader.Check("headers", map[string]string{k: "x"}); err != nil {
				return err.Error()
			}
			continue
		}
		if strings.HasPrefix(v, "$") {
			return fmt.Sprintf("header %s: a hook sets a fixed value", k)
		}
		set[k] = v
	}
	if err := upheader.Check("headers", set); err != nil {
		return err.Error()
	}
	return ""
}

func (p *Package) failed(h *Hook, why string) *llm.Error {
	if h.onError != OnErrorRefuse {
		return nil
	}
	return &llm.Error{Code: llm.CodeUnavailable, Status: http.StatusServiceUnavailable, RefusedBy: p.ID,
		Message: fmt.Sprintf("%s could not check this request (hook %s: %s), and it refuses what it cannot check", p.name(), h.decl.ID, why)}
}

func (p *Package) refusal(res protocol.HookResult) *llm.Error {
	code := llm.CodeInvalidRequest
	switch {
	case res.Status == http.StatusUnauthorized:
		code = llm.CodeAuth
	case res.Status == http.StatusForbidden:
		code = llm.CodePermission
	case res.Status == http.StatusNotFound:
		code = llm.CodeNotFound
	case res.Status == http.StatusTooManyRequests:
		code = llm.CodeRateLimit
	case res.Status >= 500:
		code = llm.CodeUnavailable
	}
	return &llm.Error{Code: code, Status: res.Status, ProviderCode: res.Code, RefusedBy: p.ID, Message: fmt.Sprintf("%s refused this request: %s", p.name(), res.Message)}
}

func (p *Package) observe(ctx context.Context, h *Hook, call protocol.HookCall) {
	select {
	case p.async <- struct{}{}:
	default:
		h.stats.dropped.Add(1)
		return
	}
	go func() {
		defer func() { <-p.async }()
		p.call(context.WithoutCancel(ctx), h, call, nil)
	}()
}

func Meta(ctx context.Context) protocol.HookRequest {
	in := contrib.InfoOf(ctx)
	if in == nil {
		return protocol.HookRequest{}
	}
	r := protocol.HookRequest{ID: in.ID, Entry: string(in.Entry), Format: in.Format, Model: in.Model, Stream: in.Stream, Size: in.Size}
	if in.Header != nil {
		r.Client = in.Header.Get("User-Agent")
		for k, v := range in.Header {
			if protocol.SecretName(k) || len(v) == 0 {
				continue
			}
			if r.Headers == nil {
				r.Headers = map[string]string{}
			}
			r.Headers[strings.ToLower(k)] = strings.Join(v, ", ")
		}
	}
	return r
}

type fieldSet struct {
	req  *llm.Request
	done map[string]json.RawMessage
}

func (f *fieldSet) get(names []string) map[string]json.RawMessage {
	if len(names) == 0 || f.req == nil {
		return nil
	}
	if f.done == nil {
		f.done = map[string]json.RawMessage{}
	}
	out := map[string]json.RawMessage{}
	for _, n := range names {
		v, ok := f.done[n]
		if !ok {
			v = field(f.req, n)
			f.done[n] = v
		}
		out[n] = v
	}
	return out
}

func field(r *llm.Request, name string) json.RawMessage {
	var v any
	switch name {
	case FieldSystem:
		v = itemsWhere(r.Items, func(it llm.Item) bool { return it.Role == llm.RoleSystem || it.Role == llm.RoleDeveloper })
	case FieldMessages:
		v = itemsWhere(r.Items, func(it llm.Item) bool { return it.Role != llm.RoleSystem && it.Role != llm.RoleDeveloper })
	case FieldLast:
		if n := len(r.Items); n > 0 {
			v = r.Items[n-1]
		}
	case FieldTools:
		v = r.Tools
	case FieldToolResults:
		v = itemsWhere(r.Items, func(it llm.Item) bool { return it.Type == llm.ItemTypeToolResult })
	case FieldParams:
		v = struct {
			Model   string      `json:"model"`
			Stream  bool        `json:"stream"`
			Options llm.Options `json:"options"`
		}{r.Model, r.Stream, r.Options}
	case FieldRequest:
		c := *r
		c.Native = nil
		v = c
	case FieldNative:
		v = r.Native
	}
	b, err := json.Marshal(v)
	if err != nil {
		return json.RawMessage("null")
	}
	return b
}

func itemsWhere(items []llm.Item, keep func(llm.Item) bool) []llm.Item {
	out := []llm.Item{}
	for _, it := range items {
		if keep(it) {
			out = append(out, it)
		}
	}
	return out
}

type bodyStep struct{ p *Package }

func (s bodyStep) Body(ctx context.Context, b *contrib.Body) *llm.Error {
	p := s.p
	for _, h := range p.of(protocol.HookPhaseRequest, protocol.HookTransform) {
		if !h.takes(b.Format) {
			continue
		}
		call := protocol.HookCall{Request: Meta(ctx)}
		call.Request.Size = len(b.Bytes)
		o := p.call(ctx, h, call, b.Bytes)
		if !o.ok {
			if e := p.failed(h, o.reason); e != nil {
				return e
			}
			continue
		}
		if o.res.Action == protocol.HookReplace {
			b.Bytes = o.body
		}
	}
	return nil
}

type requestStep struct{ p *Package }

func (s requestStep) Request(ctx context.Context, r *contrib.Request) *llm.Error {
	p := s.p
	fields := fieldSet{req: r.LLM}
	for _, h := range p.forRequest(ctx, protocol.HookPhaseRequest, protocol.HookGate, protocol.HookObserve) {
		call := protocol.HookCall{Request: Meta(ctx), Fields: fields.get(h.decl.Fields)}
		if h.decl.Mode == protocol.HookObserve {
			p.observe(ctx, h, call)
			continue
		}
		o := p.call(ctx, h, call, nil)
		if !o.ok {
			if e := p.failed(h, o.reason); e != nil {
				return e
			}
			continue
		}
		if o.res.Action == protocol.HookRefuse {
			return p.refusal(o.res)
		}
	}
	return nil
}

type attemptStep struct{ p *Package }

func (s attemptStep) Attempt(ctx context.Context, a *contrib.Attempt) *llm.Error {
	p := s.p
	fields := fieldSet{req: a.LLM}
	for _, h := range p.forRequest(ctx, protocol.HookPhaseAttempt, protocol.HookObserve, protocol.HookTransform, protocol.HookGate) {
		call := protocol.HookCall{Request: Meta(ctx), Account: &protocol.HookAccount{ID: a.Public, Provider: a.Extension, Model: a.Model}, Fields: fields.get(h.decl.Fields)}
		if h.decl.Mode == protocol.HookObserve {
			p.observe(ctx, h, call)
			continue
		}
		o := p.call(ctx, h, call, nil)
		if !o.ok {
			if e := p.failed(h, o.reason); e != nil {
				return e
			}
			continue
		}
		if o.res.Action == protocol.HookRefuse {
			return p.refusal(o.res)
		}
		for k, v := range o.res.Headers {
			if a.Headers == nil {
				a.Headers = map[string]string{}
			}
			for have := range a.Headers {
				if strings.EqualFold(have, k) {
					delete(a.Headers, have)
				}
			}
			a.Headers[http.CanonicalHeaderKey(k)] = v
		}
	}
	return nil
}

type replyStep struct{ p *Package }

func (s replyStep) Reply(ctx context.Context, _ *contrib.Reply) func(llm.Event) {
	p := s.p
	var taps []*tap
	for _, h := range p.forRequest(ctx, protocol.HookPhaseReply, protocol.HookObserve) {
		taps = append(taps, &tap{p: p, h: h, ctx: context.WithoutCancel(ctx), req: Meta(ctx)})
	}
	return func(ev llm.Event) {
		for _, t := range taps {
			t.add(ev)
		}
	}
}

type tap struct {
	p       *Package
	h       *Hook
	ctx     context.Context
	req     protocol.HookRequest
	mu      sync.Mutex
	batch   []llm.Event
	queue   [][]llm.Event
	held    int
	timer   *time.Timer
	sending bool
}

func (t *tap) add(ev llm.Event) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.held >= tapHeld && !ev.Terminal() {
		t.h.stats.dropped.Add(1)
		return
	}
	if len(ev.Raw) > protocol.MaxFrame {
		ev.Raw = nil
	}
	t.batch = append(t.batch, ev)
	t.held++
	switch {
	case ev.Terminal() || len(t.batch) >= TapBatch:
		t.cut()
	case len(t.batch) == 1:
		t.timer = time.AfterFunc(TapWait, func() {
			t.mu.Lock()
			defer t.mu.Unlock()
			t.cut()
		})
	}
}

func (t *tap) cut() {
	if t.timer != nil {
		t.timer.Stop()
		t.timer = nil
	}
	if len(t.batch) == 0 {
		return
	}
	t.queue = append(t.queue, t.batch)
	t.batch = nil
	if t.sending {
		return
	}
	select {
	case t.p.async <- struct{}{}:
	default:
		n := countEvents(t.queue)
		t.h.stats.dropped.Add(int64(n))
		t.held -= n
		t.queue = nil
		return
	}
	t.sending = true
	go t.send()
}

func (t *tap) send() {
	defer func() { <-t.p.async }()
	for {
		t.mu.Lock()
		if len(t.queue) == 0 {
			t.sending = false
			t.mu.Unlock()
			return
		}
		events := t.queue[0]
		t.queue = t.queue[1:]
		t.mu.Unlock()
		t.sendBatch(events)
		t.mu.Lock()
		t.held -= len(events)
		t.mu.Unlock()
	}
}

func (t *tap) sendBatch(events []llm.Event) {
	const hookOverhead = 1024
	limit := protocol.MaxFrame - protocol.JSONSize(t.req) - hookOverhead
	send := func(batch []llm.Event) {
		if len(batch) > 0 {
			t.p.call(t.ctx, t.h, protocol.HookCall{Request: t.req, Events: batch}, nil)
		}
	}
	start, used := 0, 0
	for i := range events {
		ev := events[i]
		ev.Raw = nil
		size := protocol.JSONSize(ev) + 1
		if raw := events[i].Raw; len(raw) > 0 {
			if withRaw := size + len(`,"raw":`) + len(raw); withRaw <= limit {
				size = withRaw
			} else {
				events[i].Raw = nil
			}
		}
		if used+size > limit {
			send(events[start:i])
			start, used = i, 0
		}
		if size > limit {
			t.h.stats.dropped.Add(1)
			start++
			continue
		}
		used += size
	}
	send(events[start:])
}

func countEvents(q [][]llm.Event) int {
	n := 0
	for _, b := range q {
		n += len(b)
	}
	return n
}

type latencies struct {
	mu   sync.Mutex
	ring [512]time.Duration
	n    int
}

func (l *latencies) add(d time.Duration) {
	l.mu.Lock()
	l.ring[l.n%len(l.ring)] = d
	l.n++
	l.mu.Unlock()
}

func (l *latencies) percentiles() (p50, p99 time.Duration) {
	l.mu.Lock()
	n := min(l.n, len(l.ring))
	s := slices.Clone(l.ring[:n])
	l.mu.Unlock()
	if n == 0 {
		return 0, 0
	}
	slices.Sort(s)
	return s[n*50/100], s[min(n-1, n*99/100)]
}

type HookStatus struct {
	Hook          string  `json:"hook"`
	Phase         string  `json:"phase"`
	Mode          string  `json:"mode"`
	OnError       string  `json:"on_error,omitempty"`
	BudgetMS      int64   `json:"budget_ms"`
	Calls         int64   `json:"calls"`
	Passed        int64   `json:"passed"`
	Replaced      int64   `json:"replaced"`
	Refused       int64   `json:"refused"`
	Timeouts      int64   `json:"timeouts"`
	Overloads     int64   `json:"overloads"`
	Errors        int64   `json:"errors"`
	Skipped       int64   `json:"skipped"`
	Dropped       int64   `json:"dropped"`
	P50MS         float64 `json:"p50_ms"`
	P99MS         float64 `json:"p99_ms"`
	Breaker       string  `json:"breaker"`
	BreakerOpened int64   `json:"breaker_opened"`
}

type PackageStatus struct {
	Package     string       `json:"package"`
	Connections int          `json:"connections"`
	Idle        int          `json:"idle"`
	Waiting     int          `json:"waiting"`
	Hooks       []HookStatus `json:"hooks"`
}

const (
	BreakerClosed = "closed"
	BreakerOpen   = "open"
)

func (p *Package) Status() PackageStatus {
	st := PackageStatus{Package: p.ID, Hooks: []HookStatus{}}
	if p.Pool != nil {
		st.Connections, st.Idle, st.Waiting = p.Pool()
	}
	for _, h := range p.hooks {
		p50, p99 := h.lat.percentiles()
		hs := HookStatus{Hook: h.decl.ID, Phase: h.decl.Phase, Mode: h.decl.Mode, BudgetMS: h.budget.Milliseconds(),
			Calls: h.stats.calls.Load(), Passed: h.stats.passed.Load(), Replaced: h.stats.replaced.Load(), Refused: h.stats.refused.Load(),
			Timeouts: h.stats.timeouts.Load(), Overloads: h.stats.overloads.Load(), Errors: h.stats.errors.Load(), Skipped: h.stats.skipped.Load(),
			Dropped: h.stats.dropped.Load(), P50MS: ms(p50), P99MS: ms(p99), Breaker: BreakerClosed, BreakerOpened: h.breaker.Opened()}
		if h.decl.Mode != protocol.HookObserve {
			hs.OnError = h.onError
		}
		if h.breaker.IsOpen(p.now()) {
			hs.Breaker = BreakerOpen
		}
		st.Hooks = append(st.Hooks, hs)
	}
	return st
}

func ms(d time.Duration) float64 { return float64(d.Microseconds()) / 1000 }
