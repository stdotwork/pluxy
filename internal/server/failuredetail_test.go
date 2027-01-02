package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/internal/route"
	"github.com/stdotwork/pluxy/internal/usage"
	"github.com/stdotwork/pluxy/sdk"
	"github.com/stdotwork/pluxy/sdk/llm"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

func failureHandler(t *testing.T, accounts []route.Account, e *llm.Error) (http.Handler, *usage.Store) {
	t.Helper()
	store, err := usage.Open(usage.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	attempt := func(context.Context, string, protocol.Account, llm.Request) route.Stream {
		return &events{evs: []llm.Event{{Type: llm.EventError, Error: e}}}
	}
	router, err := route.New(route.Config{}, accounts, attempt, nil)
	if err != nil {
		t.Fatal(err)
	}
	cfg := &Config{ClientKeys: []string{"k"}}
	if err := cfg.CORS.prepare(); err != nil {
		t.Fatal(err)
	}
	return NewHandler(fixedSource{&Generation{Config: cfg, Router: router, Attempt: attempt, Usage: store}}, nil), store
}

func failedRequest(t *testing.T, h http.Handler, store *usage.Store) (*httptest.ResponseRecorder, usage.Event) {
	t.Helper()
	r := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(chatBody))
	r.Header.Set("Authorization", "Bearer k")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	evs := store.Events(usage.Filter{}, 0, 10).Events
	if len(evs) != 1 {
		t.Fatalf("answered %d, events %+v", w.Code, evs)
	}
	return w, evs[0]
}

func quotaOut(reset time.Duration) *llm.Error {
	return &llm.Error{Code: llm.CodeQuota, Status: 429, Retryable: true, Scope: llm.ScopeCredential, ProviderCode: "usage_limit_reached",
		Message: "The usage limit has been reached", RetryAfterMS: reset.Milliseconds(), QuotaWindowMinutes: 300,
		Raw: json.RawMessage(`{"error":{"type":"usage_limit_reached","message":"The usage limit has been reached"}}`)}
}

func TestFailedEventCarriesTheUpstreamError(t *testing.T) {
	h, store := failureHandler(t, []route.Account{{ID: "work"}}, &llm.Error{Code: llm.CodeUpstream, Status: 500,
		Message: "upstream broke\nfor key sk-abcdefghijklmnop1234 " + strings.Repeat("x ", 400)})
	w, e := failedRequest(t, h, store)
	if w.Code != http.StatusInternalServerError || !e.Failed || e.Status != 500 || e.ErrorCode != llm.CodeUpstream {
		t.Fatalf("answered %d, event %+v", w.Code, e)
	}
	if e.ID == "" || e.ID != w.Header().Get(TraceHeader) {
		t.Errorf("event id %q, trace header %q", e.ID, w.Header().Get(TraceHeader))
	}
	if !strings.HasPrefix(e.Error, "upstream broke for key ") || strings.Contains(e.Error, "abcdefghijkl") || strings.Contains(e.Error, "\n") || len([]rune(e.Error)) > usage.MaxErrorRunes {
		t.Errorf("error = %q", e.Error)
	}
	if e.RetryAt != nil {
		t.Errorf("a 500 told the client no time, event has retry_at %v", e.RetryAt)
	}
}

func TestFailedEventOfAnUnknownModelHasItsTraceID(t *testing.T) {
	h, store := failureHandler(t, nil, nil)
	w, e := failedRequest(t, h, store)
	if w.Code != http.StatusNotFound || !e.Failed || e.Status != 404 || e.ErrorCode != llm.CodeNotFound || e.Account != "" {
		t.Fatalf("answered %d, event %+v", w.Code, e)
	}
	if e.ID == "" || e.ID != w.Header().Get(TraceHeader) {
		t.Errorf("event id %q, trace header %q", e.ID, w.Header().Get(TraceHeader))
	}
	if !strings.Contains(e.Error, `no account serves model "m"`) || e.RetryAt != nil {
		t.Errorf("error %q, retry_at %v", e.Error, e.RetryAt)
	}
}

func TestFailedEventSaysWhenQuotaComesBack(t *testing.T) {
	h, store := failureHandler(t, []route.Account{{ID: "work", Extension: "pluxy/codex"}}, quotaOut(2*time.Hour))
	w, e := failedRequest(t, h, store)
	var body struct {
		Error struct {
			ResetsAt int64 `json:"resets_at"`
		} `json:"error"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil || w.Code != http.StatusTooManyRequests || body.Error.ResetsAt == 0 {
		t.Fatalf("answered %d: %s", w.Code, w.Body)
	}
	if w.Header().Get("Retry-After") != "" || w.Header().Get("X-Should-Retry") != "false" {
		t.Fatalf("headers %v, want the usage-limit reply", w.Header())
	}
	if e.RetryAt == nil || e.RetryAt.Unix() != body.Error.ResetsAt || e.RetryAt.Location() != time.UTC {
		t.Errorf("retry_at %v, the reply said resets_at %d", e.RetryAt, body.Error.ResetsAt)
	}
	if !strings.Contains(e.Error, "has reached its") {
		t.Errorf("error = %q", e.Error)
	}
}

func TestFailedEventSaysWhenTheClientWasToldToRetry(t *testing.T) {
	h, store := failureHandler(t, []route.Account{{ID: "work", Extension: "pluxy/codex"}}, quotaOut(4*time.Minute))
	before := time.Now()
	w, e := failedRequest(t, h, store)
	secs, err := strconv.Atoi(w.Header().Get("Retry-After"))
	if err != nil || w.Code != http.StatusTooManyRequests || secs < 200 || secs > 240 {
		t.Fatalf("answered %d with Retry-After %q", w.Code, w.Header().Get("Retry-After"))
	}
	if e.RetryAt == nil || e.RetryAt.Before(before.Add(time.Duration(secs-1)*time.Second)) || e.RetryAt.After(time.Now().Add(time.Duration(secs+1)*time.Second)) {
		t.Errorf("retry_at %v, want about %d seconds after %v", e.RetryAt, secs, before)
	}
}

func TestMeterRetryAtOnlyWhatTheReplyTold(t *testing.T) {
	now := time.Date(2026, 12, 15, 10, 0, 0, 500_000_000, time.UTC)
	reset := now.Add(3 * time.Hour)
	for _, c := range []struct {
		name   string
		e      *llm.Error
		status int
		socket bool
		want   string
	}{
		{"retry after on a 429", &llm.Error{Status: 429, RetryAfterMS: 1500}, 429, false, "2026-12-15T10:00:03Z"},
		{"retry after on a 503", &llm.Error{Status: 503, RetryAfterMS: 30000}, 503, false, "2026-12-15T10:00:31Z"},
		{"retry after on a 500 is not sent", &llm.Error{Status: 500, RetryAfterMS: 30000}, 500, false, ""},
		{"retry after after the reply began is not sent", &llm.Error{Status: 429, RetryAfterMS: 30000}, 200, false, ""},
		{"no retry after", &llm.Error{Status: 429}, 429, false, ""},
		{"a wait that cannot help", &llm.Error{Status: 429, RetryAfterMS: 30000, Exhausted: &llm.Exhausted{At: now, Until: now.Add(time.Hour)}}, 429, false, ""},
		{"usage limit", &llm.Error{Status: 429, UsageLimit: &llm.UsageLimit{ResetsAt: reset, At: now}}, 429, false, "2026-12-15T13:00:00Z"},
		{"usage limit on a socket", &llm.Error{Status: 429, UsageLimit: &llm.UsageLimit{ResetsAt: reset, At: now}}, 429, true, "2026-12-15T13:00:00Z"},
		{"socket without a quota reset sends no retry after", &llm.Error{Status: 429, RetryAfterMS: 30000}, 429, true, ""},
		{"socket with a quota reset", &llm.Error{Status: 429, RetryAfterMS: 30000, QuotaResetsAt: now.Add(30 * time.Second)}, 429, true, "2026-12-15T10:00:31Z"},
		{"retryable quota: the soonest account, not the last error's wait", &llm.Error{Status: 429, RetryAfterMS: 7_200_000, Exhausted: &llm.Exhausted{Retryable: true, At: now, Until: now.Add(4 * time.Minute)}}, 429, false, "2026-12-15T10:04:01Z"},
		{"retryable quota on a socket", &llm.Error{Status: 429, Exhausted: &llm.Exhausted{Retryable: true, At: now, Until: now.Add(4 * time.Minute)}}, 429, true, "2026-12-15T10:04:01Z"},
		{"a wait past a year is a year", &llm.Error{Status: 429, RetryAfterMS: 1 << 62}, 429, false, now.Add(llm.WholeSeconds(sdk.MaxRetryAfter) + time.Second - 1).Truncate(time.Second).Format(time.RFC3339)},
	} {
		m := &meter{socket: c.socket}
		got := ""
		if at := m.retryAt(c.e, c.status, now); at != nil {
			got = at.Format(time.RFC3339)
		}
		if got != c.want {
			t.Errorf("%s: retry_at %q, want %q", c.name, got, c.want)
		}
	}
}

func TestRequestTooLargeExplainsTheLocalLimit(t *testing.T) {
	logs := captureLog(t)
	h, store := failureHandler(t, nil, nil)
	r := httptest.NewRequest(http.MethodPost, "/v1/responses", strings.NewReader(`{"model":"m","input":"private text"}`))
	r.Header.Set("Authorization", "Bearer k")
	w := httptest.NewRecorder()
	r.ContentLength = MaxRequestBody + 1
	r.Body = http.MaxBytesReader(w, r.Body, 16)
	h.ServeHTTP(w, r)
	trace := w.Header().Get(TraceHeader)
	if w.Code != http.StatusRequestEntityTooLarge || trace == "" || !strings.Contains(logs.String(), trace) {
		t.Fatalf("status %d, trace %q, logs %s", w.Code, trace, logs)
	}
	for _, text := range []string{w.Body.String(), logs.String()} {
		if !strings.Contains(text, "33554433 bytes") || !strings.Contains(text, "pluxy's 32 MiB limit") ||
			!strings.Contains(text, "fewer attachments") || strings.Contains(text, "private text") {
			t.Errorf("want the size limit and advice without the input, got %s", text)
		}
	}
	if n := len(store.Events(usage.Filter{}, 0, 10).Events); n != 0 {
		t.Errorf("recorded %d events before parsing the request", n)
	}
}

func TestRequestTooLargeNamesTheSizeThatHitTheLimit(t *testing.T) {
	for _, tc := range []struct{ coding, decoded, want string }{
		{"zstd", "", "compressed request body"},
		{"zstd", "zstd", "decompressed request body"},
		{"gzip", "gzip", "decompressed request body"},
	} {
		r := httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
		r.Header.Set("Content-Encoding", tc.coding)
		r.ContentLength = MaxRequestBody + 1
		_, e, _ := bodyReadFailure(r, &http.MaxBytesError{Limit: MaxRequestBody}, tc.decoded)
		if e == nil || !strings.Contains(e.Message, "The "+tc.want) || strings.Contains(e.Message, "33554433 bytes") != (tc.decoded == "") {
			t.Errorf("coding %q, decoded %q: %v", tc.coding, tc.decoded, e)
		}
	}
}

func TestPinnedModelMissingBeforeAnyAttempt(t *testing.T) {
	const pin = "side-project"
	h, store := failureHandler(t, []route.Account{
		{ID: "work", Models: []route.ModelEntry{{Name: "m"}}},
		{ID: pin, Models: []route.ModelEntry{{Name: "other"}}},
	}, nil)
	w := postEndpoint(h, "/v1/chat/completions", chatBody, map[string]string{PinHeader: pin})
	evs := store.Events(usage.Filter{}, 0, 10).Events
	if w.Code != 404 || len(evs) != 1 {
		t.Fatalf("answered %d, events %+v", w.Code, evs)
	}
	e := evs[0]
	if !route.IsPublicID(e.PinnedAccount) || !strings.Contains(w.Body.String(), e.PinnedAccount) ||
		strings.Contains(w.Body.String(), pin) || strings.Contains(e.Error, pin) || !strings.Contains(e.Error, "does not serve") {
		t.Errorf("response %s, pin %q, error %q", w.Body, e.PinnedAccount, e.Error)
	}
	if !e.Failed || e.Status != 404 || e.ErrorCode != llm.CodeNotFound || e.Account != "" || e.Attempts != 0 || len(e.Tried) != 0 || e.CostUSD != nil {
		t.Errorf("model rejected before routing: %+v", e)
	}
}
