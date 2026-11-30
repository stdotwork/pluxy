package route

import (
	"context"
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
