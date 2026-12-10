package routers

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/stdotwork/pluxy/next/internal/breaker"
	"github.com/stdotwork/pluxy/next/internal/hooks"
	"github.com/stdotwork/pluxy/next/protocol"
)

const (
	MaxStrategies   = 16
	MaxModels       = 16
	DefaultBudgetMS = 200
	MaxBudgetMS     = 2000
	NeedsPrompt     = "prompt"
	maxTitle        = 80
	maxSummary      = 300
)

type StrategyDecl struct {
	ID       string `json:"id"`
	Title    string `json:"title"`
	Summary  string `json:"summary"`
	BudgetMS *int   `json:"budget_ms,omitempty"`
}

type ModelDecl struct {
	ID       string   `json:"id"`
	Title    string   `json:"title"`
	Summary  string   `json:"summary"`
	Needs    []string `json:"needs,omitempty"`
	Fallback string   `json:"fallback,omitempty"`
	BudgetMS *int     `json:"budget_ms,omitempty"`
}

type Decls struct {
	Strategies []StrategyDecl `json:"strategies,omitempty"`
	Models     []ModelDecl    `json:"models,omitempty"`
}

func strict(b []byte, out any, what string) error {
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err := dec.Decode(out); err != nil {
		return fmt.Errorf("%s: %w", what, err)
	}
	return nil
}

func (d *Decls) UnmarshalJSON(b []byte) error {
	type plain Decls
	var p plain
	if err := strict(b, &p, "contributes.routing"); err != nil {
		return err
	}
	*d = Decls(p)
	return nil
}

func (d *StrategyDecl) UnmarshalJSON(b []byte) error {
	type plain StrategyDecl
	var p plain
	if err := strict(b, &p, "a strategy"); err != nil {
		return err
	}
	*d = StrategyDecl(p)
	return nil
}

func (d *ModelDecl) UnmarshalJSON(b []byte) error {
	type plain ModelDecl
	var p plain
	if err := strict(b, &p, "a virtual model"); err != nil {
		return err
	}
	*d = ModelDecl(p)
	return nil
}

var (
	strategyID = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)
	modelName  = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,63}$`)
)

func ValidModelName(name string) bool { return modelName.MatchString(name) }

func (d Decls) Empty() bool { return len(d.Strategies) == 0 && len(d.Models) == 0 }

func Check(d Decls) error {
	if len(d.Strategies) > MaxStrategies {
		return fmt.Errorf("contributes.routing.strategies lists more than %d strategies", MaxStrategies)
	}
	if len(d.Models) > MaxModels {
		return fmt.Errorf("contributes.routing.models lists more than %d virtual models", MaxModels)
	}
	seen := map[string]bool{}
	for i, s := range d.Strategies {
		name := fmt.Sprintf("contributes.routing.strategies[%d]", i)
		if !strategyID.MatchString(s.ID) {
			return fmt.Errorf("%s: id must be 1 to 64 characters from a-z, 0-9, _ and -, starting with a letter or digit", name)
		}
		if seen[s.ID] {
			return fmt.Errorf("%s: the id %q is used twice", name, s.ID)
		}
		seen[s.ID] = true
		if err := checkText(name, s.Title, s.Summary, s.BudgetMS); err != nil {
			return err
		}
	}
	seen = map[string]bool{}
	for i, m := range d.Models {
		name := fmt.Sprintf("contributes.routing.models[%d]", i)
		if !modelName.MatchString(m.ID) {
			return fmt.Errorf("%s: id is the model's name: 1 to 64 characters from a-z, 0-9, ., _ and -, starting with a letter or digit", name)
		}
		if seen[m.ID] {
			return fmt.Errorf("%s: the model %q is declared twice", name, m.ID)
		}
		seen[m.ID] = true
		if err := checkText(name, m.Title, m.Summary, m.BudgetMS); err != nil {
			return err
		}
		for j, n := range m.Needs {
			if n != NeedsPrompt {
				return fmt.Errorf("%s: needs[%d]: %q is not something a virtual model can be sent (it can be sent: %s)", name, j, n, NeedsPrompt)
			}
			if slices.Index(m.Needs, n) != j {
				return fmt.Errorf("%s: needs lists %q twice", name, n)
			}
		}
		if m.Fallback != "" {
			if strings.TrimSpace(m.Fallback) != m.Fallback || strings.ContainsFunc(m.Fallback, unicode.IsControl) || utf8.RuneCountInString(m.Fallback) > 256 {
				return fmt.Errorf("%s: fallback must be a model's name", name)
			}
			if m.Fallback == m.ID {
				return fmt.Errorf("%s: fallback names the virtual model itself; it must name a real model", name)
			}
		}
	}
	return nil
}

func checkText(name, title, summary string, budget *int) error {
	for field, f := range map[string]struct {
		v   string
		max int
	}{"title": {title, maxTitle}, "summary": {summary, maxSummary}} {
		if f.v == "" || utf8.RuneCountInString(f.v) > f.max || strings.ContainsFunc(f.v, unicode.IsControl) {
			return fmt.Errorf("%s: %s must be one line of 1 to %d characters", name, field, f.max)
		}
	}
	if budget != nil && (*budget < 1 || *budget > MaxBudgetMS) {
		return fmt.Errorf("%s: budget_ms must be 1 to %d", name, MaxBudgetMS)
	}
	return nil
}

type Caller interface {
	Route(ctx context.Context, budget time.Duration, call protocol.RouteCall) (protocol.RouteResult, *hooks.Error)
}

type Package struct {
	ID       string
	Title    string
	caller   Caller
	all      []*Router
	now      func() time.Time
	Pool     func() (open, idle, waiting int)
	Previews func() bool
}

type Router struct {
	pkg      *Package
	kind     string
	id       string
	title    string
	summary  string
	needs    []string
	fallback string
	budget   time.Duration
	breaker  breaker.Breaker
	stats    counters
	lat      latencies
	lastMu   sync.Mutex
	last     string
}

type counters struct {
	calls, decided, fallbacks, timeouts, overloads, errors, skipped atomic.Int64
}

func New(pkg, title string, d Decls, c Caller) (*Package, error) {
	if err := Check(d); err != nil {
		return nil, err
	}
	p := &Package{ID: pkg, Title: title, caller: c, now: time.Now}
	budget := func(b *int) time.Duration {
		if b == nil {
			return DefaultBudgetMS * time.Millisecond
		}
		return time.Duration(*b) * time.Millisecond
	}
	for _, s := range d.Strategies {
		p.all = append(p.all, &Router{pkg: p, kind: protocol.RouterStrategy, id: s.ID, title: s.Title, summary: s.Summary, budget: budget(s.BudgetMS)})
	}
	for _, m := range d.Models {
		p.all = append(p.all, &Router{pkg: p, kind: protocol.RouterModel, id: m.ID, title: m.Title, summary: m.Summary,
			needs: slices.Clone(m.Needs), fallback: m.Fallback, budget: budget(m.BudgetMS)})
	}
	return p, nil
}

func (p *Package) name() string {
	if p.Title != "" {
		return p.Title
	}
	return p.ID
}

func (p *Package) Strategies() []*Router { return p.of(protocol.RouterStrategy) }

func (p *Package) Models() []*Router { return p.of(protocol.RouterModel) }

func (p *Package) of(kind string) []*Router {
	var out []*Router
	for _, r := range p.all {
		if r.kind == kind {
			out = append(out, r)
		}
	}
	return out
}

func (r *Router) ID() string            { return r.id }
func (r *Router) Title() string         { return r.title }
func (r *Router) Summary() string       { return r.summary }
func (r *Router) Package() string       { return r.pkg.ID }
func (r *Router) PackageTitle() string  { return r.pkg.name() }
func (r *Router) FallbackModel() string { return r.fallback }
func (r *Router) NeedsPrompt() bool     { return slices.Contains(r.needs, NeedsPrompt) }

func (r *Router) Name() string { return r.pkg.ID + "/" + r.id }

func (r *Router) call(ctx context.Context, call protocol.RouteCall) (protocol.RouteResult, error) {
	p := r.pkg
	if until, open := r.breaker.Open(p.now()); open {
		r.stats.skipped.Add(1)
		return protocol.RouteResult{}, paused{fmt.Errorf("it failed repeatedly, so core stopped asking it for %v", until.Sub(p.now()).Round(time.Second))}
	}
	call.Router, call.Kind = r.id, r.kind
	r.stats.calls.Add(1)
	start := time.Now()
	res, err := p.caller.Route(ctx, r.budget, call)
	if err != nil {
		switch {
		case err.Kind == hooks.Overloaded:
			r.stats.overloads.Add(1)
			r.breaker.Abandon()
		case ctx.Err() != nil:
			r.breaker.Abandon()
		case err.Kind == hooks.TimedOut:
			r.lat.add(time.Since(start))
			r.stats.timeouts.Add(1)
			r.breaker.Fail(p.now())
		default:
			r.stats.errors.Add(1)
			r.breaker.Fail(p.now())
		}
		return res, err
	}
	took := time.Since(start)
	r.lat.add(took)
	if res.Error != "" {
		if took >= r.budget {
			r.stats.timeouts.Add(1)
		} else {
			r.stats.errors.Add(1)
		}
		r.breaker.Fail(p.now())
		return res, errors.New(clip(res.Error))
	}
	return res, nil
}

type paused struct{ error }

func (r *Router) noteFailure(err error) {
	if !errors.As(err, new(paused)) {
		r.note(err.Error())
	}
}

func (r *Router) fail(why string) {
	r.stats.errors.Add(1)
	r.breaker.Fail(r.pkg.now())
	r.note(why)
}

func (r *Router) note(why string) {
	why = clip(why)
	r.lastMu.Lock()
	r.last = why
	r.lastMu.Unlock()
}

func clip(s string) string {
	const max = 300
	n := 0
	for i := range s {
		if n == max {
			return s[:i] + "…"
		}
		n++
	}
	return s
}

func (r *Router) Order(ctx context.Context, req protocol.RouteStrategyRequest) ([]string, time.Duration, error) {
	req.Request = hooks.Meta(ctx)
	res, err := r.call(ctx, protocol.RouteCall{Strategy: &req})
	if err != nil {
		r.noteFailure(err)
		return nil, 0, err
	}
	order, why := orderOf(req, res)
	if why != "" {
		r.fail(why)
		return nil, 0, errors.New(why)
	}
	r.breaker.Succeed()
	r.stats.decided.Add(1)
	valid := time.Duration(min(max(res.ValidMS, 0), protocol.MaxRouteValidMS)) * time.Millisecond
	return order, valid, nil
}

func orderOf(req protocol.RouteStrategyRequest, res protocol.RouteResult) ([]string, string) {
	if len(res.Targets) > 0 || len(res.State) > 0 {
		return nil, "a strategy answers with an order, and it answered with targets or state"
	}
	known := map[string]bool{}
	for _, c := range req.Candidates {
		known[c.ID] = true
	}
	var order []string
	for _, id := range res.Order {
		if known[id] && !slices.Contains(order, id) {
			order = append(order, id)
		}
	}
	if len(order) == 0 {
		return nil, "its order named none of the accounts it was given"
	}
	return order, ""
}

var errNoPreview = errors.New("its program does not answer previews")

func (r *Router) Previews() bool { return r.pkg.Previews != nil && r.pkg.Previews() }

func (r *Router) preview(ctx context.Context, call protocol.RouteCall) (protocol.RouteResult, error) {
	p := r.pkg
	if !r.Previews() {
		return protocol.RouteResult{}, errNoPreview
	}
	if r.breaker.IsOpen(p.now()) {
		return protocol.RouteResult{}, errors.New("it failed repeatedly, so core does not ask it now")
	}
	call.Router, call.Kind, call.Preview = r.id, r.kind, true
	res, err := p.caller.Route(ctx, r.budget, call)
	if err != nil {
		return res, err
	}
	if res.Error != "" {
		return res, errors.New(clip(res.Error))
	}
	return res, nil
}

func (r *Router) PreviewOrder(ctx context.Context, req protocol.RouteStrategyRequest) ([]string, error) {
	req.Request = protocol.HookRequest{}
	res, err := r.preview(ctx, protocol.RouteCall{Strategy: &req})
	if err != nil {
		return nil, err
	}
	order, why := orderOf(req, res)
	if why != "" {
		return nil, errors.New(why)
	}
	return order, nil
}

func (r *Router) PreviewTargets(ctx context.Context, req protocol.RouteModelRequest) ([]string, error) {
	req.Request, req.Prompt = protocol.HookRequest{}, ""
	res, err := r.preview(ctx, protocol.RouteCall{Model: &req})
	if err != nil {
		return nil, err
	}
	if why := targetsWrong(res); why != "" {
		return nil, errors.New(why)
	}
	return res.Targets, nil
}

func (r *Router) Targets(ctx context.Context, req protocol.RouteModelRequest) ([]string, json.RawMessage, error) {
	req.Request = hooks.Meta(ctx)
	res, err := r.call(ctx, protocol.RouteCall{Model: &req})
	if err != nil {
		r.noteFailure(err)
		return nil, nil, err
	}
	if why := targetsWrong(res); why != "" {
		r.fail(why)
		return nil, nil, errors.New(why)
	}
	return res.Targets, res.State, nil
}

func targetsWrong(res protocol.RouteResult) string {
	var why string
	switch {
	case len(res.Order) > 0 || res.ValidMS != 0:
		why = "a virtual model answers with targets, and it answered with an order"
	case len(res.Targets) == 0:
		why = "it named no model to send the request to"
	case len(res.Targets) > protocol.MaxRouteTargets:
		why = fmt.Sprintf("it named %d models; at most %d", len(res.Targets), protocol.MaxRouteTargets)
	case len(res.State) > protocol.MaxRouteState:
		why = fmt.Sprintf("its state is %d bytes; at most %d", len(res.State), protocol.MaxRouteState)
	case len(res.State) > 0 && !json.Valid(res.State):
		why = "its state is not JSON"
	}
	for _, t := range res.Targets {
		if why == "" && len(t) > protocol.MaxRouteName {
			why = fmt.Sprintf("it named a model of %d bytes; a name has at most %d", len(t), protocol.MaxRouteName)
		}
		if why == "" && (t == "" || strings.TrimSpace(t) != t || strings.ContainsFunc(t, unicode.IsControl)) {
			why = fmt.Sprintf("it named %q, which is not a model's name", t)
		}
	}
	return why
}

func (r *Router) Accepted() {
	r.breaker.Succeed()
	r.stats.decided.Add(1)
}

func (r *Router) Fallback(why string) {
	r.stats.fallbacks.Add(1)
	if why != "" {
		r.note(why)
	}
}

func (r *Router) Rejected(why string) { r.fail(why) }

type latencies struct {
	mu   sync.Mutex
	ring [256]time.Duration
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

type RouterStatus struct {
	Router        string  `json:"router"`
	Kind          string  `json:"kind"`
	Title         string  `json:"title"`
	BudgetMS      int64   `json:"budget_ms"`
	Fallback      string  `json:"fallback,omitempty"`
	ReadsPrompt   bool    `json:"reads_prompt,omitempty"`
	InUse         bool    `json:"in_use"`
	Shadowed      string  `json:"shadowed,omitempty"`
	Calls         int64   `json:"calls"`
	Decided       int64   `json:"decided"`
	Fallbacks     int64   `json:"fallbacks"`
	Timeouts      int64   `json:"timeouts"`
	Overloads     int64   `json:"overloads"`
	Errors        int64   `json:"errors"`
	Skipped       int64   `json:"skipped"`
	P50MS         float64 `json:"p50_ms"`
	P99MS         float64 `json:"p99_ms"`
	Breaker       string  `json:"breaker"`
	BreakerOpened int64   `json:"breaker_opened"`
	LastError     string  `json:"last_error,omitempty"`
}

type PackageStatus struct {
	Package     string         `json:"package"`
	Connections int            `json:"connections"`
	Idle        int            `json:"idle"`
	Waiting     int            `json:"waiting"`
	Routers     []RouterStatus `json:"routers"`
}

func (p *Package) Status(inUse func(*Router) (bool, string)) PackageStatus {
	st := PackageStatus{Package: p.ID, Routers: []RouterStatus{}}
	if p.Pool != nil {
		st.Connections, st.Idle, st.Waiting = p.Pool()
	}
	for _, r := range p.all {
		p50, p99 := r.lat.percentiles()
		r.lastMu.Lock()
		last := r.last
		r.lastMu.Unlock()
		rs := RouterStatus{Router: r.id, Kind: r.kind, Title: r.title, BudgetMS: r.budget.Milliseconds(), Fallback: r.fallback,
			ReadsPrompt: r.NeedsPrompt(), Calls: r.stats.calls.Load(), Decided: r.stats.decided.Load(), Fallbacks: r.stats.fallbacks.Load(),
			Timeouts: r.stats.timeouts.Load(), Overloads: r.stats.overloads.Load(), Errors: r.stats.errors.Load(), Skipped: r.stats.skipped.Load(),
			P50MS: ms(p50), P99MS: ms(p99), Breaker: hooks.BreakerClosed, BreakerOpened: r.breaker.Opened(), LastError: last}
		if r.breaker.IsOpen(p.now()) {
			rs.Breaker = hooks.BreakerOpen
		}
		if inUse != nil {
			rs.InUse, rs.Shadowed = inUse(r)
		}
		st.Routers = append(st.Routers, rs)
	}
	return st
}

func ms(d time.Duration) float64 { return float64(d.Microseconds()) / 1000 }
