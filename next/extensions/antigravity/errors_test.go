package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/next/extensions/antigravity/agtest"
	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
	"github.com/stdotwork/pluxy/next/sdk"
)

func TestRetiredModelNamesItsReplacement(t *testing.T) {
	clock := time.Now()
	useModelsClock(t, &clock)
	srv := agtest.New(t)
	srv.ModelsReply = agtest.RecordedModels
	generated := 0
	srv.Generate = func(w http.ResponseWriter, r *http.Request, req agtest.Request) {
		generated++
		agtest.StreamText(w, "ok")
	}
	access, refresh := srv.Grant()
	account := protocol.Account{ID: "retired", Settings: srv.Settings(), Credential: signedIn(access, refresh)}
	if _, err := listModels(context.Background(), sdk.ModelsCall{Account: account}); err != nil {
		t.Fatal(err)
	}
	for _, model := range []string{"gemini-3.5-flash", "models/Gemini-3.5-Flash"} {
		req := llm.Request{Model: model, Stream: true,
			Native: &llm.Native{Format: llm.FormatGeminiGenerate, Body: json.RawMessage(`{"contents":[{"role":"user","parts":[{"text":"hi"}]}]}`)}}
		var c collect
		err := generateTo(context.Background(), sdk.Call{Account: account, Request: req}, &c)
		var e *llm.Error
		if !errors.As(err, &e) || e.Code != llm.CodeUnsupported || e.Status != http.StatusNotFound || e.Scope != llm.ScopeCredential || !e.Retryable ||
			!strings.Contains(e.Message, `"gemini-3.8-flash-high"`) {
			t.Errorf("%s: err %+v, want a retryable 404 that cools nothing, naming gemini-3.8-flash-high", model, err)
		}
		if len(c.events) != 0 {
			t.Errorf("%s: sent %d events", model, len(c.events))
		}
	}
	if generated != 0 {
		t.Errorf("asked Antigravity to generate %d times for a retired model", generated)
	}

	req := llm.Request{Model: "gemini-3.8-flash-high", Stream: true,
		Native: &llm.Native{Format: llm.FormatGeminiGenerate, Body: json.RawMessage(`{"contents":[{"role":"user","parts":[{"text":"hi"}]}]}`)}}
	if err := generateTo(context.Background(), sdk.Call{Account: account, Request: req}, &collect{}); err != nil || generated != 1 {
		t.Errorf("the replacement: err %v after %d upstream calls, want it answered", err, generated)
	}
}

func TestRetiredModelWithoutReplacement(t *testing.T) {
	clock := time.Now()
	useModelsClock(t, &clock)
	srv := agtest.New(t)
	srv.ModelsReply = `{"models":{"gemini-3.8-flash-high":{"displayName":"Gemini 3.8 Flash (High)"},"old-model":{"displayName":"Old"}},` +
		`"deprecatedModelIds":{"old-model":"not an object","models/older":{"newModelId":""},"gemini-3.8-flash-high":{"newModelId":"Gemini-3.8-Flash-High"}}}`
	ids, _ := modelIDs(t, srv, "bare", 0, "")
	if strings.Join(ids, ",") != "gemini-3.8-flash-high" {
		t.Fatalf("models %v, want only gemini-3.8-flash-high", ids)
	}
	for _, model := range []string{"old-model", "older"} {
		m := metaFor("bare", agtest.Project, srv.URL, model)
		if !m.Retired || m.ReplacedBy != "" {
			t.Errorf("%s: meta %+v, want retired with no replacement", model, m)
		}
	}
	e := retiredModel("old-model", "")
	if e.Message != `Antigravity retired model "old-model"` {
		t.Errorf("message %q", e.Message)
	}
}

const (
	termsBody = `{"error":{"code":403,"message":"This service has been disabled in this account for violation of Terms of Service. Please submit an appeal to continue using this product.","status":"PERMISSION_DENIED",` +
		`"details":[{"@type":"type.googleapis.com/google.rpc.ErrorInfo","reason":"TOS_VIOLATION","domain":"cloudcode-pa.googleapis.com","metadata":{"uiMessage":"true","appeal_url":"https://forms.gle/hGzM9MEUv2azZsrb9","appeal_url_link_text":"Submit Appeal"}}]}}`
	verifyBody = `{"error":{"code":403,"message":"Verify your account to continue.","status":"PERMISSION_DENIED","details":[{"@type":"type.googleapis.com/google.rpc.ErrorInfo","reason":"VALIDATION_REQUIRED","domain":"cloudcode-pa.googleapis.com",` +
		`"metadata":{"validation_error_message":"Verify your account to continue.","validation_url_link_text":"Verify your account","validation_url":"https://accounts.google.com/signin/continue?sarp=1&scc=1&continue=https://developers.google.com/gemini-code-assist/auth/auth_success_gemini&plt=AKgnsbtExampleOnly","validation_learn_more_link_text":"Learn more","validation_learn_more_url":"https://support.google.com/accounts?p=al_alert"}},` +
		`{"@type":"type.googleapis.com/google.rpc.Help","links":[]}]}}`
)

func TestAccountBlocks(t *testing.T) {
	contactSupport := func(reason string) string {
		return `{"error":{"code":403,"message":"Your account was blocked.","status":"PERMISSION_DENIED","details":[{"@type":"type.googleapis.com/google.rpc.ErrorInfo","reason":"` + reason +
			`","metadata":{"uiMessage":"true","appeal_url":"https://support.google.com/appeal"}}]}}`
	}
	for _, c := range []struct {
		name, body, code, providerCode, message string
	}{
		{"terms of service", termsBody, llm.CodeAccountClosed, "TOS_VIOLATION",
			"This service has been disabled in this account for violation of Terms of Service. Please submit an appeal to continue using this product. (appeal: https://forms.gle/hGzM9MEUv2azZsrb9)"},
		{"terms, contact support", contactSupport("TOS_VIOLATION_CONTACT_SUPPORT"), llm.CodeAccountClosed, "TOS_VIOLATION_CONTACT_SUPPORT",
			"Your account was blocked. (appeal: https://support.google.com/appeal)"},
		{"workspace terms", contactSupport("WORKSPACE_TOS_VIOLATION_CONTACT_SUPPORT"), llm.CodeAccountClosed, "WORKSPACE_TOS_VIOLATION_CONTACT_SUPPORT",
			"Your account was blocked. (appeal: https://support.google.com/appeal)"},
		{"verification, link carrying a sign-in token", verifyBody, llm.CodePermission, "VALIDATION_REQUIRED",
			"Verify your account to continue. (learn more: https://support.google.com/accounts?p=al_alert)"},
		{"verification as recorded, no learn-more link", `{"error":{"code":403,"message":"Verify your account to continue.","status":"PERMISSION_DENIED","details":[{"@type":"type.googleapis.com/google.rpc.ErrorInfo","reason":"VALIDATION_REQUIRED","domain":"cloudcode-pa.googleapis.com",` +
			`"metadata":{"validation_url":"https://accounts.google.com/signin/continue?sarp=1&scc=1&continue=https://developers.google.com/gemini-code-assist/auth/auth_success_gemini&plt=AKgnsbtExampleOnly","validation_url_link_text":"Verify your account"}}]}}`,
			llm.CodePermission, "VALIDATION_REQUIRED", "Verify your account to continue. (open Antigravity signed in to this account to verify it)"},
		{"verification, only a learn-more link", `{"error":{"code":403,"message":"Verify your account to continue.","status":"PERMISSION_DENIED","details":[{"@type":"type.googleapis.com/google.rpc.ErrorInfo","reason":"VALIDATION_REQUIRED",` +
			`"metadata":{"validation_learn_more_url":"https://support.google.com/accounts?p=al_alert"}}]}}`,
			llm.CodePermission, "VALIDATION_REQUIRED", "Verify your account to continue. (learn more: https://support.google.com/accounts?p=al_alert)"},
		{"verification, plain link", strings.Replace(verifyBody, "https://accounts.google.com/signin/continue?sarp=1&scc=1&continue=https://developers.google.com/gemini-code-assist/auth/auth_success_gemini&plt=AKgnsbtExampleOnly", "https://accounts.google.com/verify", 1),
			llm.CodePermission, "VALIDATION_REQUIRED", "Verify your account to continue. (verify: https://accounts.google.com/verify)"},
		{"plain 403", `{"error":{"code":403,"message":"The caller does not have permission","status":"PERMISSION_DENIED"}}`, llm.CodePermission, "PERMISSION_DENIED",
			"The caller does not have permission"},
	} {
		e := sdk.StatusError(http.StatusForbidden, http.Header{}, []byte(c.body), statusOptions("m"))
		if e.Code != c.code || e.Scope != llm.ScopeCredential || !e.Retryable || e.ProviderCode != c.providerCode || e.Message != c.message {
			t.Errorf("%s: %+v, want %s on the account (%s) saying %q", c.name, e, c.code, c.providerCode, c.message)
		}
		_, err := streamReply(t, "data: "+c.body+"\n\n")
		var se *llm.Error
		if !errors.As(err, &se) || se.Code != c.code || se.Scope != llm.ScopeCredential || !se.Retryable || se.Message != c.message {
			t.Errorf("%s in a 200 stream: %+v, want %s", c.name, err, c.code)
		}
	}
}

func TestBlockLinkKeptWhenTheMessageIsLong(t *testing.T) {
	got := withLink(strings.Repeat("blocked ", 60), "appeal", "https://forms.gle/x")
	if !strings.HasSuffix(got, "... (appeal: https://forms.gle/x)") || len([]rune(got)) != maxReasonWithLink {
		t.Errorf("long reason gave %q (%d runes)", got, len([]rune(got)))
	}
	for _, link := range []string{"", "http://forms.gle/x", "javascript:alert(1)", "https://a b", "https:nohost", "https:///path", "https://forms.gle/" + strings.Repeat("x", 220)} {
		if got := withLink("blocked", "appeal", link); got != "blocked" {
			t.Errorf("link %q gave %q, want no link", link, got)
		}
	}
}

func unaryReply(t *testing.T, body string) ([]llm.Event, error) {
	t.Helper()
	srv := agtest.New(t)
	srv.Generate = func(w http.ResponseWriter, r *http.Request, upstream agtest.Request) {
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, body)
	}
	access, refresh := srv.Grant()
	account := protocol.Account{ID: "unary", Settings: srv.Settings(), Credential: signedIn(access, refresh)}
	req := llm.Request{Model: "gemini-2.5-flash",
		Native: &llm.Native{Format: llm.FormatGeminiGenerate, Body: json.RawMessage(`{"contents":[{"role":"user","parts":[{"text":"hi"}]}]}`)}}
	var c collect
	err := generateTo(context.Background(), sdk.Call{Account: account, Request: req}, &c)
	return c.events, err
}

func noticeFrame(text string) string {
	t, _ := json.Marshal(text)
	return `{"response": {"candidates": [{"content": {"parts": [{"text": ` + string(t) + `}]}}]}}`
}

func TestNoticesAreErrors(t *testing.T) {
	retired := "Gemini 3.5 Flash is no longer available. Please switch to Gemini 3.7 Flash in the latest version of Antigravity."
	restricted := "Request is blocked due to the account restrictions for Prohibited Use Policy (PUP) violations. If you think this was an error, [send feedback](https://aistudio.google.com/docs/troubleshooting)."
	for _, c := range []struct {
		name, text, code, scope string
		status                  int
	}{
		{"retired model", retired, llm.CodeUnsupported, llm.ScopeCredential, http.StatusNotFound},
		{"retired model, no version hint", "Claude Sonnet 4.6 is no longer available. Please switch to Claude Sonnet 5.5.", llm.CodeUnsupported, llm.ScopeCredential, http.StatusNotFound},
		{"restricted account", restricted, llm.CodePermission, llm.ScopeModel, http.StatusForbidden},
	} {
		for _, via := range []string{"stream", "unary"} {
			var events []llm.Event
			var err error
			if via == "stream" {
				events, err = streamReply(t, "data: "+noticeFrame(c.text)+"\n\n")
			} else {
				events, err = unaryReply(t, noticeFrame(c.text))
			}
			var e *llm.Error
			if !errors.As(err, &e) || e.Code != c.code || e.Scope != c.scope || e.Status != c.status || !e.Retryable || e.Message != c.text {
				t.Errorf("%s (%s): err %+v, want a retryable %s on the %s saying Google's text", c.name, via, err, c.code, c.scope)
			}
			if len(events) != 0 {
				t.Errorf("%s (%s): sent %d events, want none", c.name, via, len(events))
			}
		}
	}
}

func TestNoticeTextInAnAnswerIsKept(t *testing.T) {
	answer := "X is no longer available. Please switch to Y."
	streams := map[string]string{
		"more frames follow": "data: " + noticeFrame(answer) + "\n\n" +
			`data: {"response":{"candidates":[{"content":{"role":"model","parts":[{"text":" Done."}]},"finishReason":"STOP"}]}}` + "\n\n",
		"finished in one frame": `data: {"response":{"candidates":[{"content":{"role":"model","parts":[{"text":` + strconvQuote(answer) + `}]},"finishReason":"STOP"}]}}` + "\n\n",
	}
	for name, body := range streams {
		events, err := streamReply(t, body)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		var text string
		for _, ev := range events {
			if ev.Type == llm.EventTextDelta {
				text += ev.Delta
			}
		}
		if !strings.HasPrefix(text, answer) {
			t.Errorf("%s: text %q, want the answer kept", name, text)
		}
	}
	unary := `{"response":{"candidates":[{"content":{"role":"model","parts":[{"text":` + strconvQuote(answer) + `}]},"finishReason":"STOP"}]}}`
	if _, err := unaryReply(t, unary); err != nil {
		t.Errorf("a finished unary answer naming a retired model: %v", err)
	}
}

func strconvQuote(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

func TestOverloadRetriedOnceOnTheSameAccount(t *testing.T) {
	old := overloadPause
	overloadPause = 0
	t.Cleanup(func() { overloadPause = old })
	overloaded := func(w http.ResponseWriter) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusServiceUnavailable)
		io.WriteString(w, `{"error":{"code":503,"message":"No capacity available for model on the server","status":"UNAVAILABLE"}}`)
	}
	overloadFrame := `data: {"error":{"code":503,"message":"No capacity available","status":"UNAVAILABLE"}}` + "\n\n"
	text := `data: {"response":{"candidates":[{"content":{"role":"model","parts":[{"text":"Hel"}]}}]}}` + "\n\n"
	for _, c := range []struct {
		name    string
		replies []func(w http.ResponseWriter)
		calls   int
		code    string
	}{
		{"503 then an answer", []func(http.ResponseWriter){overloaded, answerHello}, 2, ""},
		{"503 twice", []func(http.ResponseWriter){overloaded, overloaded, answerHello}, 2, llm.CodeUnavailable},
		{"503 frame first, then an answer", []func(http.ResponseWriter){sse(overloadFrame), answerHello}, 2, ""},
		{"503 frame after output", []func(http.ResponseWriter){sse(text + overloadFrame), answerHello}, 1, llm.CodeUnavailable},
		{"503 asking for a long wait", []func(http.ResponseWriter){func(w http.ResponseWriter) { w.Header().Set("Retry-After", "30"); overloaded(w) }, answerHello}, 1, llm.CodeUnavailable},
		{"429", []func(http.ResponseWriter){func(w http.ResponseWriter) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusTooManyRequests)
			io.WriteString(w, `{"error":{"code":429,"message":"Rate limited.","status":"RESOURCE_EXHAUSTED"}}`)
		}, answerHello}, 1, llm.CodeRateLimit},
		{"500", []func(http.ResponseWriter){func(w http.ResponseWriter) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusInternalServerError)
			io.WriteString(w, `{"error":{"code":500,"message":"Internal error encountered.","status":"INTERNAL"}}`)
		}, answerHello}, 1, llm.CodeUpstream},
		{"account blocked", []func(http.ResponseWriter){func(w http.ResponseWriter) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusForbidden)
			io.WriteString(w, termsBody)
		}, answerHello}, 1, llm.CodeAccountClosed},
	} {
		srv := agtest.New(t)
		calls := 0
		srv.Generate = func(w http.ResponseWriter, r *http.Request, req agtest.Request) {
			c.replies[min(calls, len(c.replies)-1)](w)
			calls++
		}
		access, refresh := srv.Grant()
		account := protocol.Account{ID: "overload", Settings: srv.Settings(), Credential: signedIn(access, refresh)}
		req := llm.Request{Model: "gemini-2.5-flash", Stream: true,
			Native: &llm.Native{Format: llm.FormatGeminiGenerate, Body: json.RawMessage(`{"contents":[{"role":"user","parts":[{"text":"hi"}]}]}`)}}
		var got collect
		err := generateTo(context.Background(), sdk.Call{Account: account, Request: req}, &got)
		code := ""
		if e := asLLMError(err); e != nil {
			code = e.Code
		} else if err != nil {
			code = err.Error()
		}
		if calls != c.calls || code != c.code {
			t.Errorf("%s: %d upstream calls ending in %q, want %d ending in %q", c.name, calls, code, c.calls, c.code)
		}
	}
}

func answerHello(w http.ResponseWriter) { agtest.StreamText(w, "Hel", "lo") }

func sse(body string) func(http.ResponseWriter) {
	return func(w http.ResponseWriter) {
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, body)
	}
}

func TestOverloadRetryWaitsAsAsked(t *testing.T) {
	oldPause, oldMax := overloadPause, maxOverloadPause
	t.Cleanup(func() { overloadPause, maxOverloadPause = oldPause, oldMax })
	srv := agtest.New(t)
	var calls []time.Time
	srv.Generate = func(w http.ResponseWriter, r *http.Request, req agtest.Request) {
		calls = append(calls, time.Now())
		if len(calls) == 1 {
			w.Header().Set("Retry-After", "1")
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusServiceUnavailable)
			io.WriteString(w, `{"error":{"code":503,"message":"No capacity available","status":"UNAVAILABLE"}}`)
			return
		}
		answerHello(w)
	}
	access, refresh := srv.Grant()
	account := protocol.Account{ID: "wait", Settings: srv.Settings(), Credential: signedIn(access, refresh)}
	req := llm.Request{Model: "gemini-2.5-flash", Stream: true,
		Native: &llm.Native{Format: llm.FormatGeminiGenerate, Body: json.RawMessage(`{"contents":[{"role":"user","parts":[{"text":"hi"}]}]}`)}}

	overloadPause, maxOverloadPause = 0, 2*time.Second
	if err := generateTo(context.Background(), sdk.Call{Account: account, Request: req}, &collect{}); err != nil || len(calls) != 2 {
		t.Fatalf("err %v after %d calls, want an answer after 2", err, len(calls))
	}
	if gap := calls[1].Sub(calls[0]); gap < 900*time.Millisecond {
		t.Errorf("retried after %s, want the 1 s Retry-After", gap)
	}

	calls = nil
	overloadPause, maxOverloadPause = 10*time.Second, 10*time.Second
	srv.Generate = func(w http.ResponseWriter, r *http.Request, req agtest.Request) {
		calls = append(calls, time.Now())
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusServiceUnavailable)
		io.WriteString(w, `{"error":{"code":503,"message":"No capacity available","status":"UNAVAILABLE"}}`)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	start := time.Now()
	err := generateTo(ctx, sdk.Call{Account: account, Request: req}, &collect{})
	if !errors.Is(err, context.DeadlineExceeded) || len(calls) != 1 || time.Since(start) > 5*time.Second {
		t.Errorf("cancelled during the pause: err %v after %d calls in %s, want the context's error after 1", err, len(calls), time.Since(start))
	}
}

func TestRetiredImageModelNamesItsReplacement(t *testing.T) {
	ext, srv, acct := imageTestExtension(t)
	srv.ModelsReply = `{"models":{"gemini-3.1-flash-image":{"displayName":"Gemini 3.1 Flash Image"}},"imageGenerationModelIds":["gemini-3.1-flash-image"],` +
		`"deprecatedModelIds":{"gemini-2.5-flash-image":{"newModelId":"gemini-3.1-flash-image"}}}`
	if _, err := ext.Models(context.Background(), acct); err != nil {
		t.Fatal(err)
	}
	events := imageEvents(t, ext, acct, "gemini-2.5-flash-image", llm.FormatOpenAIImagesGenerations, `{"model":"gemini-2.5-flash-image","prompt":"a lighthouse"}`)
	if len(events) != 1 || events[0].Error == nil || events[0].Error.Code != llm.CodeUnsupported || events[0].Error.Status != http.StatusNotFound ||
		!strings.Contains(events[0].Error.Message, `"gemini-3.1-flash-image"`) {
		t.Fatalf("events %+v, want one 404 naming gemini-3.1-flash-image", events)
	}
	for _, r := range srv.Requests() {
		if r.Path == "/v1internal:generateContent" {
			t.Errorf("asked Antigravity to generate an image with a retired model")
		}
	}
}
