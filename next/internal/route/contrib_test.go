package route

import (
	"context"
	"maps"
	"testing"

	"github.com/stdotwork/pluxy/next/internal/contrib"
	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
)

type skipAccount struct {
	account string
	seen    []contrib.Attempt
}

func (s *skipAccount) Attempt(_ context.Context, a *contrib.Attempt) *llm.Error {
	s.seen = append(s.seen, *a)
	if a.Account == s.account {
		return &llm.Error{Code: llm.CodePermission, Message: "acme/gate skips this account"}
	}
	return nil
}

func TestAnAttemptRefusalMovesOnWithoutBlamingTheAccount(t *testing.T) {
	var served []string
	attempt := func(_ context.Context, _ string, a protocol.Account, _ llm.Request) Stream {
		served = append(served, a.ID)
		return &fakeStream{events: ok()}
	}
	models := []ModelEntry{{Name: "m"}}
	r, err := New(Config{}, []Account{{ID: "first", Priority: 2, Models: models}, {ID: "second", Priority: 1, Models: models}}, attempt, nil)
	if err != nil {
		t.Fatal(err)
	}
	gate := &skipAccount{account: "first"}
	r.UseContributions(contrib.New(contrib.Steps{Attempt: []contrib.AttemptStep{gate}}))
	run := func() llm.Event {
		s := r.Generate(context.Background(), Request{LLM: llm.Request{Model: "m"}})
		defer s.Close()
		ev := s.Next()
		for !ev.Terminal() {
			ev = s.Next()
		}
		return ev
	}
	if ev := run(); ev.Type == llm.EventError || len(served) != 1 || served[0] != "second" {
		t.Fatalf("with first skipped: served %v, last event %+v", served, ev)
	}
	if len(gate.seen) != 2 || gate.seen[0].Account != "first" || gate.seen[0].Model != "m" || gate.seen[0].LLM == nil {
		t.Fatalf("attempt phase saw %+v", gate.seen)
	}
	gate.account = ""
	if run(); served[len(served)-1] != "first" {
		t.Fatalf("after the skip, the higher-priority account was not used again: served %v", served)
	}
}

func TestEveryAccountSkippedEndsWithTheRefusal(t *testing.T) {
	attempt := func(context.Context, string, protocol.Account, llm.Request) Stream {
		t.Error("a skipped account was called")
		return &fakeStream{events: ok()}
	}
	r, err := New(Config{}, []Account{{ID: "only", Models: []ModelEntry{{Name: "m"}}}}, attempt, nil)
	if err != nil {
		t.Fatal(err)
	}
	r.UseContributions(contrib.New(contrib.Steps{Attempt: []contrib.AttemptStep{&skipAccount{account: "only"}}}))
	s := r.Generate(context.Background(), Request{LLM: llm.Request{Model: "m"}})
	defer s.Close()
	if ev := s.Next(); ev.Type != llm.EventError {
		t.Fatalf("event %+v, want an error", ev)
	}
}

func TestASkippedAccountDoesNotSpendTheRequestsBudgets(t *testing.T) {
	for _, cfg := range []Config{{MaxAccounts: 1}, {MaxAttempts: 1}} {
		var served []string
		attempt := func(_ context.Context, _ string, a protocol.Account, _ llm.Request) Stream {
			served = append(served, a.ID)
			return &fakeStream{events: ok()}
		}
		models := []ModelEntry{{Name: "m"}}
		r, err := New(cfg, []Account{{ID: "first", Priority: 2, Models: models}, {ID: "second", Priority: 1, Models: models}}, attempt, nil)
		if err != nil {
			t.Fatal(err)
		}
		r.UseContributions(contrib.New(contrib.Steps{Attempt: []contrib.AttemptStep{&skipAccount{account: "first"}}}))
		s := r.Generate(context.Background(), Request{LLM: llm.Request{Model: "m"}})
		ev := s.Next()
		for !ev.Terminal() {
			ev = s.Next()
		}
		s.Close()
		if ev.Type == llm.EventError || len(served) != 1 || served[0] != "second" {
			t.Errorf("config %+v: served %v, last event %+v", cfg, served, ev)
		}
	}
}

type headerStep struct {
	edit func(h map[string]string) map[string]string
	seen []map[string]string
}

func (s *headerStep) Attempt(_ context.Context, a *contrib.Attempt) *llm.Error {
	s.seen = append(s.seen, maps.Clone(a.Headers))
	a.Headers = s.edit(a.Headers)
	return nil
}

func runHeaders(t *testing.T, accountHeaders map[string]string, step *headerStep) []map[string]string {
	t.Helper()
	var reached []map[string]string
	attempt := func(_ context.Context, _ string, a protocol.Account, _ llm.Request) Stream {
		reached = append(reached, maps.Clone(a.Headers))
		return &fakeStream{events: ok()}
	}
	r, err := New(Config{}, []Account{{ID: "only", Headers: accountHeaders, Models: []ModelEntry{{Name: "m"}}}}, attempt, nil)
	if err != nil {
		t.Fatal(err)
	}
	r.UseContributions(contrib.New(contrib.Steps{Attempt: []contrib.AttemptStep{step}}))
	for range 2 {
		s := r.Generate(context.Background(), Request{LLM: llm.Request{Model: "m"}})
		ev := s.Next()
		for !ev.Terminal() {
			ev = s.Next()
		}
		s.Close()
		if ev.Type == llm.EventError {
			t.Fatalf("the request failed: %+v", ev.Error)
		}
	}
	return reached
}

func TestAttemptHeadersReachTheAccountCall(t *testing.T) {
	step := &headerStep{edit: func(h map[string]string) map[string]string {
		h["X-Team"] = "blue"
		h["X-Trace"] = ""
		return h
	}}
	reached := runHeaders(t, map[string]string{"X-Trace": "abc", "X-Keep": "1"}, step)
	want := map[string]string{"X-Team": "blue", "X-Trace": "", "X-Keep": "1"}
	if len(reached) != 2 || !maps.Equal(reached[0], want) || !maps.Equal(reached[1], want) {
		t.Fatalf("the account call carried %v, want %v each time", reached, want)
	}
}

func TestAttemptStepSeesTheAccountHeadersAndNeverMutatesThem(t *testing.T) {
	original := map[string]string{"X-Trace": "abc", "X-Keep": "1"}
	step := &headerStep{edit: func(h map[string]string) map[string]string {
		delete(h, "X-Keep")
		h["X-Trace"] = "changed"
		h["X-New"] = "2"
		return h
	}}
	reached := runHeaders(t, original, step)
	if want := (map[string]string{"X-Trace": "abc", "X-Keep": "1"}); !maps.Equal(original, want) {
		t.Fatalf("the account's own headers became %v, want %v", original, want)
	}
	for i, seen := range step.seen {
		if want := (map[string]string{"X-Trace": "abc", "X-Keep": "1"}); !maps.Equal(seen, want) {
			t.Fatalf("attempt %d: the step saw %v, want the account's headers %v", i, seen, want)
		}
	}
	if len(reached) != 2 || !maps.Equal(reached[0], reached[1]) || reached[0]["X-New"] != "2" || reached[0]["X-Trace"] != "changed" {
		t.Fatalf("the account call carried %v", reached)
	}
}

func TestAttemptStepCanAddHeadersToAnAccountWithNone(t *testing.T) {
	step := &headerStep{edit: func(h map[string]string) map[string]string {
		if h == nil {
			h = map[string]string{}
		}
		h["X-Team"] = "blue"
		return h
	}}
	reached := runHeaders(t, nil, step)
	if len(reached) != 2 || !maps.Equal(reached[0], map[string]string{"X-Team": "blue"}) {
		t.Fatalf("the account call carried %v", reached)
	}
}

func TestAnAccountCallKeepsItsHeadersWhenNoStepChangesThem(t *testing.T) {
	step := &headerStep{edit: func(h map[string]string) map[string]string { return h }}
	reached := runHeaders(t, map[string]string{"X-Keep": "1"}, step)
	if len(reached) != 2 || !maps.Equal(reached[0], map[string]string{"X-Keep": "1"}) {
		t.Fatalf("the account call carried %v", reached)
	}
}
