package e2e

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/next/extensions/devin/devintest"
	"github.com/stdotwork/pluxy/next/internal/testenv"
)

const (
	captureKeyA = "sk-capture-a-e2e-51c9d0"
	captureKeyB = "sk-capture-b-e2e-8e27aa"
)

type captureUpstream struct {
	*httptest.Server
	refuse bool
	gate   chan struct{}
	mu     sync.Mutex
	bodies []string
}

const captureOK = `{"id":"chatcmpl-cap","object":"chat.completion","created":1700000003,"model":"gpt-cap",` +
	`"choices":[{"index":0,"message":{"role":"assistant","content":"captured reply"},"finish_reason":"stop"}]}`

const captureChunks = 20000

func captureChunk(i int) string {
	return fmt.Sprintf(`data: {"id":"chatcmpl-big","object":"chat.completion.chunk","created":1,"model":"gpt-cap",`+
		`"choices":[{"index":0,"delta":{"content":"m-%05d "},"finish_reason":null}]}`+"\n\n", i)
}

func newCaptureUpstream(t *testing.T, refuse bool) *captureUpstream {
	u := &captureUpstream{refuse: refuse, gate: make(chan struct{})}
	u.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/chat/completions" {
			http.NotFound(w, r)
			return
		}
		b, _ := io.ReadAll(r.Body)
		u.mu.Lock()
		u.bodies = append(u.bodies, string(b))
		u.mu.Unlock()
		w.Header().Set("X-Echo", r.Header.Get("X-Gateway-Key"))
		switch {
		case u.refuse:
			msg, _ := json.Marshal("rate limited for " + r.Header.Get("Authorization") + " and " + r.Header.Get("X-Gateway-Key"))
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusTooManyRequests)
			io.WriteString(w, `{"error":{"message":`+string(msg)+`,"type":"rate_limit","code":"rate_limit_exceeded"}}`)
		case strings.Contains(string(b), "gate-stream"):
			w.Header().Set("Content-Type", "text/event-stream")
			key := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
			event := func(content, finish string) string {
				return `data: {"id":"chatcmpl-gate","object":"chat.completion.chunk","created":1,"model":"gpt-cap",` +
					`"choices":[{"index":0,"delta":{"content":"` + content + `"},"finish_reason":` + finish + `}]}` + "\n\n"
			}
			io.WriteString(w, event("first-event "+key+" visible", "null"))
			w.(http.Flusher).Flush()
			select {
			case <-u.gate:
			case <-time.After(30 * time.Second):
			}
			io.WriteString(w, event("second-event", "null")+event("", `"stop"`)+"data: [DONE]\n\n")
		case strings.Contains(string(b), `"stream":true`):
			w.Header().Set("Content-Type", "text/event-stream")
			key := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
			first := `data: {"id":"chatcmpl-big","object":"chat.completion.chunk","created":1,"model":"gpt-cap","choices":[{"index":0,"delta":{"content":"`
			first += strings.Repeat("x", 32<<10-8-len(first)) + key + `"},"finish_reason":null}]}` + "\n\n"
			io.WriteString(w, first)
			for i := range captureChunks {
				io.WriteString(w, captureChunk(i))
			}
			io.WriteString(w, `data: {"id":"chatcmpl-big","object":"chat.completion.chunk","created":1,"model":"gpt-cap","choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`+"\n\ndata: [DONE]\n\n")
		default:
			w.Header().Set("Content-Type", "application/json")
			io.WriteString(w, captureOK)
		}
	}))
	t.Cleanup(u.Close)
	return u
}

func (u *captureUpstream) received() []string {
	u.mu.Lock()
	defer u.mu.Unlock()
	return append([]string(nil), u.bodies...)
}

func tapPackage(t *testing.T, id, inner string) (string, func() []string) {
	t.Helper()
	dir := t.TempDir()
	for name, from := range map[string]string{testenv.Exe("frametap"): filepath.Join(binDir, testenv.Exe("frametap")), testenv.Exe("inner"): inner} {
		b, err := os.ReadFile(from)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), b, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	b, _ := json.Marshal(map[string]any{"manifest_version": 0, "id": id, "version": "0.1.0", "protocol": []int{0},
		"programs": map[string]string{runtime.GOOS + "/" + runtime.GOARCH: testenv.Exe("frametap")}})
	manifest := filepath.Join(dir, "pluxy-extension.json")
	if err := os.WriteFile(manifest, b, 0o644); err != nil {
		t.Fatal(err)
	}
	return manifest, func() []string {
		b, _ := os.ReadFile(filepath.Join(dir, "frames.log"))
		if len(b) == 0 {
			return nil
		}
		return strings.Split(strings.TrimSpace(string(b)), "\n")
	}
}

func sections(text, title string) []string {
	parts := strings.Split(text, "=== "+title+" ===\n")
	var out []string
	for _, p := range parts[1:] {
		if i := strings.Index(p, "\n=== "); i >= 0 {
			p = p[:i]
		}
		out = append(out, p)
	}
	return out
}

func TestUpstreamCapture(t *testing.T) {
	t.Parallel()
	refusing, serving := newCaptureUpstream(t, true), newCaptureUpstream(t, false)
	proxy := newHTTPProxy(t, true)
	manifest, frames := tapPackage(t, "pluxy/openai-compatible", filepath.Join(binDir, testenv.Exe("openai-compatible")))
	headers := map[string]string{"X-Gateway-Key": gatewayKey, "X-Plain": "plain-header-value"}
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.json")
	b, _ := json.Marshal(map[string]any{
		"listen":         "127.0.0.1:0",
		"client_keys":    []string{clientKey},
		"management_key": managementKeyHash,
		"routing":        map[string]any{"strategy": "fill-first"},
		"extension": map[string]any{
			"manifest": manifest,
			"accounts": []any{
				map[string]any{"id": "cap-a", "headers": headers, "settings": map[string]any{"base_url": refusing.URL + "/v1"},
					"credential": map[string]any{"kind": "api_key", "api_key": captureKeyA}},
				map[string]any{"id": "cap-b", "headers": headers, "proxy_url": proxy.URL("http"),
					"settings":   map[string]any{"base_url": "http://" + net.JoinHostPort(proxiedHost, port(t, serving.URL)) + "/v1"},
					"credential": map[string]any{"kind": "api_key", "api_key": captureKeyB}},
			},
		},
	})
	os.WriteFile(cfgPath, b, 0o600)
	base, _ := runCoreFile(t, cfgPath, noWatch...)
	c := &mcore{base: base, path: cfgPath}
	if code, b := mcall(t, base, managementKey, http.MethodPost, "/models/refresh", nil); code != http.StatusOK {
		t.Fatalf("reading the model lists: %d %s", code, b)
	}
	secrets := []string{captureKeyA, captureKeyB, gatewayKey, proxyPassword, proxyUser + ":" + proxyPassword, clientKey, managementKey}
	send := func(pin, body string) (int, string, string) {
		t.Helper()
		req, _ := http.NewRequest(http.MethodPost, base+"/v1/chat/completions", strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+clientKey)
		if pin != "" {
			req.Header.Set("X-Pluxy-Account", pin)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		reply, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, resp.Header.Get("X-CPA-TRACE-ID"), string(reply)
	}
	plain := func(model string) string {
		return `{"model":"` + model + `","messages":[{"role":"user","content":"capture me"}]}`
	}
	since := func(n int) []string { return frames()[n:] }
	byCall := func(lines []string) [][]string {
		var order []string
		calls := map[string][]string{}
		for _, l := range lines {
			n, rest, _ := strings.Cut(l, " ")
			if calls[n] == nil {
				order = append(order, n)
			}
			calls[n] = append(calls[n], rest)
		}
		out := make([][]string, len(order))
		for i, n := range order {
			out[i] = calls[n]
		}
		return out
	}

	start := len(frames())
	if code, _, reply := send("cap-a", plain("gpt-cap-1")); code != http.StatusTooManyRequests {
		t.Fatalf("pinned to the refusing account: %d %s", code, reply)
	}
	if code, _, reply := send("", plain("gpt-cap-2")); code != http.StatusOK {
		t.Fatalf("with a retry: %d %s", code, reply)
	}
	l := c.errorLogs(t)
	if len(l.Files) != 1 {
		t.Fatalf("error logs: %+v", l)
	}
	text := c.download(t, "/request-error-logs/"+l.Files[0].Name)
	if !strings.Contains(text, "Status: 429") || strings.Contains(text, "=== UPSTREAM") {
		t.Errorf("error log with request-log off:\n%s", text)
	}
	off := since(start)
	generates := 0
	for _, call := range byCall(off) {
		for _, f := range call {
			if f == "core generate capture=false" {
				generates++
			}
			if strings.Contains(f, "capture=true") || f == "ext diagnostic" {
				t.Errorf("with request-log off, a frame %q crossed the socket", f)
			}
		}
	}
	if generates != 3 {
		t.Errorf("with request-log off: %d generate calls, want 3; frames %q", generates, off)
	}

	c.expect(t, http.StatusOK, http.MethodPatch, "/settings", `{"logs": {"request_log": true}}`)
	start = len(frames())
	bodiesA, bodiesB := len(refusing.received()), len(serving.received())
	code, trace, reply := send("", plain("gpt-cap-3"))
	if code != http.StatusOK || trace == "" || !strings.Contains(reply, "captured reply") {
		t.Fatalf("logged request: %d %q %s", code, trace, reply)
	}
	text = c.download(t, "/request-log-by-id/"+trace)
	wantNoSecrets(t, "the request log", text, secrets...)
	reqs, resps := sections(text, "UPSTREAM REQUEST"), sections(text, "UPSTREAM RESPONSE")
	if len(reqs) != 2 || len(resps) != 2 {
		t.Fatalf("%d upstream requests and %d responses logged, want 2 and 2:\n%s", len(reqs), len(resps), text)
	}
	sentA, sentB := refusing.received()[bodiesA:], serving.received()[bodiesB:]
	if len(sentA) != 1 || len(sentB) != 1 {
		t.Fatalf("the upstreams got %d and %d requests, want 1 and 1", len(sentA), len(sentB))
	}
	for _, got := range []string{sentA[0], sentB[0]} {
		var req struct {
			Model    string `json:"model"`
			Messages []struct {
				Role    string `json:"role"`
				Content string `json:"content"`
			} `json:"messages"`
		}
		if err := json.Unmarshal([]byte(got), &req); err != nil || req.Model != "gpt-cap-3" ||
			len(req.Messages) != 1 || req.Messages[0].Role != "user" || req.Messages[0].Content != "capture me" {
			t.Errorf("an upstream got %q (%v), want model gpt-cap-3 and one user message \"capture me\"", got, err)
		}
	}
	for i, want := range []struct {
		account, url, body, status, reply string
	}{
		{"cap-a", refusing.URL + "/v1/chat/completions", sentA[0], "Status: 429", ""},
		{"cap-b", "http://" + net.JoinHostPort(proxiedHost, port(t, serving.URL)) + "/v1/chat/completions", sentB[0], "Status: 200", captureOK},
	} {
		for _, s := range []string{"Account: " + want.account, "URL: " + want.url, "Method: POST", "Authorization: Bearer [redacted]",
			"X-Gateway-Key: [redacted]", "X-Plain: plain-header-value", want.body} {
			if !strings.Contains(reqs[i], s) {
				t.Errorf("upstream request %d lacks %q:\n%s", i+1, s, reqs[i])
			}
		}
		for _, s := range []string{want.status, want.reply} {
			if !strings.Contains(resps[i], s) {
				t.Errorf("upstream response %d lacks %q:\n%s", i+1, s, resps[i])
			}
		}
	}
	if !strings.Contains(resps[0], "rate limited for") {
		t.Errorf("the refusal's body is not logged:\n%s", resps[0])
	}
	if i := strings.Index(text, "=== UPSTREAM REQUEST ==="); i < strings.Index(text, "=== REQUEST BODY ===") || i > strings.Index(text, "=== RESPONSE ===") {
		t.Errorf("upstream sections are not between the client's request and its reply:\n%s", text)
	}
	on := since(start)
	calls, diagnostics := 0, 0
	for _, call := range byCall(on) {
		if call[0] != "core generate capture=true" {
			continue
		}
		calls++
		for i, f := range call {
			if f != "ext diagnostic" {
				continue
			}
			diagnostics++
			if i+1 == len(call) || call[i+1] != "ext error" && call[i+1] != "ext finish" {
				t.Errorf("a diagnostic frame not followed by the terminal event: %q", call)
			}
		}
	}
	if calls != 2 || diagnostics != 2 {
		t.Errorf("with request-log on: %d captured calls and %d diagnostic frames, want 2 and 2; frames %q", calls, diagnostics, on)
	}

	code, trace, reply = send("cap-b", `{"model":"gpt-cap","stream":true,"messages":[{"role":"user","content":"stream it"}]}`)
	if code != http.StatusOK || !strings.Contains(reply, fmt.Sprintf("m-%05d", captureChunks-1)) {
		t.Fatalf("streamed request: %d %q", code, trace)
	}
	text = c.download(t, "/request-log-by-id/"+trace)
	if len(text) >= 2<<20 {
		t.Errorf("the streamed request's log is %d bytes, want under 2 MiB", len(text))
	}
	resps = sections(text, "UPSTREAM RESPONSE")
	if len(resps) != 1 {
		t.Fatalf("%d upstream responses logged, want 1:\n%.4000s", len(resps), text)
	}
	r := resps[0]
	if !strings.Contains(r, `data: {"id":"chatcmpl-big"`) ||
		!strings.Contains(r, "Content-Type: text/event-stream") || !strings.Contains(r, captureChunk(captureChunks-1)) ||
		!strings.Contains(r, "data: [DONE]") || !strings.Contains(r, " bytes not logged ...]") ||
		strings.Contains(r, fmt.Sprintf("m-%05d", captureChunks/2)) {
		t.Errorf("the streamed upstream response is not its start and end:\n%.2000s\n...\n%s", r, r[max(0, len(r)-2000):])
	}
	if len(r) > 200<<10 {
		t.Errorf("the streamed upstream response's section is %d bytes", len(r))
	}
	wantNoSecrets(t, "the streamed request's log", text, append(secrets, captureKeyB[:12])...)

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, base+"/v1/chat/completions",
		strings.NewReader(`{"model":"gpt-cap","stream":true,"messages":[{"role":"user","content":"gate-stream"}]}`))
	req.Header.Set("Authorization", "Bearer "+clientKey)
	req.Header.Set("X-Pluxy-Account", "cap-b")
	var (
		resp *http.Response
		br   *bufio.Reader
		got  strings.Builder
	)
	firstRead := make(chan error, 1)
	go func() {
		var err error
		if resp, err = http.DefaultClient.Do(req); err != nil {
			firstRead <- err
			return
		}
		br = bufio.NewReader(resp.Body)
		for !strings.Contains(got.String(), "first-event") {
			line, err := br.ReadString('\n')
			got.WriteString(line)
			if err != nil {
				firstRead <- err
				return
			}
		}
		firstRead <- nil
	}()
	select {
	case err := <-firstRead:
		if err != nil {
			t.Fatalf("reading the first event: %v; got %q", err, got.String())
		}
	case <-time.After(8 * time.Second):
		cancel()
		close(serving.gate)
		t.Fatal("the first event did not reach the client while the upstream held the rest back")
	}
	defer resp.Body.Close()
	trace = resp.Header.Get("X-CPA-TRACE-ID")
	close(serving.gate)
	rest, err := io.ReadAll(br)
	if err != nil {
		t.Fatalf("reading the rest of the stream: %v", err)
	}
	streamed := got.String() + string(rest)
	last := -1
	for _, want := range []string{"first-event", "second-event", `"finish_reason":"stop"`, "data: [DONE]"} {
		i := strings.Index(streamed, want)
		if i <= last {
			t.Errorf("%q is missing or out of order (at %d, after %d) in the stream:\n%s", want, i, last, streamed)
		}
		last = max(last, i)
	}
	text = c.download(t, "/request-log-by-id/"+trace)
	wantNoSecrets(t, "the gated stream's log", text, secrets...)
	resps = sections(text, "UPSTREAM RESPONSE")
	if len(resps) != 1 || !strings.Contains(resps[0], "first-event [redacted] visible") ||
		strings.Index(resps[0], "first-event") > strings.Index(resps[0], "second-event") ||
		!strings.Contains(resps[0], "data: [DONE]") || strings.Contains(resps[0], "not logged") {
		t.Errorf("the gated stream's upstream response is not logged whole:\n%v", resps)
	}
}

const cutSecret = "(q) [z] {x} !v? @j; #k: *9^ ~7|"

var cutMessage = strings.Repeat(cutSecret, (300<<10)/len(cutSecret))

func readLog(t *testing.T, dir, pattern string) string {
	t.Helper()
	var matches []string
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		matches, _ = filepath.Glob(filepath.Join(dir, "logs", pattern))
		for _, m := range matches {
			b, _ := os.ReadFile(m)
			if strings.Contains(string(b), " bytes not logged ...]") {
				return string(b)
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("no request log %s with a cut body among %v", pattern, matches)
		}
	}
}

func wantNoCutSecretPart(t *testing.T, text string) {
	t.Helper()
	reqs := sections(text, "UPSTREAM REQUEST")
	if len(reqs) == 0 {
		t.Fatalf("no upstream request in the log:\n%.2000s", text)
	}
	for _, r := range reqs {
		if !strings.Contains(r, " bytes not logged ...]") || !strings.Contains(r, "[redacted]") {
			t.Errorf("the upstream request body is not cut, or holds no redacted copy:\n%.2000s", r)
		}
		for i := 0; i+4 <= len(cutSecret); i++ {
			if j := strings.Index(r, cutSecret[i:i+4]); j >= 0 {
				t.Errorf("the upstream request keeps part of the config's client key beside its cut: %q",
					r[max(0, j-40):min(len(r), j+40)])
				break
			}
		}
	}
}

func TestUpstreamCaptureCutKeepsNoConfigSecretPart(t *testing.T) {
	t.Parallel()
	t.Run("request", func(t *testing.T) {
		serving := newCaptureUpstream(t, false)
		dir := t.TempDir()
		cfgPath := filepath.Join(dir, "config.json")
		b, _ := json.Marshal(map[string]any{
			"listen":         "127.0.0.1:0",
			"client_keys":    []string{clientKey, cutSecret},
			"management_key": managementKeyHash,
			"logs":           map[string]any{"request_log": true},
			"extension": map[string]any{
				"manifest": filepath.Join(binDir, "pluxy-extension.json"),
				"accounts": []any{map[string]any{"id": "cut", "settings": map[string]any{"base_url": serving.URL + "/v1"},
					"credential": map[string]any{"kind": "api_key", "api_key": captureKeyB}}},
			},
		})
		os.WriteFile(cfgPath, b, 0o600)
		base, _ := runCoreFile(t, cfgPath, noWatch...)
		body, _ := json.Marshal(map[string]any{"model": "gpt-cap", "messages": []any{map[string]any{"role": "user", "content": cutMessage}}})
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		resp := post(t, ctx, base, clientKey, string(body))
		reply, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK || !strings.Contains(string(reply), "captured reply") {
			t.Fatalf("request: %d %s", resp.StatusCode, reply)
		}
		if got := serving.received(); len(got) != 1 || !strings.Contains(got[0], cutSecret+cutSecret) {
			t.Fatalf("the upstream did not get the message")
		}
		wantNoCutSecretPart(t, readLog(t, dir, "v1-chat-completions-*.log"))
	})
	t.Run("websocket turn", func(t *testing.T) {
		u := newWSUpstream(t)
		dir := t.TempDir()
		cfgPath := filepath.Join(dir, "config.json")
		b, _ := json.Marshal(map[string]any{
			"listen":         "127.0.0.1:0",
			"client_keys":    []string{clientKey, cutSecret},
			"management_key": managementKeyHash,
			"logs":           map[string]any{"request_log": true},
			"extension": map[string]any{
				"manifest": filepath.Join(binDir, "codex", "pluxy-extension.json"),
				"accounts": []any{map[string]any{"id": "cut-ws", "models": []string{"gpt-test"},
					"settings":   map[string]any{"base_url": u.URL + "/v1", "websockets": false},
					"credential": map[string]any{"kind": "api_key", "api_key": "sk-ws-secret"}}},
			},
		})
		os.WriteFile(cfgPath, b, 0o600)
		base, _ := runCoreFile(t, cfgPath, noWatch...)
		conn := dialResponses(t, base)
		if m := wsTurn(t, conn, wsCreate(cutMessage, "")); m["type"] != "response.completed" {
			t.Fatalf("turn: %v", m)
		}
		if m := wsTurn(t, conn, wsCreate("after", "")); m["type"] != "response.completed" {
			t.Fatalf("second turn: %v", m)
		}
		wantNoCutSecretPart(t, readLog(t, dir, "v1-responses-*.log"))
	})
}

func TestUpstreamCaptureStoppedReadKeepsNoSecretStart(t *testing.T) {
	t.Parallel()
	const umlautKey = `p\u00e4sswort!Geheim-2024-xyz`
	for _, tc := range []struct {
		name, configKey, secret, spelled string
		in                               int
	}{
		{"credential", cutSecret, captureKeyB, captureKeyB, 10},
		{"config secret", cutSecret, cutSecret, cutSecret, 10},
		{"config secret in escapes", "pässwort!Geheim-2024-xyz", "pässwort!Geheim-2024-xyz", umlautKey, 16},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const mark = "MARK repeated "
			prefix := `{"error":{"type":"rate_limit","message":"`
			fill := func(n int) string { return strings.Repeat("x ", n/2+1)[:n] }
			reply := prefix + fill(1<<20-len(prefix)-len(mark)-tc.in) + mark + tc.spelled + fill(1<<20) + `"}}`
			up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusTooManyRequests)
				io.WriteString(w, reply)
			}))
			t.Cleanup(up.Close)
			dir := t.TempDir()
			cfgPath := filepath.Join(dir, "config.json")
			b, _ := json.Marshal(map[string]any{
				"listen":         "127.0.0.1:0",
				"client_keys":    []string{clientKey, tc.configKey},
				"management_key": managementKeyHash,
				"logs":           map[string]any{"request_log": true},
				"extension": map[string]any{
					"manifest": filepath.Join(binDir, "pluxy-extension.json"),
					"accounts": []any{map[string]any{"id": "stop", "settings": map[string]any{"base_url": up.URL + "/v1"},
						"credential": map[string]any{"kind": "api_key", "api_key": captureKeyB}}},
				},
			})
			os.WriteFile(cfgPath, b, 0o600)
			base, _ := runCoreFile(t, cfgPath, noWatch...)
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			resp := post(t, ctx, base, clientKey, `{"model":"gpt-cap","messages":[{"role":"user","content":"hi"}]}`)
			io.Copy(io.Discard, resp.Body)
			resp.Body.Close()
			if resp.StatusCode != http.StatusTooManyRequests {
				t.Fatalf("status %d, want the upstream's 429", resp.StatusCode)
			}
			text := readLog(t, dir, "v1-chat-completions-*.log")
			resps := sections(text, "UPSTREAM RESPONSE")
			if len(resps) == 0 {
				t.Fatalf("no upstream response in the log:\n%.2000s", text)
			}
			for _, r := range resps {
				if !strings.Contains(r, "Status: 429") || !strings.Contains(r, fill(64)) {
					t.Errorf("the upstream response is not the error with its body:\n%.2000s", r)
				}
			parts:
				for _, s := range []string{tc.secret, tc.spelled} {
					for i := 0; i+4 <= len(s); i++ {
						if j := strings.Index(r, s[i:i+4]); j >= 0 {
							t.Errorf("the upstream response keeps part of the secret where the read stopped: %q",
								r[max(0, j-40):min(len(r), j+40)])
							break parts
						}
					}
				}
			}
		})
	}
}

func TestUpstreamCaptureDevinReplyLoggedWhole(t *testing.T) {
	t.Parallel()
	srv := devintest.New(t)
	srv.Chat = func(w http.ResponseWriter, r *http.Request, _ devintest.Request) {
		devintest.Stream(w, r, 300*time.Millisecond, devintest.Text("devin-whole-"), devintest.Text("reply"),
			devintest.Usage(11, 7), devintest.End(""))
	}
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.json")
	b, _ := json.Marshal(map[string]any{
		"listen":         "127.0.0.1:0",
		"client_keys":    []string{clientKey},
		"management_key": "mgmt@probe.example-key",
		"logs":           map[string]any{"request_log": true},
		"extension": map[string]any{
			"manifest": filepath.Join(binDir, "devin", "pluxy-extension.json"),
			"accounts": []any{map[string]any{"id": "devin", "models": []string{"swe-2"}, "settings": json.RawMessage(srv.Settings()),
				"credential": map[string]any{"kind": "api_key", "api_key": srv.Token()}}},
		},
	})
	os.WriteFile(cfgPath, b, 0o600)
	base, _ := runCoreFile(t, cfgPath, noWatch...)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	resp := post(t, ctx, base, clientKey, `{"model":"swe-2","messages":[{"role":"user","content":"hi"}]}`)
	reply, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(reply), "devin-whole-") {
		t.Fatalf("request: %d %s", resp.StatusCode, reply)
	}
	matches := waitLogFiles(filepath.Join(dir, "logs", "v1-chat-completions-*.log"), 1)
	if len(matches) != 1 {
		t.Fatalf("request logs %v, want one", matches)
	}
	text, _ := os.ReadFile(matches[0])
	resps := sections(string(text), "UPSTREAM RESPONSE")
	if len(resps) != 1 || !strings.Contains(resps[0], "devin-whole-") || !strings.Contains(resps[0], "reply") ||
		strings.Contains(resps[0], "not read past here") {
		t.Errorf("the Devin reply is not logged whole:\n%v", resps)
	}
}
