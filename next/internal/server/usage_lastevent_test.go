package server

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/internal/route"
	"github.com/stdotwork/pluxy/next/internal/usage"
	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
)

type clientGoneAfter struct {
	*httptest.ResponseRecorder
	last string
}

func (w clientGoneAfter) FlushError() error {
	if strings.Contains(w.Body.String(), w.last) {
		return errors.New("client went away")
	}
	return nil
}

func (w clientGoneAfter) Flush() { _ = w.FlushError() }

func TestStreamTheClientLeavesAfterItsLastEventIsRecordedWithItsTokens(t *testing.T) {
	attempt := func(context.Context, string, protocol.Account, llm.Request) route.Stream {
		return &events{evs: []llm.Event{
			{Type: llm.EventResponseStart, Response: &llm.ResponseInfo{ID: "r1", Model: "m"}},
			{Type: llm.EventItemStart, Index: 0, Item: &llm.ItemStart{Kind: llm.ItemMessage}},
			{Type: llm.EventTextDelta, Index: 0, Delta: "hi"},
			{Type: llm.EventItemEnd, Index: 0},
			{Type: llm.EventFinish, Finish: &llm.Finish{Reason: llm.FinishStop}, Usage: &llm.Usage{InputTokens: i64(7), OutputTokens: i64(5)}},
		}}
	}
	router, err := route.New(route.Config{}, []route.Account{{ID: "a", Extension: "ext"}}, attempt, nil)
	if err != nil {
		t.Fatal(err)
	}
	store, err := usage.Open(usage.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	g := &Generation{Config: &Config{ClientKeys: []string{"k"}}, Router: router, Attempt: attempt, Usage: store}
	r := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(`{"model":"m","stream":true,"messages":[{"role":"user","content":"hi"}]}`))
	r.Header.Set("Authorization", "Bearer k")
	w := clientGoneAfter{ResponseRecorder: httptest.NewRecorder(), last: "[DONE]"}

	NewHandler(fixedSource{g}, nil).ServeHTTP(w, r)

	if !strings.Contains(w.Body.String(), "[DONE]") {
		t.Fatalf("the reply never reached its last event: %s", w.Body)
	}
	e := onlyEvent(t, store)
	if e.Failed || e.Status != http.StatusOK || e.Tokens.Input == nil || *e.Tokens.Input != 7 || e.Tokens.Output == nil || *e.Tokens.Output != 5 {
		t.Errorf("usage recorded failed=%v status=%d error=%q tokens=%+v, want a finished reply with 7 in and 5 out", e.Failed, e.Status, e.ErrorCode, e.Tokens)
	}
}
