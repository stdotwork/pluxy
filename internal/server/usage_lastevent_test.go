package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/internal/route"
	"github.com/stdotwork/pluxy/internal/usage"
	"github.com/stdotwork/pluxy/sdk/llm"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

type clientGoneAfter struct {
	*httptest.ResponseRecorder
	last   string
	onLast func()
}

func (w clientGoneAfter) FlushError() error {
	if strings.Contains(w.Body.String(), w.last) {
		w.onLast()
		return errors.New("client went away")
	}
	return nil
}

func (w clientGoneAfter) Flush() { _ = w.FlushError() }

func streamTheClientLeaves(t *testing.T, evs []llm.Event, last string) (usage.Event, string) {
	t.Helper()
	attempt := func(context.Context, string, protocol.Account, llm.Request) route.Stream {
		return &events{evs: evs}
	}
	router, err := route.New(route.Config{}, []route.Account{{ID: "a", Extension: "ext"}}, attempt, nil)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	store, err := usage.Open(usage.Options{Dir: dir})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	g := &Generation{Config: &Config{ClientKeys: []string{"k"}}, Router: router, Attempt: attempt, Usage: store}
	r := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(`{"model":"m","stream":true,"messages":[{"role":"user","content":"hi"}]}`))
	r.Header.Set("Authorization", "Bearer k")
	var saved usage.Event
	w := clientGoneAfter{ResponseRecorder: httptest.NewRecorder(), last: last, onLast: func() {
		files, err := filepath.Glob(filepath.Join(dir, "*.jsonl"))
		if err != nil || len(files) != 1 {
			t.Fatalf("the last event reached the client before its usage file existed: %v", files)
		}
		b, err := os.ReadFile(files[0])
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(b, &saved); err != nil {
			t.Fatalf("incomplete usage record at the last event: %v", err)
		}
	}}

	NewHandler(fixedSource{g}, nil).ServeHTTP(w, r)

	if got := onlyEvent(t, store); saved.Seq != got.Seq {
		t.Fatalf("the last event reached the client with usage saved through %d, want %d", saved.Seq, got.Seq)
	}
	return saved, w.Body.String()
}

func TestStreamTheClientLeavesAfterItsLastEventIsRecordedWithItsTokens(t *testing.T) {
	e, body := streamTheClientLeaves(t, []llm.Event{
		{Type: llm.EventResponseStart, Response: &llm.ResponseInfo{ID: "r1", Model: "m"}},
		{Type: llm.EventItemStart, Index: 0, Item: &llm.ItemStart{Kind: llm.ItemMessage}},
		{Type: llm.EventTextDelta, Index: 0, Delta: "hi"},
		{Type: llm.EventItemEnd, Index: 0},
		{Type: llm.EventFinish, Finish: &llm.Finish{Reason: llm.FinishStop}, Usage: &llm.Usage{InputTokens: i64(7), OutputTokens: i64(5)}},
	}, "[DONE]")

	if !strings.Contains(body, "[DONE]") {
		t.Fatalf("the reply never reached its last event: %s", body)
	}
	if e.Failed || e.Status != http.StatusOK || e.Tokens.Input == nil || *e.Tokens.Input != 7 || e.Tokens.Output == nil || *e.Tokens.Output != 5 {
		t.Errorf("usage recorded failed=%v status=%d error=%q tokens=%+v, want a finished reply with 7 in and 5 out", e.Failed, e.Status, e.ErrorCode, e.Tokens)
	}
}

func TestStreamTheClientLeavesAfterAnUpstreamErrorIsRecordedWithThatError(t *testing.T) {
	e, body := streamTheClientLeaves(t, []llm.Event{
		{Type: llm.EventResponseStart, Response: &llm.ResponseInfo{ID: "r1", Model: "m"}},
		{Type: llm.EventItemStart, Index: 0, Item: &llm.ItemStart{Kind: llm.ItemMessage}},
		{Type: llm.EventTextDelta, Index: 0, Delta: "hi"},
		{Type: llm.EventError, Error: &llm.Error{Code: llm.CodeUpstream, Message: "upstream broke off"}},
	}, "upstream broke off")

	if !strings.Contains(body, "upstream broke off") {
		t.Fatalf("the reply never reached its last event: %s", body)
	}
	if !e.Failed || e.ErrorCode != llm.CodeUpstream {
		t.Errorf("usage recorded failed=%v error=%q, want a failure with the upstream's error code %q, not a cancellation", e.Failed, e.ErrorCode, llm.CodeUpstream)
	}
}
