package e2e

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/next/internal/hooks"
	"github.com/stdotwork/pluxy/next/internal/testenv"
	mgmt "github.com/stdotwork/pluxy/next/management"
)

const hookPackage = "pluxy-test/hooks"

const (
	gateBudget   = time.Second
	pastBudgetMS = 1500
)

type hookRequest struct {
	auth   string
	header http.Header
	body   string
}

type hookUpstream struct {
	*httptest.Server
	mu     sync.Mutex
	seen   []hookRequest
	hold   chan struct{}
	chunks int
}

func newHookUpstream(t *testing.T) *hookUpstream {
	t.Helper()
	u := &hookUpstream{chunks: 3}
	u.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v1/chat/completions" {
			http.NotFound(w, r)
			return
		}
		raw, _ := io.ReadAll(r.Body)
		u.mu.Lock()
		u.seen = append(u.seen, hookRequest{auth: r.Header.Get("Authorization"), header: r.Header.Clone(), body: string(raw)})
		hold, chunks := u.hold, u.chunks
		u.mu.Unlock()
		var req struct {
			Stream bool `json:"stream"`
		}
		_ = json.Unmarshal(raw, &req)
		const head = `"id":"chatcmpl-hook","object":"chat.completion.chunk","created":1700000000,"model":"gpt-test-upstream"`
		if !req.Stream {
			w.Header().Set("Content-Type", "application/json")
			io.WriteString(w, `{"id":"chatcmpl-hook","object":"chat.completion","created":1700000000,"model":"gpt-test-upstream",`+
				`"choices":[{"index":0,"message":{"role":"assistant","content":"Done."},"finish_reason":"stop"}],`+
				`"usage":{"prompt_tokens":3,"completion_tokens":2,"total_tokens":5}}`)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		f := w.(http.Flusher)
		send := func(s string) {
			fmt.Fprintf(w, "data: %s\n\n", s)
			f.Flush()
		}
		send(`{` + head + `,"choices":[{"index":0,"delta":{"role":"assistant","content":""},"finish_reason":null}]}`)
		for i := range chunks {
			send(fmt.Sprintf(`{%s,"choices":[{"index":0,"delta":{"content":"w%d "},"finish_reason":null}]}`, head, i))
			if i == 1 && hold != nil {
				select {
				case <-hold:
				case <-r.Context().Done():
					return
				case <-time.After(30 * time.Second):
					return
				}
			}
		}
		send(`{` + head + `,"choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`)
		send(`{` + head + `,"choices":[],"usage":{"prompt_tokens":9,"completion_tokens":3,"total_tokens":12}}`)
		send(`[DONE]`)
	}))
	t.Cleanup(u.Close)
	return u
}

func (u *hookUpstream) requests() []hookRequest {
	u.mu.Lock()
	defer u.mu.Unlock()
	return slices.Clone(u.seen)
}

func (u *hookUpstream) count() int { return len(u.requests()) }

type hookAccount struct {
	id, key  string
	priority int
}

func chatExtension(u *hookUpstream, accounts ...hookAccount) map[string]any {
	var list []any
	for _, a := range accounts {
		list = append(list, map[string]any{
			"id": a.id, "priority": a.priority, "models": []string{"gpt-test"},
			"settings":   map[string]any{"base_url": u.URL + "/v1"},
			"credential": map[string]any{"kind": "api_key", "api_key": a.key},
		})
	}
	return map[string]any{"manifest": filepath.Join(binDir, "pluxy-extension.json"), "accounts": list}
}

func oneChatAccount(u *hookUpstream) map[string]any {
	return chatExtension(u, hookAccount{id: "chat-1", key: "upstream-credential"})
}

type hookRig struct {
	t       *testing.T
	base    string
	env     []string
	logs    *coreLog
	logFile string
	pkgDir  string
	gen     int
}

func hookConfig(dir string, extension map[string]any) map[string]any {
	return map[string]any{
		"listen":          "127.0.0.1:0",
		"client_keys":     []string{clientKey},
		"management_key":  managementKeyHash,
		"credentials_dir": filepath.Join(dir, "credentials"),
		"packages":        map[string]any{"dir": filepath.Join(dir, "packages")},
		"extension":       extension,
	}
}

func startHookRig(t *testing.T, extension map[string]any) *hookRig {
	t.Helper()
	dir := t.TempDir()
	base, _, logs := runCoreArgs(t, hookConfig(dir, extension), noWatch...)
	r := &hookRig{t: t, base: base, logs: logs, logFile: filepath.Join(dir, "hook-calls.jsonl"), pkgDir: filepath.Join(dir, "packages"),
		env: []string{"PLUXY_URL=" + base, "PLUXY_MANAGEMENT_KEY=" + managementKey}}
	r.install()
	r.configure(nil)
	return r
}

func (r *hookRig) install() {
	r.t.Helper()
	cliEnv := append([]string{"HOME=" + r.t.TempDir(), "PATH=" + os.Getenv("PATH")}, r.env...)
	res := runCLIInAgreeing(r.t, binDir, cliEnv, "ext", "install", "./testhook")
	if res.code != 0 || !strings.Contains(res.stdout, hookPackage+" ") || !strings.Contains(res.stdout, "active") {
		r.t.Fatalf("installing the test hooks package: %s", res)
	}
	r.waitHooks()
}

func (r *hookRig) waitHooks() {
	r.t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for {
		if len(r.packageStatus().Hooks) > 0 {
			return
		}
		if time.Now().After(deadline) {
			r.t.Fatalf("GET /status lists no hooks of %s", hookPackage)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

var hookSettingDefaults = map[string]any{
	"gate_pass_sleep_ms": 0, "gate_pass_status": 0, "gate_refuse_sleep_ms": 0, "gate_refuse_status": 0,
	"replace_from": "", "replace_to": "", "skip_account": "", "header_name": "", "header_value": "", "tap_sleep_ms": 0,
}

func (r *hookRig) configure(values map[string]any) {
	r.t.Helper()
	r.gen++
	stamp := "cfg-" + strconv.Itoa(r.gen)
	all := map[string]any{"log_file": r.logFile, "gate_pass_message": stamp}
	for k, v := range hookSettingDefaults {
		all[k] = v
	}
	for k, v := range values {
		all[k] = v
	}
	var reply map[string]any
	if code := manage(r.t, r.base, "PATCH", "/extensions/"+hookPackage+"/config", map[string]any{"values": all}, &reply); code != http.StatusOK {
		r.t.Fatalf("PATCH settings %v: status %d %v", values, code, reply)
	}
	r.logs.waitFor(r.t, `"gate_pass_message":"`+stamp+`"`)
}

type hookLogEntry struct {
	Hook    string `json:"hook"`
	Request string `json:"request"`
	Events  int    `json:"events"`
	Account string `json:"account"`
}

func (r *hookRig) entries(hook string) []hookLogEntry {
	r.t.Helper()
	b, err := os.ReadFile(r.logFile)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		r.t.Fatal(err)
	}
	var out []hookLogEntry
	for _, line := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		if line == "" {
			continue
		}
		var e hookLogEntry
		if err := json.Unmarshal([]byte(line), &e); err != nil {
			r.t.Fatalf("log line %q: %v", line, err)
		}
		if hook == "" || e.Hook == hook {
			out = append(out, e)
		}
	}
	return out
}

func (r *hookRig) packageStatus() hooks.PackageStatus {
	r.t.Helper()
	var st mgmt.Status
	if code := manage(r.t, r.base, "GET", "/status", nil, &st); code != http.StatusOK {
		r.t.Fatalf("GET /status: %d", code)
	}
	for _, p := range st.Hooks {
		if p.Package == hookPackage {
			return p
		}
	}
	return hooks.PackageStatus{}
}

func (r *hookRig) hook(id string) hooks.HookStatus {
	r.t.Helper()
	for _, h := range r.packageStatus().Hooks {
		if h.Hook == id {
			return h
		}
	}
	r.t.Fatalf("GET /status has no hook %s of %s", id, hookPackage)
	return hooks.HookStatus{}
}

func (r *hookRig) cliRow(id string) []string {
	r.t.Helper()
	res := runCLI(r.t, r.env, "status")
	if res.code != 0 || !strings.Contains(res.stdout, "BREAKER") {
		r.t.Fatalf("pluxy status: %s", res)
	}
	for _, line := range strings.Split(res.stdout, "\n") {
		if f := strings.Fields(line); len(f) >= 13 && f[0] == hookPackage && f[1] == id {
			return f
		}
	}
	r.t.Fatalf("pluxy status has no row for hook %s of %s: %s", id, hookPackage, res)
	return nil
}

func (r *hookRig) wait(what string, ok func() bool) {
	r.t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			r.t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

const chatBody = `{"model":"gpt-test","messages":[{"role":"user","content":"hello"}]}`

func (r *hookRig) chat(body string) (status int, header http.Header, text string, took time.Duration) {
	r.t.Helper()
	start := time.Now()
	resp := post(r.t, context.Background(), r.base, clientKey, body)
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, resp.Header, string(raw), time.Since(start)
}

func TestHookGatePastItsBudgetFollowsOnError(t *testing.T) {
	t.Parallel()
	u := newHookUpstream(t)
	r := startHookRig(t, oneChatAccount(u))

	r.configure(map[string]any{"gate_pass_sleep_ms": pastBudgetMS})
	status, _, text, took := r.chat(chatBody)
	if status != http.StatusOK || !strings.Contains(text, "Done.") {
		t.Fatalf("a request through a gate on_error pass that answered past its budget: %d %s", status, text)
	}
	if took < gateBudget {
		t.Errorf("the request took %v, want it to have waited for the gate's %v budget", took, gateBudget)
	}
	if u.count() != 1 {
		t.Fatalf("the upstream got %d requests, want 1", u.count())
	}
	if h := r.hook("gate-pass"); h.Timeouts != 1 || h.Calls != 1 || h.Refused != 0 || h.OnError != "pass" || h.Breaker != "closed" {
		t.Errorf("GET /status gate-pass: %+v", h)
	}
	if row := r.cliRow("gate-pass"); row[4] != "1" || row[6] != "1" || row[len(row)-1] != "closed" {
		t.Errorf("pluxy status gate-pass row: %v, want 1 call and 1 timeout", row)
	}

	r.configure(map[string]any{"gate_refuse_sleep_ms": pastBudgetMS})
	status, header, text, _ := r.chat(chatBody)
	if status != http.StatusServiceUnavailable {
		t.Fatalf("a request through a gate on_error refuse that answered past its budget: %d %s", status, text)
	}
	if got := header.Get("X-Pluxy-Refused-By"); got != hookPackage {
		t.Errorf("X-Pluxy-Refused-By is %q, want %s", got, hookPackage)
	}
	if !strings.Contains(text, "Test hooks") || !strings.Contains(text, "gate-refuse") {
		t.Errorf("the refusal does not name the package and the hook: %s", text)
	}
	if u.count() != 1 {
		t.Errorf("the upstream got %d requests after the refusal, want still 1", u.count())
	}
	if h := r.hook("gate-refuse"); h.Timeouts != 1 || h.OnError != "refuse" || h.Breaker != "closed" {
		t.Errorf("GET /status gate-refuse: %+v", h)
	}
	if row := r.cliRow("gate-refuse"); row[6] != "1" || row[len(row)-1] != "closed" {
		t.Errorf("pluxy status gate-refuse row: %v, want 1 timeout", row)
	}
	if h := r.hook("gate-pass"); h.Timeouts != 1 {
		t.Errorf("the gate-pass timeouts changed to %d with its sleep switched off", h.Timeouts)
	}
}

func TestHookBreakerOpensAfterFiveTimeouts(t *testing.T) {
	t.Parallel()
	t.Run("on_error refuse", func(t *testing.T) {
		u := newHookUpstream(t)
		r := startHookRig(t, oneChatAccount(u))
		r.configure(map[string]any{"gate_refuse_sleep_ms": pastBudgetMS})
		for i := range 5 {
			if status, _, text, _ := r.chat(chatBody); status != http.StatusServiceUnavailable {
				t.Fatalf("request %d: %d %s", i+1, status, text)
			}
		}
		if h := r.hook("gate-refuse"); h.Timeouts != 5 || h.Breaker != "open" || h.BreakerOpened != 1 {
			t.Fatalf("after 5 timeouts GET /status gate-refuse: %+v", h)
		}
		row := r.cliRow("gate-refuse")
		if row[len(row)-1] != "open" || row[6] != "5" {
			t.Errorf("pluxy status gate-refuse row: %v, want BREAKER open and 5 timeouts", row)
		}
		if row := r.cliRow("gate-pass"); row[len(row)-1] != "closed" {
			t.Errorf("pluxy status gate-pass row: %v, want its breaker closed", row)
		}
		calls := len(r.entries("gate-refuse"))
		if calls != 5 {
			t.Fatalf("the program logged %d gate-refuse calls, want 5", calls)
		}

		status, header, text, _ := r.chat(chatBody)
		if status != http.StatusServiceUnavailable || header.Get("X-Pluxy-Refused-By") != hookPackage {
			t.Fatalf("the request with the breaker open: %d %v %s", status, header, text)
		}
		if !strings.Contains(text, "Test hooks") || !strings.Contains(text, "gate-refuse") || !strings.Contains(text, "stopped calling") {
			t.Errorf("the refusal does not say the breaker is open: %s", text)
		}
		time.Sleep(100 * time.Millisecond)
		if got := len(r.entries("gate-refuse")); got != calls {
			t.Errorf("the program logged %d gate-refuse calls after the breaker opened, want still %d", got, calls)
		}
		if u.count() != 0 {
			t.Errorf("the upstream got %d requests, want none", u.count())
		}
		if h := r.hook("gate-refuse"); h.Skipped != 1 || h.Calls != 5 {
			t.Errorf("GET /status gate-refuse: %+v, want 1 skipped and 5 calls", h)
		}
	})

	t.Run("on_error pass", func(t *testing.T) {
		u := newHookUpstream(t)
		r := startHookRig(t, oneChatAccount(u))
		r.configure(map[string]any{"gate_pass_sleep_ms": pastBudgetMS})
		for i := range 5 {
			if status, _, text, _ := r.chat(chatBody); status != http.StatusOK {
				t.Fatalf("request %d: %d %s", i+1, status, text)
			}
		}
		row := r.cliRow("gate-pass")
		if row[len(row)-1] != "open" || row[6] != "5" {
			t.Fatalf("pluxy status gate-pass row: %v, want BREAKER open and 5 timeouts", row)
		}
		calls := len(r.entries("gate-pass"))
		if calls != 5 {
			t.Fatalf("the program logged %d gate-pass calls, want 5", calls)
		}
		start := time.Now()
		if status, _, text, _ := r.chat(chatBody); status != http.StatusOK || !strings.Contains(text, "Done.") {
			t.Fatalf("the request with the breaker open: %d %s", status, text)
		}
		if took := time.Since(start); took > 150*time.Millisecond {
			t.Logf("the request with the breaker open took %v", took)
		}
		time.Sleep(100 * time.Millisecond)
		if got := len(r.entries("gate-pass")); got != calls {
			t.Errorf("the program logged %d gate-pass calls after the breaker opened, want still %d", got, calls)
		}
		if u.count() != 6 {
			t.Errorf("the upstream got %d requests, want 6", u.count())
		}
	})
}

func hookStream(base string) (int, string, error) {
	req, err := http.NewRequest(http.MethodPost, base+"/v1/chat/completions",
		strings.NewReader(`{"model":"gpt-test","stream":true,"messages":[{"role":"user","content":"hello"}]}`))
	if err != nil {
		return 0, "", err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+clientKey)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return 0, "", err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	return resp.StatusCode, string(raw), err
}

func TestHookHealthyGateServesEightyConcurrentStreams(t *testing.T) {
	t.Parallel()
	const streams = 80
	u := newHookUpstream(t)
	u.hold = make(chan struct{})
	r := startHookRig(t, oneChatAccount(u))

	type result struct {
		status int
		body   string
		err    error
	}
	results := make(chan result, streams)
	for range streams {
		go func() {
			status, body, err := hookStream(r.base)
			results <- result{status, body, err}
		}()
	}
	r.wait("all 80 streams to pass the gates and reach the upstream", func() bool { return u.count() == streams || len(results) > 0 })
	if len(results) > 0 {
		res := <-results
		t.Fatalf("a stream ended before the upstream answered: status %d err %v body %.300s", res.status, res.err, res.body)
	}
	close(u.hold)
	for range streams {
		res := <-results
		if res.err != nil || res.status != http.StatusOK || !strings.Contains(res.body, "w2 ") || !strings.Contains(res.body, "[DONE]") || strings.Contains(res.body, `"error"`) {
			t.Fatalf("a stream: status %d err %v body %.300s", res.status, res.err, res.body)
		}
	}
	for _, id := range []string{"gate-pass", "gate-refuse"} {
		h := r.hook(id)
		if h.Calls != streams || h.Passed != streams || h.Overloads != 0 || h.Timeouts != 0 || h.Errors != 0 || h.Skipped != 0 || h.Refused != 0 || h.Breaker != "closed" {
			t.Errorf("GET /status %s: %+v", id, h)
		}
		row := r.cliRow(id)
		if row[4] != strconv.Itoa(streams) || row[6] != "0" || row[7] != "0" || row[8] != "0" || row[len(row)-1] != "closed" {
			t.Errorf("pluxy status %s row: %v", id, row)
		}
	}
	if st := r.packageStatus(); st.Connections < 1 || st.Connections > 32 {
		t.Errorf("the pool holds %d connections, want 1 to 32", st.Connections)
	}
}

func TestHookRequestTransformReplacesTextInTheClientsRequest(t *testing.T) {
	t.Parallel()
	u := newMessagesUpstream(t)
	r := startHookRig(t, messagesAccount(u))
	r.configure(map[string]any{"replace_from": "BANANA", "replace_to": "mango"})

	sent := `{"model":"claude-test","max_tokens":64,"thinking":{"type":"adaptive"},"context_management":{"edits":[{"type":"clear_thinking_20251015","keep":"all"}]},` +
		`"messages":[{"role":"user","content":[{"type":"text","text":"I like BANANA bread"}]}]}`
	resp := postPath(t, context.Background(), r.base, "/v1/messages", clientKey, sent)
	raw, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("POST /v1/messages: %d %s", resp.StatusCode, raw)
	}
	paths, bodies := u.received()
	want := strings.Replace(sent, "BANANA", "mango", 1)
	if len(bodies) != 1 || paths[0] != "/v1/messages" || bodies[0] != want {
		t.Fatalf("the upstream got %q on %q, want exactly the client's body with only the word replaced:\n%s", bodies, paths, want)
	}

	chat := `{"model":"claude-test","max_tokens":64,"messages":[{"role":"user","content":"a BANANA split"}]}`
	resp = postPath(t, context.Background(), r.base, "/v1/chat/completions", clientKey, chat)
	raw, _ = io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(raw), "Done.") {
		t.Fatalf("POST /v1/chat/completions: %d %s", resp.StatusCode, raw)
	}
	paths, bodies = u.received()
	if len(bodies) != 2 || paths[1] != "/v1/messages" || strings.Contains(bodies[1], "BANANA") || !strings.Contains(bodies[1], "a mango split") {
		t.Fatalf("the translated request reached the upstream as %q on %q, want the word replaced", bodies, paths)
	}

	untouched := `{"model":"claude-test","max_tokens":64,"messages":[{"role":"user","content":[{"type":"text","text":"nothing to replace"}]}]}`
	resp = postPath(t, context.Background(), r.base, "/v1/messages", clientKey, untouched)
	resp.Body.Close()
	_, bodies = u.received()
	if resp.StatusCode != http.StatusOK || len(bodies) != 3 || bodies[2] != untouched {
		t.Fatalf("a request without the word reached the upstream as %q", bodies)
	}
	h := r.hook("rewrite")
	if h.Calls != 3 || h.Replaced != 2 || h.Passed != 1 || h.Errors != 0 {
		t.Errorf("GET /status rewrite: %+v, want 3 calls, 2 replaced, 1 passed", h)
	}
	logged := r.entries("rewrite")
	if len(logged) != 3 || logged[0].Request == "" {
		t.Errorf("the program logged %+v", logged)
	}
}

func TestHookAttemptHooksSetHeadersAndSkipAccounts(t *testing.T) {
	t.Parallel()
	u := newHookUpstream(t)
	r := startHookRig(t, chatExtension(u, hookAccount{id: "acct-a", key: "key-a", priority: 2}, hookAccount{id: "acct-b", key: "key-b", priority: 1}))
	r.configure(map[string]any{"header_name": "X-Test-Hook", "header_value": "on"})

	if status, _, text, _ := r.chat(chatBody); status != http.StatusOK || !strings.Contains(text, "Done.") {
		t.Fatalf("first request: %d %s", status, text)
	}
	seen := u.requests()
	if len(seen) != 1 || seen[0].auth != "Bearer key-a" || seen[0].header.Get("X-Test-Hook") != "on" {
		t.Fatalf("the upstream saw %+v, want the first account's key and the header the hook set", seen)
	}
	asked := r.entries("skip-account")
	if len(asked) != 1 || asked[0].Account == "" || !strings.HasPrefix(asked[0].Account, "acc_") {
		t.Fatalf("the skip-account hook was asked %+v, want one account's public ID", asked)
	}
	first := asked[0].Account

	r.configure(map[string]any{"header_name": "X-Test-Hook", "header_value": "on", "skip_account": first})
	if status, _, text, _ := r.chat(chatBody); status != http.StatusOK || !strings.Contains(text, "Done.") {
		t.Fatalf("second request: %d %s", status, text)
	}
	seen = u.requests()
	if len(seen) != 2 || seen[1].auth != "Bearer key-b" || seen[1].header.Get("X-Test-Hook") != "on" {
		t.Fatalf("the upstream saw %+v, want the second request served by the other account with the header", seen)
	}
	asked = r.entries("skip-account")
	if len(asked) != 3 || asked[1].Account != first || asked[2].Account == first || asked[2].Account == "" {
		t.Errorf("the skip-account hook was asked %+v, want the skipped account then the other", asked)
	}
	if h := r.hook("skip-account"); h.Refused != 1 || h.Passed != 2 {
		t.Errorf("GET /status skip-account: %+v", h)
	}
	if h := r.hook("set-header"); h.Calls != 2 || h.Replaced != 2 {
		t.Errorf("GET /status set-header: %+v, want 2 calls that set headers (none for the skipped account)", h)
	}
}

func TestHookReplyTapGetsTheEventsAndNeverHoldsTheStream(t *testing.T) {
	u := newHookUpstream(t)
	u.chunks = 6
	r := startHookRig(t, oneChatAccount(u))

	status, body, err := hookStream(r.base)
	if err != nil || status != http.StatusOK || !strings.Contains(body, "w5 ") {
		t.Fatalf("stream: %d %v %.300s", status, err, body)
	}
	total := func() int {
		n := 0
		for _, e := range r.entries("tap-reply") {
			n += e.Events
		}
		return n
	}
	r.wait("the tap to get the reply's events", func() bool { return total() >= u.chunks+3 })
	entries := r.entries("tap-reply")
	for _, e := range entries {
		if e.Events < 1 || e.Events > 16 || e.Request == "" || e.Request != entries[0].Request {
			t.Errorf("tap call %+v, want 1 to 16 events of one request", e)
		}
	}
	if h := r.hook("tap-reply"); h.Errors != 0 || h.Timeouts != 0 {
		t.Errorf("GET /status tap-reply: %+v", h)
	}

	r.configure(map[string]any{"tap_sleep_ms": 2000})
	before := len(r.entries("tap-reply"))
	start := time.Now()
	status, body, err = hookStream(r.base)
	took := time.Since(start)
	if err != nil || status != http.StatusOK || !strings.Contains(body, "[DONE]") {
		t.Fatalf("stream with a stuck tap: %d %v %.300s", status, err, body)
	}
	if took > time.Second {
		t.Errorf("the stream took %v with a tap that sleeps 2 s, want the tap to hold nothing", took)
	}
	r.wait("the stuck tap call to start", func() bool { return len(r.entries("tap-reply")) > before })
	if h := r.hook("tap-reply"); h.Timeouts != 0 {
		t.Errorf("GET /status tap-reply: %+v: the tap call ended before the stream did", h)
	}
}

func TestHookPackageWhoseProgramCannotStartRefusesRequests(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name   string
		break_ func(t *testing.T, program string)
	}{
		{"program file missing", func(t *testing.T, program string) {
			if err := os.Remove(program); err != nil {
				t.Fatal(err)
			}
		}},
		{"program not executable", func(t *testing.T, program string) {
			if runtime.GOOS == "windows" {
				if out, err := exec.Command("icacls", program, "/deny", "*S-1-1-0:(X)").CombinedOutput(); err != nil {
					t.Fatalf("icacls: %v: %s", err, out)
				}
				return
			}
			if err := os.Chmod(program, 0o644); err != nil {
				t.Fatal(err)
			}
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			u := newHookUpstream(t)
			dir := t.TempDir()
			cfgPath := filepath.Join(dir, "config.json")
			cfg, _ := json.Marshal(hookConfig(dir, oneChatAccount(u)))
			if err := os.WriteFile(cfgPath, cfg, 0o600); err != nil {
				t.Fatal(err)
			}
			bin := filepath.Join(binDir, "pluxy")
			argv := append([]string{"-config", cfgPath}, noWatch...)
			base, _, stop, err := startCoreStoppable(t, bin, argv...)
			if err != nil {
				t.Fatal(err)
			}
			env := []string{"PLUXY_URL=" + base, "PLUXY_MANAGEMENT_KEY=" + managementKey}
			cliEnv := append([]string{"HOME=" + t.TempDir(), "PATH=" + os.Getenv("PATH")}, env...)
			if res := runCLIInAgreeing(t, binDir, cliEnv, "ext", "install", "./testhook"); res.code != 0 {
				t.Fatalf("installing the test hooks package: %s", res)
			}
			stop()

			program := filepath.Join(dir, "packages", "pluxy-test", "hooks", "0.1.0", testenv.Exe("testhook"))
			if _, err := os.Stat(program); err != nil {
				t.Fatalf("the installed program is not where the test expects it: %v", err)
			}
			c.break_(t, program)

			base, logs, _, err := startCoreStoppable(t, bin, argv...)
			if err != nil {
				t.Fatal(err)
			}
			r := &hookRig{t: t, base: base, logs: logs, env: []string{"PLUXY_URL=" + base, "PLUXY_MANAGEMENT_KEY=" + managementKey}}
			status, header, text, _ := r.chat(chatBody)
			if status != http.StatusServiceUnavailable {
				t.Fatalf("a request to a core whose hooks package does not run: %d %s, want it refused", status, text)
			}
			if got := header.Get("X-Pluxy-Refused-By"); got != hookPackage {
				t.Errorf("X-Pluxy-Refused-By is %q, want %s", got, hookPackage)
			}
			if !strings.Contains(text, "Test hooks") || !strings.Contains(text, "gate-refuse") || !strings.Contains(text, "not running") {
				t.Errorf("the refusal does not say why: %s", text)
			}
			if u.count() != 0 {
				t.Errorf("the upstream got %d requests, want none", u.count())
			}
			if h := r.hook("gate-refuse"); h.Errors < 1 || h.OnError != "refuse" {
				t.Errorf("GET /status gate-refuse: %+v", h)
			}
		})
	}
}
