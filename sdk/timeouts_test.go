package sdk

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httptrace"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/sdk/llm"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

func msPtr(v int64) *int64 { return &v }

type syncLogBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncLogBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncLogBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func captureTimeoutLogs(t *testing.T) *syncLogBuffer {
	t.Helper()
	b := &syncLogBuffer{}
	timeoutLogMu.Lock()
	old := timeoutLog
	timeoutLog = b
	timeoutLogMu.Unlock()
	t.Cleanup(func() {
		timeoutLogMu.Lock()
		timeoutLog = old
		timeoutLogMu.Unlock()
	})
	return b
}

func callCtx(accountID string, stream bool, timeouts *protocol.Timeouts) context.Context {
	ctx, _ := withUpstreamInfo(context.Background(), protocol.Call{
		Op:      protocol.OpGenerate,
		Account: &protocol.Account{ID: accountID, Timeouts: timeouts},
		Request: &llm.Request{Model: "m", Stream: stream},
	})
	return ctx
}

func TestTimeoutHeaderLimit(t *testing.T) {
	logs := captureTimeoutLogs(t)
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-release:
		}
	}))
	defer srv.Close()
	defer close(release)

	c := &http.Client{Transport: Upstream(&http.Transport{})}
	req, err := http.NewRequestWithContext(callCtx("acct-hdr", true, &protocol.Timeouts{HeaderMS: msPtr(80), IdleMS: msPtr(500)}), http.MethodPost, srv.URL, strings.NewReader("{}"))
	if err != nil {
		t.Fatal(err)
	}
	resp, err := c.Do(req)
	if err == nil {
		resp.Body.Close()
		t.Fatal("expected header timeout error")
	}
	if !Retryable(err) {
		t.Errorf("Retryable(%v) = false, want true for pre-header timeout", err)
	}
	if got := logs.String(); !strings.Contains(got, "header") || !strings.Contains(got, "acct-hdr") || !strings.Contains(got, "80ms") {
		t.Errorf("log = %q, want header, acct-hdr, and 80ms", got)
	}

	srvFast := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(100 * time.Millisecond)
		w.WriteHeader(http.StatusOK)
		io.WriteString(w, "ok")
	}))
	defer srvFast.Close()
	req2, _ := http.NewRequestWithContext(callCtx("acct-hdr-off", true, &protocol.Timeouts{HeaderMS: msPtr(0), IdleMS: msPtr(500)}), http.MethodPost, srvFast.URL, strings.NewReader("{}"))
	resp2, err := c.Do(req2)
	if err != nil {
		t.Fatalf("expected header_ms=0 to wait past 100ms: %v", err)
	}
	resp2.Body.Close()
}

func TestTimeoutIdleLimit(t *testing.T) {
	logs := captureTimeoutLogs(t)
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.(http.Flusher).Flush()
		io.WriteString(w, "data: one\n\n")
		w.(http.Flusher).Flush()
		select {
		case <-r.Context().Done():
		case <-release:
		}
	}))
	defer srv.Close()
	defer close(release)

	c := &http.Client{Transport: Upstream(&http.Transport{})}
	req, _ := http.NewRequestWithContext(callCtx("acct-idle", true, &protocol.Timeouts{HeaderMS: msPtr(1000), IdleMS: msPtr(80)}), http.MethodPost, srv.URL, strings.NewReader("{}"))
	resp, err := c.Do(req)
	if err != nil {
		t.Fatalf("Do failed: %v", err)
	}
	defer resp.Body.Close()
	_, err = io.ReadAll(resp.Body)
	if err == nil {
		t.Fatal("expected idle timeout reading stalled stream")
	}
	if Retryable(err) {
		t.Errorf("Retryable(%v) = true, want false after headers arrived", err)
	}
	if got := logs.String(); !strings.Contains(got, "idle") || !strings.Contains(got, "acct-idle") || !strings.Contains(got, "80ms") {
		t.Errorf("log = %q, want idle, acct-idle, and 80ms", got)
	}

	srvHealthy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		for i := range 5 {
			if i > 0 {
				time.Sleep(45 * time.Millisecond)
			}
			fmt.Fprintf(w, "data: %d\n\n", i)
			w.(http.Flusher).Flush()
		}
	}))
	defer srvHealthy.Close()
	req2, _ := http.NewRequestWithContext(callCtx("acct-healthy", true, &protocol.Timeouts{HeaderMS: msPtr(200), IdleMS: msPtr(120), TotalMS: msPtr(50)}), http.MethodPost, srvHealthy.URL, strings.NewReader("{}"))
	resp2, err := c.Do(req2)
	if err != nil {
		t.Fatalf("healthy stream Do failed: %v", err)
	}
	defer resp2.Body.Close()
	body, err := io.ReadAll(resp2.Body)
	if err != nil {
		t.Fatalf("healthy stream read failed: %v", err)
	}
	if !strings.Contains(string(body), "data: 4") {
		t.Errorf("body = %q, want data: 4", body)
	}
}

func TestTimeoutTotalLimit(t *testing.T) {
	logs := captureTimeoutLogs(t)
	release := make(chan struct{})

	srvNoHeader := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-release:
		}
	}))
	defer srvNoHeader.Close()

	c := &http.Client{Transport: Upstream(&http.Transport{})}
	req1, _ := http.NewRequestWithContext(callCtx("acct-tot-pre", false, &protocol.Timeouts{HeaderMS: msPtr(0), TotalMS: msPtr(80)}), http.MethodPost, srvNoHeader.URL, strings.NewReader("{}"))
	resp1, err := c.Do(req1)
	if err == nil {
		resp1.Body.Close()
		t.Fatal("expected pre-header total timeout")
	}
	if !Retryable(err) {
		t.Errorf("Retryable(%v) = false, want true before headers", err)
	}
	if got := logs.String(); !strings.Contains(got, "total") || !strings.Contains(got, "acct-tot-pre") || !strings.Contains(got, "80ms") {
		t.Errorf("log = %q, want total, acct-tot-pre, and 80ms", got)
	}

	srvSlowBody := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		w.(http.Flusher).Flush()
		select {
		case <-r.Context().Done():
		case <-release:
		}
	}))
	defer srvSlowBody.Close()
	defer close(release)
	req2, _ := http.NewRequestWithContext(callCtx("acct-tot-post", false, &protocol.Timeouts{HeaderMS: msPtr(0), TotalMS: msPtr(80)}), http.MethodPost, srvSlowBody.URL, strings.NewReader("{}"))
	resp2, err := c.Do(req2)
	if err != nil {
		t.Fatalf("Do failed: %v", err)
	}
	_, err = io.ReadAll(resp2.Body)
	resp2.Body.Close()
	if err == nil {
		t.Fatal("expected post-header total timeout reading body")
	}
	if Retryable(err) {
		t.Errorf("Retryable(%v) = true, want false after headers", err)
	}
	if got := logs.String(); !strings.Contains(got, "acct-tot-post") {
		t.Errorf("log = %q, want acct-tot-post", got)
	}

	srvSlowOK := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(60 * time.Millisecond)
		io.WriteString(w, "ok")
	}))
	defer srvSlowOK.Close()
	req3, _ := http.NewRequestWithContext(callCtx("acct-tot-ok", false, &protocol.Timeouts{HeaderMS: msPtr(0), TotalMS: msPtr(250)}), http.MethodPost, srvSlowOK.URL, strings.NewReader("{}"))
	resp3, err := c.Do(req3)
	if err != nil {
		t.Fatalf("slow non-streamed Do failed: %v", err)
	}
	b3, err := io.ReadAll(resp3.Body)
	resp3.Body.Close()
	if err != nil || string(b3) != "ok" {
		t.Fatalf("got (%q, %v), want (\"ok\", nil)", b3, err)
	}
	req4, _ := http.NewRequestWithContext(callCtx("acct-tot-off", false, &protocol.Timeouts{HeaderMS: msPtr(0), TotalMS: msPtr(0)}), http.MethodPost, srvSlowOK.URL, strings.NewReader("{}"))
	resp4, err := c.Do(req4)
	if err != nil {
		t.Fatalf("total_ms=0 Do failed: %v", err)
	}
	resp4.Body.Close()
}

func TestTimeoutDefaultsAndHelpers(t *testing.T) {
	ctx, _ := withUpstreamInfo(context.Background(), protocol.Call{
		Op:      protocol.OpGenerate,
		Account: &protocol.Account{ID: "a"},
		Request: &llm.Request{Model: "m", Stream: true},
	})
	info, _ := UpstreamInfo(ctx)
	h, i, tot := resolvedTimeouts(info)
	if h != DefaultHeaderTimeout || i != DefaultIdleTimeout || tot != DefaultTotalTimeout {
		t.Errorf("defaults = (%v, %v, %v), want (%v, %v, %v)", h, i, tot, DefaultHeaderTimeout, DefaultIdleTimeout, DefaultTotalTimeout)
	}
	if got := IdleTimeout(context.Background(), 42*time.Second); got != 42*time.Second {
		t.Errorf("IdleTimeout without info = %v, want 42s", got)
	}
	if got := IdleTimeout(ctx, 42*time.Second); got != DefaultIdleTimeout {
		t.Errorf("IdleTimeout with info = %v, want %v", got, DefaultIdleTimeout)
	}
	ctxZero, _ := withUpstreamInfo(context.Background(), protocol.Call{
		Type:    protocol.TypeSessionTurn,
		Account: &protocol.Account{ID: "a", Timeouts: &protocol.Timeouts{IdleMS: msPtr(0)}},
	})
	if got := IdleTimeout(ctxZero, 42*time.Second); got != 0 {
		t.Errorf("IdleTimeout with idle_ms=0 = %v, want 0", got)
	}
}

func TestTimeoutParentCancelNotLogged(t *testing.T) {
	logs := captureTimeoutLogs(t)
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-release:
		}
	}))
	defer srv.Close()
	defer close(release)

	baseCtx, cancel := context.WithCancel(callCtx("acct-cancel", true, &protocol.Timeouts{HeaderMS: msPtr(200)}))
	time.AfterFunc(40*time.Millisecond, cancel)
	c := &http.Client{Transport: Upstream(&http.Transport{})}
	req, _ := http.NewRequestWithContext(baseCtx, http.MethodPost, srv.URL, strings.NewReader("{}"))
	resp, err := c.Do(req)
	if err == nil {
		resp.Body.Close()
		t.Fatal("expected cancellation error")
	}
	if !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v, want context.Canceled", err)
	}
	if Retryable(err) {
		t.Errorf("Retryable(%v) = true, want false on parent cancellation", err)
	}
	if got := logs.String(); got != "" {
		t.Errorf("expected no timeout log on parent cancel, got %q", got)
	}
}

type fakeRWCRoundTripper struct{}

type fakeRWC struct {
	io.Reader
}

func (fakeRWC) Write(p []byte) (int, error) { return len(p), nil }
func (fakeRWC) Close() error                { return nil }

func (fakeRWCRoundTripper) RoundTrip(*http.Request) (*http.Response, error) {
	return &http.Response{
		StatusCode: http.StatusSwitchingProtocols,
		Body:       fakeRWC{strings.NewReader("")},
	}, nil
}

func TestTimeoutWebSocketUpgradePreservesRWC(t *testing.T) {
	ctx, _ := withUpstreamInfo(context.Background(), protocol.Call{
		Op:      protocol.OpSession,
		Account: &protocol.Account{ID: "acct-ws", Timeouts: &protocol.Timeouts{HeaderMS: msPtr(500)}},
	})
	rt := timeoutTransport{next: fakeRWCRoundTripper{}, info: func() Info { i, _ := UpstreamInfo(ctx); return i }()}
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, "http://example.com/v1/responses", nil)
	req.Header.Set("Upgrade", "websocket")
	resp, err := rt.RoundTrip(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if _, ok := resp.Body.(io.ReadWriteCloser); !ok {
		t.Fatalf("101 resp.Body does not implement io.ReadWriteCloser (%T)", resp.Body)
	}
}

func TestTimeoutKindsMarkedAsExtensionTimeout(t *testing.T) {
	for _, kind := range []string{timeoutHeader, timeoutIdle, timeoutTotal} {
		ctx := callCtx("acct-"+kind, true, nil)
		te := &timeoutError{kind: kind, limit: time.Minute, retryable: true}
		timeoutRecordFrom(ctx).note(ctx, te)
		err := fmt.Errorf("upstream unreachable: %w", te)
		in := llm.Error{Code: llm.CodeUnavailable, Message: err.Error(), Scope: llm.ScopeEndpoint, Retryable: Retryable(err)}
		got := (&Stream{}).retrySafeTimeout(ctx, &in)
		if got.Code != llm.CodeExtensionTimeout || got.Status != http.StatusGatewayTimeout || got.Scope != llm.ScopeEndpoint || !got.Retryable || !got.IsTimeout() {
			t.Errorf("%s: got %+v, want retryable 504 extension_timeout on endpoint", kind, got)
		}
		if in.Code != llm.CodeUnavailable || in.Status != 0 {
			t.Errorf("%s: retrySafeTimeout changed the error it was given: %+v", kind, in)
		}
	}
}

func TestTimeoutHeaderLimitOnNonStreamedRequests(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(150 * time.Millisecond)
		io.WriteString(w, "ok")
	}))
	defer srv.Close()
	defer close(release)
	c := &http.Client{Transport: Upstream(&http.Transport{})}
	for _, tc := range []struct {
		name     string
		timeouts *protocol.Timeouts
		timedOut bool
	}{
		{"header limit set", &protocol.Timeouts{HeaderMS: msPtr(50), TotalMS: msPtr(5000)}, true},
		{"header limit off", &protocol.Timeouts{HeaderMS: msPtr(0), TotalMS: msPtr(5000)}, false},
		{"header limit left out", &protocol.Timeouts{TotalMS: msPtr(5000)}, false},
		{"header limit set, total off", &protocol.Timeouts{HeaderMS: msPtr(50), TotalMS: msPtr(0)}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req, _ := http.NewRequestWithContext(callCtx("acct-ns", false, tc.timeouts), http.MethodPost, srv.URL, strings.NewReader("{}"))
			resp, err := c.Do(req)
			if resp != nil {
				resp.Body.Close()
			}
			if tc.timedOut {
				if err == nil || !Retryable(err) || !strings.Contains(err.Error(), "header timeout") {
					t.Fatalf("Do = %v, want a retry-safe header timeout", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("Do failed: %v", err)
			}
		})
	}
}

func TestIdleTimeoutIsRetryableOnlyBeforeTheFirstByte(t *testing.T) {
	for _, tc := range []struct {
		name      string
		first     string
		retryable bool
	}{
		{"before any byte", "", true},
		{"after a byte", "data: one\n\n", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			release := make(chan struct{})
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "text/event-stream")
				w.WriteHeader(http.StatusOK)
				io.WriteString(w, tc.first)
				w.(http.Flusher).Flush()
				select {
				case <-r.Context().Done():
				case <-release:
				}
			}))
			defer srv.Close()
			defer close(release)
			c := &http.Client{Transport: Upstream(&http.Transport{})}
			ctx := callCtx("acct-idle-first", true, &protocol.Timeouts{HeaderMS: msPtr(1000), IdleMS: msPtr(80)})
			req, _ := http.NewRequestWithContext(ctx, http.MethodPost, srv.URL, strings.NewReader("{}"))
			resp, err := c.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			defer resp.Body.Close()
			_, err = io.ReadAll(resp.Body)
			if err == nil || !strings.Contains(err.Error(), "idle timeout") {
				t.Fatalf("read error = %v, want an idle timeout", err)
			}
			if Retryable(err) != tc.retryable {
				t.Errorf("Retryable(%v) = %t, want %t", err, !tc.retryable, tc.retryable)
			}
			e := &llm.Error{Code: llm.CodeUpstream, Message: "upstream stream broke: " + err.Error()}
			got := (&Stream{}).retrySafeTimeout(ctx, e)
			if got.Retryable != tc.retryable || got.IsTimeout() != tc.retryable {
				t.Errorf("a failure after the cut attempt: retryable %t, IsTimeout %t, want %t", got.Retryable, got.IsTimeout(), tc.retryable)
			}
			if tc.retryable && (got.Code != llm.CodeExtensionTimeout || got.Status != http.StatusGatewayTimeout) {
				t.Errorf("cut attempt = %+v, want 504 extension_timeout", got)
			}
		})
	}
}

func TestRetrySafeAfterTheCallsOwnTimerCutTheAttempt(t *testing.T) {
	cut := callCtx("acct-cut", true, nil)
	timeoutRecordFrom(cut).note(cut, &timeoutError{kind: timeoutIdle, limit: time.Second, retryable: true})
	notRetryable := callCtx("acct-after-byte", true, nil)
	timeoutRecordFrom(notRetryable).note(notRetryable, &timeoutError{kind: timeoutIdle, limit: time.Second})
	untouched := callCtx("acct-untouched", true, nil)
	written, _ := TrackSendContext(callCtx("acct-written", true, nil))
	httptrace.ContextClientTrace(written).WroteHeaders()
	timeoutRecordFrom(written).note(written, &timeoutError{kind: timeoutHeader, limit: time.Second, retryable: true})
	unwritten, _ := TrackSendContext(callCtx("acct-unwritten", true, nil))
	timeoutRecordFrom(unwritten).note(unwritten, &timeoutError{kind: timeoutHeader, limit: time.Second, retryable: true})
	for _, tc := range []struct {
		name          string
		ctx           context.Context
		stream        *Stream
		err           *llm.Error
		wantRetryable bool
		wantTimeout   bool
	}{
		{"the handler wraps the timeout in its own words", cut, &Stream{}, &llm.Error{Code: llm.CodeUpstream, Message: "the model stopped answering"}, true, true},
		{"the handler returns a different failure", cut, &Stream{}, &llm.Error{Code: llm.CodeUnavailable, Message: "upstream stream broke: unexpected EOF"}, true, true},
		{"the call was cancelled after the cut", cut, &Stream{}, &llm.Error{Code: llm.CodeCancelled, Message: "context canceled"}, false, false},
		{"the handler kept the upstream's code", cut, &Stream{}, &llm.Error{Code: llm.CodeUnavailable, ProviderCode: "overloaded", Message: "upstream unreachable"}, true, true},
		{"the handler already marks the error retryable", cut, &Stream{}, &llm.Error{Code: llm.CodeUnavailable, Message: "upstream unreachable: upstream response header timeout after 1m0s", Scope: llm.ScopeEndpoint, Retryable: true}, true, true},
		{"an event went out already", cut, &Stream{began: true}, &llm.Error{Code: llm.CodeUpstream, Message: "stream broke"}, false, false},
		{"the timeout fired after a byte", notRetryable, &Stream{}, &llm.Error{Code: llm.CodeUpstream, Message: "stream broke"}, false, false},
		{"no timer fired", untouched, &Stream{}, &llm.Error{Code: llm.CodeUpstream, Message: "upstream stream broke: unexpected EOF"}, false, false},
		{"a retryable error with no timer cut", untouched, &Stream{}, &llm.Error{Code: llm.CodeUnavailable, Message: "upstream unreachable: dial tcp: connection refused", Scope: llm.ScopeEndpoint, Retryable: true}, true, false},
		{"a tracked request that may have been written", written, &Stream{}, &llm.Error{Code: llm.CodeUnavailable, Message: "upstream unreachable"}, false, false},
		{"a tracked request that was not written", unwritten, &Stream{}, &llm.Error{Code: llm.CodeUnavailable, Message: "upstream unreachable"}, true, true},
	} {
		in := *tc.err
		got := tc.stream.retrySafeTimeout(tc.ctx, &in)
		if got.Retryable != tc.wantRetryable {
			t.Errorf("%s: retryable = %t, want %t", tc.name, got.Retryable, tc.wantRetryable)
		}
		if got.IsTimeout() != tc.wantTimeout {
			t.Errorf("%s: IsTimeout = %t, want %t (route's two-timeouts rule reads it)", tc.name, got.IsTimeout(), tc.wantTimeout)
		}
		if tc.wantTimeout {
			if got.Code != llm.CodeExtensionTimeout || got.Status != http.StatusGatewayTimeout || got.Scope != llm.ScopeEndpoint || got.ProviderCode != "" {
				t.Errorf("%s: got %+v, want 504 extension_timeout on endpoint", tc.name, got)
			}
		} else if got.Code != tc.err.Code || got.Status != tc.err.Status {
			t.Errorf("%s: got %+v, want code %q status %d unchanged", tc.name, got, tc.err.Code, tc.err.Status)
		}
		if in.Code != tc.err.Code || in.Status != tc.err.Status || in.Scope != tc.err.Scope || in.Retryable != tc.err.Retryable {
			t.Errorf("%s: retrySafeTimeout changed the error it was given", tc.name)
		}
	}
}

func TestRetrySafeAfterEveryTimerCut(t *testing.T) {
	for _, tc := range []struct {
		name     string
		stream   bool
		timeouts *protocol.Timeouts
		handler  func(w http.ResponseWriter, r *http.Request, release <-chan struct{})
		want     bool
	}{
		{"header timer", true, &protocol.Timeouts{HeaderMS: msPtr(60), IdleMS: msPtr(0)}, func(w http.ResponseWriter, r *http.Request, release <-chan struct{}) { <-release }, true},
		{"total timer before headers", false, &protocol.Timeouts{HeaderMS: msPtr(0), TotalMS: msPtr(60)}, func(w http.ResponseWriter, r *http.Request, release <-chan struct{}) { <-release }, true},
		{"total timer after headers", false, &protocol.Timeouts{HeaderMS: msPtr(0), TotalMS: msPtr(60)}, func(w http.ResponseWriter, r *http.Request, release <-chan struct{}) {
			w.WriteHeader(http.StatusOK)
			w.(http.Flusher).Flush()
			<-release
		}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			release := make(chan struct{})
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { tc.handler(w, r, release) }))
			defer srv.Close()
			defer close(release)
			ctx := callCtx("acct-every-timer", tc.stream, tc.timeouts)
			c := &http.Client{Transport: Upstream(&http.Transport{})}
			req, _ := http.NewRequestWithContext(ctx, http.MethodPost, srv.URL, strings.NewReader("{}"))
			resp, err := c.Do(req)
			if err == nil {
				_, err = io.ReadAll(resp.Body)
				resp.Body.Close()
			}
			if err == nil {
				t.Fatal("expected a timeout")
			}
			for _, candidate := range []*llm.Error{
				{Code: llm.CodeUnavailable, Message: "the provider is not answering"},
				{Code: llm.CodeUnavailable, Message: "upstream unreachable: " + err.Error(), Scope: llm.ScopeEndpoint, Retryable: Retryable(err)},
			} {
				got := (&Stream{}).retrySafeTimeout(ctx, candidate)
				if got.Retryable != tc.want || got.IsTimeout() != tc.want {
					t.Errorf("a handler after %s (%q): retryable %t, IsTimeout %t, want both %t", tc.name, candidate.Message, got.Retryable, got.IsTimeout(), tc.want)
				}
				if tc.want && (got.Code != llm.CodeExtensionTimeout || got.Status != http.StatusGatewayTimeout) {
					t.Errorf("a handler after %s (%q): got %+v, want 504 extension_timeout", tc.name, candidate.Message, got)
				}
			}
		})
	}
}

func TestSessionTimeoutMarking(t *testing.T) {
	release := make(chan struct{})
	silent := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-release:
		}
	}))
	defer silent.Close()
	defer close(release)

	c := &http.Client{Transport: Upstream(&http.Transport{})}
	callSilent := func(ctx context.Context) error {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, silent.URL, nil)
		if err != nil {
			return err
		}
		resp, err := c.Do(req)
		if err != nil {
			return &llm.Error{Code: llm.CodeUnavailable, Message: "upstream unreachable: " + err.Error(), Scope: llm.ScopeEndpoint, Retryable: Retryable(err)}
		}
		resp.Body.Close()
		return nil
	}

	t.Run("openSession timeout", func(t *testing.T) {
		ext := Extension{ID: "test/sdk", Version: "0.0.0",
			Session: func(ctx context.Context, _ SessionCall) (Session, error) {
				return nil, callSilent(ctx)
			}}
		socket, _, _ := startServe(t, ext)
		conn := dial(t, socket)
		defer conn.Close()
		if err := protocol.WriteFrame(conn, protocol.Call{
			Type:    protocol.TypeCall,
			ID:      "s-open",
			Op:      protocol.OpSession,
			Account: &protocol.Account{ID: "a", Timeouts: &protocol.Timeouts{HeaderMS: msPtr(60)}},
			Session: &protocol.SessionInfo{Format: protocol.SessionOpenAIResponses},
		}); err != nil {
			t.Fatal(err)
		}
		var reply protocol.Reply
		if err := protocol.ReadFrame(conn, &reply); err != nil {
			t.Fatal(err)
		}
		if reply.Type != llm.EventError || reply.Error == nil {
			t.Fatalf("openSession reply = %+v, want error", reply)
		}
		e := reply.Error
		if e.Code != llm.CodeExtensionTimeout || e.Status != http.StatusGatewayTimeout || e.Scope != llm.ScopeEndpoint || !e.Retryable {
			t.Errorf("openSession error = %+v, want retryable 504 extension_timeout on endpoint", e)
		}
	})

	t.Run("session turn timeouts", func(t *testing.T) {
		ext := Extension{ID: "test/sdk", Version: "0.0.0",
			Session: func(context.Context, SessionCall) (Session, error) {
				return testSession{turn: func(ctx context.Context, call Call, out *Stream) error {
					switch call.Request.Model {
					case "cut":
						return callSilent(ctx)
					case "after-start":
						if err := out.Start(llm.ResponseInfo{ID: "r"}); err != nil {
							return err
						}
						return callSilent(ctx)
					default:
						return &llm.Error{Code: llm.CodeUnavailable, Message: "upstream unreachable: dial tcp: connection refused", Scope: llm.ScopeEndpoint, Retryable: true}
					}
				}}, nil
			}}
		socket, _, _ := startServe(t, ext)
		conn := dial(t, socket)
		defer conn.Close()
		acct := &protocol.Account{ID: "a", Timeouts: &protocol.Timeouts{HeaderMS: msPtr(60)}}
		if err := protocol.WriteFrame(conn, protocol.Call{
			Type:    protocol.TypeCall,
			ID:      "s-turn",
			Op:      protocol.OpSession,
			Account: acct,
			Session: &protocol.SessionInfo{Format: protocol.SessionOpenAIResponses},
		}); err != nil {
			t.Fatal(err)
		}
		var ready protocol.Reply
		if err := protocol.ReadFrame(conn, &ready); err != nil || ready.Type != protocol.TypeSessionReady {
			t.Fatalf("session ready = %+v, %v", ready, err)
		}

		runTurn := func(model string) *llm.Error {
			if err := protocol.WriteFrame(conn, protocol.Call{
				Type:    protocol.TypeSessionTurn,
				Account: acct,
				Request: &llm.Request{Model: model, Stream: true},
			}); err != nil {
				t.Fatal(err)
			}
			for {
				var reply protocol.Reply
				if err := protocol.ReadFrame(conn, &reply); err != nil {
					t.Fatal(err)
				}
				if reply.Event.Terminal() {
					return reply.Error
				}
			}
		}

		if e := runTurn("cut"); e == nil || e.Code != llm.CodeExtensionTimeout || e.Status != http.StatusGatewayTimeout || e.Scope != llm.ScopeEndpoint || !e.Retryable {
			t.Errorf("cut turn error = %+v, want retryable 504 extension_timeout on endpoint", e)
		}
		if e := runTurn("no-cut"); e == nil || e.Code != llm.CodeUnavailable || e.Status != 0 || !e.Retryable {
			t.Errorf("turn after cut with no timeout = %+v, want unchanged retryable unavailable", e)
		}
		if e := runTurn("after-start"); e == nil || e.Code != llm.CodeUnavailable || e.Status != 0 {
			t.Errorf("turn cut after response.start = %+v, want unchanged unavailable", e)
		}
	})
}

func TestANewRequestSupersedesAnEarlierCut(t *testing.T) {
	release := make(chan struct{})
	silent := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { <-release }))
	defer silent.Close()
	defer close(release)
	fine := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "ok") }))
	defer fine.Close()
	ctx := callCtx("acct-superseded", true, &protocol.Timeouts{HeaderMS: msPtr(60)})
	c := &http.Client{Transport: Upstream(&http.Transport{})}
	first, _ := http.NewRequestWithContext(ctx, http.MethodPost, silent.URL, strings.NewReader("{}"))
	if resp, err := c.Do(first); err == nil {
		resp.Body.Close()
		t.Fatal("expected a header timeout")
	}
	second, _ := http.NewRequestWithContext(ctx, http.MethodPost, fine.URL, strings.NewReader("{}"))
	resp, err := c.Do(second)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	failure := &llm.Error{Code: llm.CodeInvalidRequest, Message: "the provider refused the request"}
	if got := (&Stream{}).retrySafeTimeout(ctx, failure); got.Retryable || got.IsTimeout() {
		t.Errorf("a failure after a later request got through: retryable %t, IsTimeout %t, want neither", got.Retryable, got.IsTimeout())
	}
}

var uploadProtocols = []struct {
	name  string
	major int
	start func(*testing.T, http.Handler) (*httptest.Server, *http.Transport)
}{
	{"HTTP/1.1", 1, func(t *testing.T, h http.Handler) (*httptest.Server, *http.Transport) {
		s := httptest.NewUnstartedServer(h)
		s.Config.ConnContext = func(ctx context.Context, conn net.Conn) context.Context {
			if err := conn.(*net.TCPConn).SetReadBuffer(64 << 10); err != nil {
				t.Errorf("limit the receive buffer for the slow HTTP/1.1 reader: %v", err)
			}
			return ctx
		}
		s.Start()
		tr := &http.Transport{DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			conn, err := (&net.Dialer{}).DialContext(ctx, network, addr)
			if err != nil {
				return nil, err
			}
			if err := conn.(*net.TCPConn).SetWriteBuffer(64 << 10); err != nil {
				conn.Close()
				return nil, err
			}
			return conn, nil
		}}
		return s, tr
	}},
	{"HTTP/2", 2, func(_ *testing.T, h http.Handler) (*httptest.Server, *http.Transport) {
		s := httptest.NewUnstartedServer(h)
		s.EnableHTTP2 = true
		s.StartTLS()
		return s, s.Client().Transport.(*http.Transport).Clone()
	}},
}

func TestHeaderLimitWaitsForTheRequestToBeSent(t *testing.T) {
	const (
		size        = 16 << 20
		chunk       = 64 << 10
		pause       = 5 * time.Millisecond
		headerLimit = 250 * time.Millisecond
	)
	type upload struct {
		bytes int64
		took  time.Duration
	}
	for _, p := range uploadProtocols {
		for _, mode := range []struct {
			name     string
			stream   bool
			timeouts *protocol.Timeouts
		}{
			{"streamed", true, &protocol.Timeouts{HeaderMS: msPtr(headerLimit.Milliseconds()), IdleMS: msPtr(5000)}},
			{"not streamed, header limit set", false, &protocol.Timeouts{HeaderMS: msPtr(headerLimit.Milliseconds()), TotalMS: msPtr(60000)}},
		} {
			t.Run(p.name+"/"+mode.name, func(t *testing.T) {
				uploads := make(chan upload, 1)
				srv, tr := p.start(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					start := time.Now()
					var got int64
					buf := make([]byte, chunk)
					for {
						n, err := io.ReadFull(r.Body, buf)
						got += int64(n)
						if err == io.EOF || err == io.ErrUnexpectedEOF {
							break
						}
						if err != nil {
							return
						}
						time.Sleep(pause)
					}
					uploads <- upload{bytes: got, took: time.Since(start)}
					io.WriteString(w, "ok")
				}))
				defer srv.Close()
				c := &http.Client{Transport: Upstream(tr)}
				req, _ := http.NewRequestWithContext(callCtx("acct-slow-upload", mode.stream, mode.timeouts), http.MethodPost, srv.URL, io.LimitReader(zeros{}, size))
				req.ContentLength = size
				resp, err := c.Do(req)
				if err != nil {
					t.Fatalf("a %d MiB upload the upstream reads slowly, then answers at once: %v", size>>20, err)
				}
				body, err := io.ReadAll(resp.Body)
				resp.Body.Close()
				if err != nil || string(body) != "ok" {
					t.Fatalf("body (%q, %v), want (\"ok\", nil)", body, err)
				}
				if resp.ProtoMajor != p.major {
					t.Fatalf("answered over HTTP/%d, want HTTP/%d", resp.ProtoMajor, p.major)
				}
				u := <-uploads
				if u.bytes != size {
					t.Fatalf("the upstream read %d bytes, want %d", u.bytes, size)
				}
				if u.took < 2*headerLimit {
					t.Fatalf("the upstream read the body in %s, under twice the %s header limit: the test does not exercise the limit", u.took, headerLimit)
				}
			})
		}
	}
}

func TestAStalledUploadStillEnds(t *testing.T) {
	const headerLimit = 200 * time.Millisecond
	for _, p := range uploadProtocols {
		for _, tracked := range []bool{false, true} {
			name := p.name
			if tracked {
				name += "/tracked"
			}
			t.Run(name, func(t *testing.T) {
				release := make(chan struct{})
				srv, tr := p.start(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if _, err := io.ReadFull(r.Body, make([]byte, 64<<10)); err != nil {
						return
					}
					select {
					case <-r.Context().Done():
					case <-release:
					}
				}))
				defer srv.Close()
				defer close(release)
				c := &http.Client{Transport: Upstream(tr)}
				ctx, cancel := context.WithTimeout(callCtx("acct-stalled-upload", true, &protocol.Timeouts{HeaderMS: msPtr(headerLimit.Milliseconds()), IdleMS: msPtr(60000)}), 10*time.Second)
				defer cancel()
				if tracked {
					ctx, _ = TrackSendContext(ctx)
				}
				req, _ := http.NewRequestWithContext(ctx, http.MethodPost, srv.URL, zeros{})
				start := time.Now()
				resp, err := c.Do(req)
				elapsed := time.Since(start)
				if err == nil {
					resp.Body.Close()
					t.Fatal("an upload the upstream stopped reading succeeded")
				}
				if elapsed > 10*headerLimit {
					t.Fatalf("the stalled upload ended after %s, want about the %s header limit", elapsed, headerLimit)
				}
				if !Retryable(err) || !strings.Contains(err.Error(), "upload stalled") {
					t.Fatalf("Do = %v, want a retry-safe upload stall", err)
				}
				handlerErr := &llm.Error{Code: llm.CodeUnavailable, Message: "upstream unreachable: " + err.Error()}
				got := (&Stream{}).retrySafeTimeout(ctx, handlerErr)
				if tracked && (got.Retryable || got.Code != llm.CodeUnavailable) {
					t.Errorf("a tracked request whose upload stalled: got %+v, want the handler's own error, since the upstream may have run it", got)
				}
				if !tracked && (!got.Retryable || got.Code != llm.CodeExtensionTimeout) {
					t.Errorf("an upload stall: got %+v, want a retryable extension_timeout", got)
				}
			})
		}
	}
}

func TestAFailedWriteIsNotTheRequestSent(t *testing.T) {
	const headerLimit = 100 * time.Millisecond
	ctx := callCtx("acct-failed-write", true, &protocol.Timeouts{HeaderMS: msPtr(headerLimit.Milliseconds())})
	info, _ := UpstreamInfo(ctx)
	rt := timeoutTransport{info: info, next: stubTransport(func(req *http.Request) (*http.Response, error) {
		if _, err := io.ReadFull(req.Body, make([]byte, 1)); err != nil {
			return nil, err
		}
		httptrace.ContextClientTrace(req.Context()).WroteRequest(httptrace.WroteRequestInfo{Err: errors.New("broken pipe")})
		<-req.Context().Done()
		return nil, req.Context().Err()
	})}
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, "http://upstream.test", strings.NewReader("abc"))
	_, err := rt.RoundTrip(req)
	if err == nil || !strings.Contains(err.Error(), "upload stalled") {
		t.Fatalf("RoundTrip = %v, want an upload stall: a write that failed did not send the request", err)
	}
}

func TestStreamProgressWhileThinking(t *testing.T) {
	for _, tc := range []struct {
		name, frame string
		idle        int64
		wantTimeout bool
	}{
		{"comments", ": keep-alive\n\n", 120, true},
		{"ping", "event: ping\r\ndata: {}\r\n\r\n", 120, true},
		{"keepalive", "data: {\"type\": \"keepalive\"}\n\n", 120, true},
		{"thinking", "data: {\"type\":\"response.in_progress\"}\n\n", 120, false},
		{"unknown event", "data: {\"type\":\"new_event\"}\n\n", 120, false},
		{"disabled", ": heartbeat\n\n", 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "text/event-stream")
				for range 30 {
					io.WriteString(w, tc.frame)
					w.(http.Flusher).Flush()
					select {
					case <-r.Context().Done():
						return
					case <-time.After(20 * time.Millisecond):
					}
				}
			}))
			defer srv.Close()
			c := &http.Client{Transport: Upstream(&http.Transport{})}
			req, _ := http.NewRequestWithContext(callCtx("thinking", true, &protocol.Timeouts{IdleMS: msPtr(tc.idle)}), http.MethodPost, srv.URL, nil)
			resp, err := c.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			defer resp.Body.Close()
			_, err = io.Copy(io.Discard, resp.Body)
			if tc.wantTimeout {
				if err == nil || !strings.Contains(err.Error(), "no progress") || Retryable(err) {
					t.Fatalf("read: %v, want a non-retryable progress timeout", err)
				}
			} else if err != nil {
				t.Fatal(err)
			}
		})
	}
}
