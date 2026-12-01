package contrib

import (
	"context"
	"net/http"

	"github.com/stdotwork/pluxy/next/llm"
)

type Entry string

const (
	EntryGenerate  Entry = "generate"
	EntryCount     Entry = "count"
	EntryEndpoint  Entry = "endpoint"
	EntryWebSocket Entry = "websocket"
)

type Body struct {
	Entry  Entry
	Format string
	HTTP   *http.Request
	Bytes  []byte
}

type Request struct {
	Entry  Entry
	Format string
	HTTP   *http.Request
	LLM    *llm.Request
}

type Attempt struct {
	Account   string
	Public    string
	Extension string
	Model     string
	LLM       *llm.Request
	Headers   map[string]string
}

type Reply struct {
	Entry Entry
	HTTP  *http.Request
	Model string
}

type BodyStep interface {
	Body(ctx context.Context, b *Body) *llm.Error
}

type RequestStep interface {
	Request(ctx context.Context, r *Request) *llm.Error
}

type AttemptStep interface {
	Attempt(ctx context.Context, a *Attempt) *llm.Error
}

type ReplyStep interface {
	Reply(ctx context.Context, r *Reply) func(llm.Event)
}

type Edit func(ev llm.Event, emit func(llm.Event))

type ReplyEditStep interface {
	ReplyEdit(ctx context.Context, r *Reply) Edit
}

type Steps struct {
	Body      []BodyStep
	Request   []RequestStep
	Attempt   []AttemptStep
	ReplyEdit []ReplyEditStep
	Reply     []ReplyStep
}

func (s *Steps) Add(o Steps) {
	s.Body = append(s.Body, o.Body...)
	s.Request = append(s.Request, o.Request...)
	s.Attempt = append(s.Attempt, o.Attempt...)
	s.ReplyEdit = append(s.ReplyEdit, o.ReplyEdit...)
	s.Reply = append(s.Reply, o.Reply...)
}

type Registry struct {
	steps Steps
}

func New(s Steps) *Registry {
	if len(s.Body)+len(s.Request)+len(s.Attempt)+len(s.ReplyEdit)+len(s.Reply) == 0 {
		return nil
	}
	return &Registry{steps: s}
}

func (r *Registry) Body(ctx context.Context, b *Body) *llm.Error {
	for _, s := range r.steps.Body {
		if e := s.Body(ctx, b); e != nil {
			return e
		}
	}
	return nil
}

func (r *Registry) Request(ctx context.Context, req *Request) *llm.Error {
	for _, s := range r.steps.Request {
		if e := s.Request(ctx, req); e != nil {
			return e
		}
	}
	return nil
}

func (r *Registry) Attempt(ctx context.Context, a *Attempt) *llm.Error {
	for _, s := range r.steps.Attempt {
		if e := s.Attempt(ctx, a); e != nil {
			return e
		}
	}
	return nil
}

func (r *Registry) ReplyEdit(ctx context.Context, rep *Reply) Edit {
	var edit Edit
	for i := len(r.steps.ReplyEdit) - 1; i >= 0; i-- {
		e := r.steps.ReplyEdit[i].ReplyEdit(ctx, rep)
		if e == nil {
			continue
		}
		if edit == nil {
			edit = e
			continue
		}
		next := edit
		edit = func(ev llm.Event, emit func(llm.Event)) {
			e(ev, func(out llm.Event) { next(out, emit) })
		}
	}
	return edit
}

func (r *Registry) Reply(ctx context.Context, rep *Reply) func(llm.Event) {
	var taps []func(llm.Event)
	for _, s := range r.steps.Reply {
		if t := s.Reply(ctx, rep); t != nil {
			taps = append(taps, t)
		}
	}
	switch len(taps) {
	case 0:
		return nil
	case 1:
		return taps[0]
	}
	return func(ev llm.Event) {
		for _, t := range taps {
			t(ev)
		}
	}
}

type Info struct {
	ID     string
	Entry  Entry
	Format string
	Model  string
	Stream bool
	Size   int
	Header http.Header
}

type infoKey struct{}

func WithInfo(ctx context.Context, in *Info) context.Context {
	return context.WithValue(ctx, infoKey{}, in)
}

func InfoOf(ctx context.Context) *Info {
	in, _ := ctx.Value(infoKey{}).(*Info)
	return in
}
