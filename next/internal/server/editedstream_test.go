package server

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/stdotwork/pluxy/next/internal/contrib"
	"github.com/stdotwork/pluxy/next/internal/route"
	"github.com/stdotwork/pluxy/next/internal/rules"
	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
)

type editsOnly struct{ edit contrib.Edit }

func (s editsOnly) ReplyEdit(context.Context, *contrib.Reply) contrib.Edit { return s.edit }

type tapLog struct {
	mu    sync.Mutex
	texts []string
}

func (l *tapLog) Reply(context.Context, *contrib.Reply) func(llm.Event) {
	return func(ev llm.Event) {
		l.mu.Lock()
		defer l.mu.Unlock()
		if ev.Type == llm.EventTextDelta {
			l.texts = append(l.texts, ev.Delta)
		}
	}
}

type listStream struct {
	evs    []llm.Event
	closed bool
}

func (s *listStream) Next() llm.Event {
	ev := s.evs[0]
	if len(s.evs) > 1 {
		s.evs = s.evs[1:]
	}
	return ev
}

func (s *listStream) Close() { s.closed = true }

func delta(s string) llm.Event { return llm.Event{Type: llm.EventTextDelta, Delta: s} }

func finish() llm.Event {
	return llm.Event{Type: llm.EventFinish, Finish: &llm.Finish{Reason: llm.FinishStop}}
}

func failure(msg string) llm.Event {
	return llm.Event{Type: llm.EventError, Error: &llm.Error{Code: llm.CodeInternal, Message: msg}}
}

func drain(s Stream) []llm.Event {
	var out []llm.Event
	for {
		ev := s.Next()
		out = append(out, ev)
		if ev.Terminal() {
			return out
		}
	}
}

func describe(evs []llm.Event) []string {
	var out []string
	for _, ev := range evs {
		switch {
		case ev.Type == llm.EventTextDelta:
			out = append(out, "text:"+ev.Delta)
		case ev.Error != nil:
			out = append(out, ev.Type+":"+ev.Error.Message)
		default:
			out = append(out, ev.Type)
		}
	}
	return out
}

func TestEditedStreamReturnsTheEditedEventsInOrder(t *testing.T) {
	edit := func(ev llm.Event, emit func(llm.Event)) {
		switch ev.Delta {
		case "drop":
		case "split":
			emit(delta("split-1"))
			emit(delta("split-2"))
		default:
			emit(ev)
		}
	}
	src := &listStream{evs: []llm.Event{delta("a"), delta("drop"), delta("split"), delta("b"), finish()}}
	got := describe(drain(&editedStream{Stream: src, edit: edit}))
	want := []string{"text:a", "text:split-1", "text:split-2", "text:b", llm.EventFinish}
	if !slices.Equal(got, want) {
		t.Fatalf("events = %v, want %v", got, want)
	}
}

func TestEditedStreamReturnsTheTerminalEventAndNothingAfterIt(t *testing.T) {
	for _, tc := range []struct {
		name string
		last llm.Event
	}{
		{"finish", finish()},
		{"error", failure("upstream failed")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			edit := func(ev llm.Event, emit func(llm.Event)) {
				emit(ev)
				if ev.Terminal() {
					emit(delta("after-the-end"))
				}
			}
			src := &listStream{evs: []llm.Event{delta("a"), tc.last}}
			s := &editedStream{Stream: src, edit: edit}
			got := describe(drain(s))
			if want := describe([]llm.Event{delta("a"), tc.last}); !slices.Equal(got, want) {
				t.Fatalf("events = %v, want %v", got, want)
			}
			if next := s.Next(); next.Type == llm.EventTextDelta || next.Delta == "after-the-end" {
				t.Fatalf("an event after the terminal one came out: %+v", next)
			}
		})
	}
}

func TestEditedStreamEmitsWhatAnEditHeldBackBeforeTheTerminalEvent(t *testing.T) {
	var held string
	edit := func(ev llm.Event, emit func(llm.Event)) {
		if ev.Type == llm.EventTextDelta {
			held += ev.Delta
			return
		}
		if held != "" {
			emit(delta(strings.ToUpper(held)))
			held = ""
		}
		emit(ev)
	}
	for _, last := range []llm.Event{finish(), failure("boom")} {
		held = ""
		src := &listStream{evs: []llm.Event{delta("ab"), delta("cd"), last}}
		got := describe(drain(&editedStream{Stream: src, edit: edit}))
		want := []string{"text:ABCD", describe([]llm.Event{last})[0]}
		if !slices.Equal(got, want) {
			t.Fatalf("events = %v, want %v", got, want)
		}
	}
}

func TestEditedStreamPassesATerminalEventTheEditSwallowed(t *testing.T) {
	src := &listStream{evs: []llm.Event{delta("a"), finish()}}
	s := &editedStream{Stream: src, edit: func(llm.Event, func(llm.Event)) {}}
	got := describe(drain(s))
	if want := []string{llm.EventFinish}; !slices.Equal(got, want) {
		t.Fatalf("events = %v, want %v", got, want)
	}
}

func TestEditedStreamCloseClosesTheUpstreamStream(t *testing.T) {
	src := &listStream{evs: []llm.Event{finish()}}
	(&editedStream{Stream: src, edit: func(ev llm.Event, emit func(llm.Event)) { emit(ev) }}).Close()
	if !src.closed {
		t.Fatal("the upstream stream was not closed")
	}
}

func TestReplyPhaseRunsEditsBeforeTaps(t *testing.T) {
	log := &tapLog{}
	rewrite := editsOnly{func(ev llm.Event, emit func(llm.Event)) {
		if ev.Type == llm.EventTextDelta {
			ev.Delta = strings.ReplaceAll(ev.Delta, planted, "[removed]")
		}
		emit(ev)
	}}
	g := &Generation{Contributions: contrib.New(contrib.Steps{
		Reply:     []contrib.ReplyStep{log},
		ReplyEdit: []contrib.ReplyEditStep{rewrite},
	})}
	src := &listStream{evs: []llm.Event{delta("key " + planted), finish()}}
	out := drain(g.replyPhase(context.Background(), nil, contrib.EntryGenerate, "m", src))
	if got := describe(out); !slices.Equal(got, []string{"text:key [removed]", llm.EventFinish}) {
		t.Fatalf("client events = %v", got)
	}
	if want := []string{"key [removed]"}; !slices.Equal(log.texts, want) {
		t.Fatalf("the tap saw %v, want the edited text %v", log.texts, want)
	}
}

func TestReplyPhaseWithoutEditsOrTapsReturnsTheStreamItself(t *testing.T) {
	src := &listStream{evs: []llm.Event{finish()}}
	g := &Generation{Contributions: contrib.New(contrib.Steps{Body: []contrib.BodyStep{&editStep{}}})}
	if got := g.replyPhase(context.Background(), nil, contrib.EntryGenerate, "m", src); got != Stream(src) {
		t.Fatalf("reply phase wrapped the stream: %T", got)
	}
}

func TestReplyPhaseWithTapsOnlyPassesEventsUnchanged(t *testing.T) {
	log := &tapLog{}
	g := &Generation{Contributions: contrib.New(contrib.Steps{Reply: []contrib.ReplyStep{log}})}
	src := &listStream{evs: []llm.Event{delta("a"), delta("b"), finish()}}
	got := describe(drain(g.replyPhase(context.Background(), nil, contrib.EntryGenerate, "m", src)))
	if want := []string{"text:a", "text:b", llm.EventFinish}; !slices.Equal(got, want) {
		t.Fatalf("events = %v, want %v", got, want)
	}
	if !slices.Equal(log.texts, []string{"a", "b"}) {
		t.Fatalf("the tap saw %v", log.texts)
	}
}

func stepsHandler(t *testing.T, steps contrib.Steps, reply func(llm.Request) []llm.Event) http.Handler {
	t.Helper()
	generate := func(_ context.Context, _ string, _ protocol.Account, req llm.Request) route.Stream {
		return &events{evs: reply(req)}
	}
	router, err := route.New(route.Config{}, []route.Account{{ID: "a"}}, generate, nil)
	if err != nil {
		t.Fatal(err)
	}
	cfg := &Config{ClientKeys: []string{"k"}}
	if err := cfg.CORS.prepare(); err != nil {
		t.Fatal(err)
	}
	g := &Generation{Config: cfg, Router: router, Attempt: generate, Contributions: contrib.New(steps)}
	return NewHandler(fixedSource{g}, nil)
}

func compiledRules(t *testing.T, decls ...rules.Decl) *rules.Set {
	t.Helper()
	set, err := rules.Compile("acme/guard", "Guard", decls, nil)
	if err != nil {
		t.Fatal(err)
	}
	return set
}

func replacement(s string) *string { return &s }

func TestARuleSetEditsTheReplyTheClientGetsBeforeTheTapSeesIt(t *testing.T) {
	set := compiledRules(t, rules.Decl{ID: "mask", Phase: rules.PhaseReply, Match: "sk-planted-[0-9]{10}", Replace: replacement("[removed]"), OnError: rules.OnErrorPass})
	log := &tapLog{}
	steps := set.Steps()
	steps.Reply = []contrib.ReplyStep{log}
	h := stepsHandler(t, steps, func(llm.Request) []llm.Event {
		return []llm.Event{
			{Type: llm.EventResponseStart, Response: &llm.ResponseInfo{ID: "r1", Model: "m"}},
			{Type: llm.EventItemStart, Index: 0, Item: &llm.ItemStart{Kind: llm.ItemMessage}},
			{Type: llm.EventTextDelta, Index: 0, Delta: "your key is " + planted + " ok"},
			{Type: llm.EventItemEnd, Index: 0},
			finish(),
		}
	})
	w := postEndpoint(h, "/v1/chat/completions", chatBody, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("status %d: %s", w.Code, w.Body)
	}
	if body := w.Body.String(); strings.Contains(body, planted) || !strings.Contains(body, "[removed]") {
		t.Fatalf("the client's reply was not edited: %s", body)
	}
	log.mu.Lock()
	defer log.mu.Unlock()
	joined := strings.Join(log.texts, "")
	if strings.Contains(joined, planted) || !strings.Contains(joined, "[removed]") {
		t.Fatalf("the tap saw %q, want the edited text", joined)
	}
}

func TestARefusalNamingAPackageAnswersWithTheRefusedByHeader(t *testing.T) {
	set := compiledRules(t, rules.Decl{ID: "block", Phase: rules.PhaseRequest, Match: "sk-planted-[0-9]{10}", Refuse: "do not send keys", OnError: rules.OnErrorPass})
	h := stepsHandler(t, set.Steps(), hello)
	w := postEndpoint(h, "/v1/chat/completions", `{"model":"m","messages":[{"role":"user","content":"key `+planted+`"}]}`, nil)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("status %d: %s", w.Code, w.Body)
	}
	if got := w.Header().Get("X-Pluxy-Refused-By"); got != "acme/guard" {
		t.Fatalf("X-Pluxy-Refused-By = %q, want acme/guard (headers %v)", got, w.Header())
	}
	if !strings.Contains(w.Body.String(), "do not send keys") {
		t.Fatalf("body %s", w.Body)
	}
}

func TestARefusalWithoutRefusedByHasNoRefusedByHeader(t *testing.T) {
	step := &editStep{refuse: &llm.Error{Code: llm.CodePermission, Status: http.StatusForbidden, Message: "refused by someone"}}
	h, _, _ := contributionsHandler(t, step)
	w := postEndpoint(h, "/v1/chat/completions", chatBody, nil)
	if w.Code != http.StatusForbidden {
		t.Fatalf("status %d: %s", w.Code, w.Body)
	}
	if _, ok := w.Header()["X-Pluxy-Refused-By"]; ok {
		t.Fatalf("X-Pluxy-Refused-By is set to %q", w.Header().Get("X-Pluxy-Refused-By"))
	}
}

func TestAnErrorNamingAPackageFromTheRequestPhaseAnswersWithTheRefusedByHeader(t *testing.T) {
	step := &editStep{gate: &llm.Error{Code: llm.CodePermission, Status: http.StatusForbidden, Message: "no", RefusedBy: "acme/gate"}}
	h, _, _ := contributionsHandler(t, step)
	w := postEndpoint(h, "/v1/chat/completions", chatBody, nil)
	if w.Code != http.StatusForbidden || w.Header().Get("X-Pluxy-Refused-By") != "acme/gate" {
		t.Fatalf("status %d, X-Pluxy-Refused-By %q", w.Code, w.Header().Get("X-Pluxy-Refused-By"))
	}
}

func TestTheRequestLogKeepsNoBodyOfARequestAPackageRefused(t *testing.T) {
	step := &editStep{refuse: &llm.Error{Code: llm.CodeInvalidRequest, Status: http.StatusBadRequest, Message: "no", RefusedBy: "acme/guard"}}
	h, _, logs := contributionsHandler(t, step)
	w := postEndpoint(h, "/v1/chat/completions", `{"model":"m","messages":[{"role":"user","content":"the words-only-in-this-body"}]}`, nil)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("status %d: %s", w.Code, w.Body)
	}
	if text := loggedText(t, logs); strings.Contains(text, "words-only-in-this-body") {
		t.Fatalf("the request log holds the refused body:\n%s", text)
	}
}

func TestAnEndpointRequestRunsThroughTheRequestGate(t *testing.T) {
	step := &editStep{gate: &llm.Error{Code: llm.CodePermission, Status: http.StatusForbidden, Message: "no", RefusedBy: "acme/gate"}}
	h, seen, _ := contributionsHandler(t, step)
	w := postEndpoint(h, "/v1/responses/compact", `{"model":"m","input":"hello"}`, nil)
	if w.Code != http.StatusForbidden || w.Header().Get("X-Pluxy-Refused-By") != "acme/gate" {
		t.Fatalf("status %d, X-Pluxy-Refused-By %q: %s", w.Code, w.Header().Get("X-Pluxy-Refused-By"), w.Body)
	}
	if n := len(step.parsed); n != 1 || step.parsed[0].Entry != contrib.EntryEndpoint {
		t.Fatalf("the request phase ran %d times (%+v), want once at the endpoint entry", n, step.parsed)
	}
	seen.mu.Lock()
	defer seen.mu.Unlock()
	if len(seen.reqs) != 0 {
		t.Fatalf("the endpoint call was made %d times after the gate refused", len(seen.reqs))
	}
}
