package e2e

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/internal/testenv"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

const (
	clientKey   = "client-key-e2e"
	upstreamKey = "sk-Hq4Tz8Wm2Rx6"
)

var binDir string

const appCanaryEnv = "E2E_APP_CANARY_MARKER"

func TestMain(m *testing.M) {
	testenv.ApplyProgramEnv()
	runFakeTool()
	if marker := os.Getenv(appCanaryEnv); marker != "" {
		_ = os.WriteFile(marker, []byte("ran"), 0o644)
		os.Exit(99)
	}
	dir, err := os.MkdirTemp("", "pluxy-next-e2e-")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	binDir = dir
	code := 1
	if err := build(dir); err != nil {
		fmt.Fprintln(os.Stderr, err)
	} else if err := ownHome(dir); err != nil {
		fmt.Fprintln(os.Stderr, err)
	} else if err := os.Setenv(protocol.EnvTestLoginHosts, "1"); err != nil {
		fmt.Fprintln(os.Stderr, err)
	} else {
		startClientAddOnBuild()
		code = testenv.Run(m)
		stopAddOnsBuild()
	}
	os.RemoveAll(dir)
	os.Exit(code)
}

func ownHome(dir string) error {
	out, err := exec.Command("go", "env", "GOCACHE", "GOMODCACHE", "GOPATH").Output()
	if err != nil {
		return fmt.Errorf("go env: %w", err)
	}
	vals := strings.Split(strings.TrimSpace(string(out)), "\n")
	for i, k := range []string{"GOCACHE", "GOMODCACHE", "GOPATH"} {
		if i < len(vals) && vals[i] != "" {
			os.Setenv(k, vals[i])
		}
	}
	if real, err := os.UserHomeDir(); err == nil {
		for k, d := range map[string]string{"RUSTUP_HOME": ".rustup", "CARGO_HOME": ".cargo"} {
			if os.Getenv(k) == "" {
				os.Setenv(k, filepath.Join(real, d))
			}
		}
	}
	home := filepath.Join(dir, "home")
	if err := os.MkdirAll(home, 0o700); err != nil {
		return err
	}
	os.Setenv("HOME", home)
	os.Setenv("USERPROFILE", home)
	os.Setenv("APPDATA", filepath.Join(home, "AppData", "Roaming"))
	os.Setenv("LOCALAPPDATA", filepath.Join(home, "AppData", "Local"))
	os.Unsetenv("PLUXY_HOME")
	for _, k := range []string{"XDG_CONFIG_HOME", "XDG_DATA_HOME", "XDG_STATE_HOME", "XDG_CACHE_HOME"} {
		os.Setenv(k, filepath.Join(home, strings.ToLower(strings.TrimPrefix(k, "XDG_"))))
	}
	return nil
}

func build(dir string) error {
	fixtures := []struct{ out, pkg string }{
		{"pluxy", "../../cmd/pluxy"},
		{"openai-compatible", "../../extensions/openai-compatible"},
		{filepath.Join("oauth", "oauth"), "../../examples/oauth"},
		{filepath.Join("codex", "pluxy-codex"), "../../extensions/codex"},
		{filepath.Join("claude", "pluxy-claude"), "../../extensions/claude"},
		{filepath.Join("kimi", "kimi"), "../../extensions/kimi"},
		{filepath.Join("xai", "xai"), "../../extensions/xai"},
		{filepath.Join("gemini", "gemini"), "../../extensions/gemini"},
		{filepath.Join("devin", "devin"), "../../extensions/devin"},
		{filepath.Join("meta", "meta"), "../../extensions/meta"},
		{filepath.Join("antigravity", "antigravity"), "../../extensions/antigravity"},
		{"testext", "./testext"},
		{"testtailscale", "./testtailscale"},
		{filepath.Join("testhook", "testhook"), "./testhook"},
		{filepath.Join("testlistener", "testlistener"), "./testlistener"},
		{"frametap", "./frametap"},
		{"cli-proxy-api", "./fakecpa"},
	}
	stage := filepath.Join(dir, "build")
	if err := os.Mkdir(stage, 0o700); err != nil {
		return err
	}
	args := []string{"build", "-buildvcs=false", "-p=1", "-o", stage}
	for _, b := range fixtures {
		args = append(args, b.pkg)
	}
	cmd := exec.Command("go", args...)
	cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("building e2e programs: %w", err)
	}
	for _, b := range fixtures {
		dst := filepath.Join(dir, testenv.Exe(b.out))
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return err
		}
		if err := os.Rename(filepath.Join(stage, testenv.Exe(filepath.Base(b.pkg))), dst); err != nil {
			return err
		}
	}
	if err := os.Remove(stage); err != nil {
		return err
	}
	hookManifest, err := os.ReadFile(filepath.Join("testhook", "pluxy-extension.json"))
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, "testhook", "pluxy-extension.json"), hookManifest, 0o644); err != nil {
		return err
	}
	listenerManifest, err := os.ReadFile(filepath.Join("testlistener", "pluxy-extension.json"))
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, "testlistener", "pluxy-extension.json"), listenerManifest, 0o644); err != nil {
		return err
	}
	manifest := map[string]any{
		"manifest_version": 0,
		"id":               "pluxy/openai-compatible",
		"version":          "0.1.0",
		"protocol":         []int{0},
		"programs":         map[string]string{runtime.GOOS + "/" + runtime.GOARCH: testenv.Exe("openai-compatible")},
	}
	b, _ := json.Marshal(manifest)
	if err := os.WriteFile(filepath.Join(dir, "pluxy-extension.json"), b, 0o644); err != nil {
		return err
	}
	for id, name := range map[string]string{"example/oauth": "oauth", "pluxy/codex": "codex", "pluxy/claude": "claude", "pluxy/gemini": "gemini", "pluxy/kimi": "kimi", "pluxy/xai": "xai",
		"pluxy/devin": "devin", "pluxy/meta": "meta", "pluxy/antigravity": "antigravity"} {
		manifest["id"] = id
		program := name
		if name == "codex" || name == "claude" {
			program = "pluxy-" + name
		}
		manifest["programs"] = map[string]string{runtime.GOOS + "/" + runtime.GOARCH: testenv.Exe(program)}
		b, _ = json.Marshal(manifest)
		if err := os.WriteFile(filepath.Join(dir, name, "pluxy-extension.json"), b, 0o644); err != nil {
			return err
		}
	}
	return nil
}

type upstream struct {
	*httptest.Server
	mu        sync.Mutex
	bodies    [][]byte
	auth      []string
	release   chan struct{}
	cancelled chan struct{}
	respond   func(w http.ResponseWriter, r *http.Request, body []byte)
}

func newUpstream(t *testing.T) *upstream {
	u := &upstream{release: make(chan struct{}), cancelled: make(chan struct{})}
	u.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/chat/completions" || r.Method != http.MethodPost {
			http.NotFound(w, r)
			return
		}
		body, _ := io.ReadAll(r.Body)
		u.mu.Lock()
		u.bodies = append(u.bodies, body)
		u.auth = append(u.auth, r.Header.Get("Authorization"))
		u.mu.Unlock()
		u.respond(w, r, body)
	}))
	t.Cleanup(u.Close)
	return u
}

func (u *upstream) received() ([][]byte, []string) {
	u.mu.Lock()
	defer u.mu.Unlock()
	return append([][]byte(nil), u.bodies...), append([]string(nil), u.auth...)
}

func (u *upstream) streamReply(w http.ResponseWriter, r *http.Request, _ []byte) {
	w.Header().Set("Content-Type", "text/event-stream")
	f := w.(http.Flusher)
	chunk := func(s string) {
		fmt.Fprintf(w, "data: %s\n\n", s)
		f.Flush()
	}
	const head = `"id":"chatcmpl-up1","object":"chat.completion.chunk","created":1700000000,"model":"gpt-test-upstream"`
	chunk(`{` + head + `,"choices":[{"index":0,"delta":{"role":"assistant","content":""},"finish_reason":null}]}`)
	chunk(`{` + head + `,"choices":[{"index":0,"delta":{"content":"Hello"},"finish_reason":null}]}`)
	select {
	case <-u.release:
	case <-r.Context().Done():
		close(u.cancelled)
		return
	case <-time.After(10 * time.Second):
		return
	}
	chunk(`{` + head + `,"choices":[{"index":0,"delta":{"content":", "},"finish_reason":null}]}`)
	chunk(`{` + head + `,"choices":[{"index":0,"delta":{"content":"world!"},"finish_reason":null}]}`)
	chunk(`{` + head + `,"choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`)
	chunk(`{` + head + `,"choices":[],"usage":{"prompt_tokens":9,"completion_tokens":3,"total_tokens":12}}`)
	chunk(`[DONE]`)
}

func startCore(t *testing.T, u *upstream, options ...func(cfg map[string]any)) string {
	t.Helper()
	base, _ := startCoreLogged(t, u, options...)
	return base
}

type lineWriter struct {
	buf []byte
	fn  func(line string)
}

func (w *lineWriter) Write(p []byte) (int, error) {
	w.buf = append(w.buf, p...)
	for {
		i := bytes.IndexByte(w.buf, '\n')
		if i < 0 {
			return len(p), nil
		}
		w.fn(strings.TrimSuffix(string(w.buf[:i]), "\r"))
		w.buf = w.buf[i+1:]
	}
}

func (w *lineWriter) flush() {
	if len(w.buf) > 0 {
		w.fn(string(w.buf))
		w.buf = nil
	}
}

type coreLog struct {
	mu      sync.Mutex
	lines   []string
	settles int
}

const settlePathPrefix = "/v1/models/settle-"

func (l *coreLog) add(line string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.lines = append(l.lines, line)
}

func (l *coreLog) contains(s string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, line := range l.lines {
		if strings.Contains(line, s) {
			return true
		}
	}
	return false
}

func (l *coreLog) count(prefix string) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	n := 0
	for _, line := range l.lines {
		if strings.HasPrefix(line, prefix) {
			n++
		}
	}
	return n
}

func (l *coreLog) addressInUse() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return slices.ContainsFunc(l.lines, testenv.AddressInUse)
}

func (l *coreLog) waitFor(t *testing.T, s string) string {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		l.mu.Lock()
		all := strings.Join(l.lines, "\n")
		l.mu.Unlock()
		if strings.Contains(all, s) {
			return all
		}
		if time.Now().After(deadline) {
			t.Fatalf("core logged no line containing %q; log:\n%s", s, all)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func (l *coreLog) settle(t *testing.T, base string) {
	t.Helper()
	l.mu.Lock()
	l.settles++
	path := fmt.Sprintf("%s%d", settlePathPrefix, l.settles)
	l.mu.Unlock()
	req, err := http.NewRequest(http.MethodGet, base+path, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+clientKey)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	l.waitFor(t, " | GET "+path+" | ")
}

func withoutFiller(cfg map[string]any) {
	routing, _ := cfg["routing"].(map[string]any)
	if routing == nil {
		routing = map[string]any{}
		cfg["routing"] = routing
	}
	routing["nonstream_keepalive_ms"] = 0
}

func startCoreLogged(t *testing.T, u *upstream, options ...func(cfg map[string]any)) (string, *coreLog) {
	t.Helper()
	cfg := map[string]any{
		"listen":         "127.0.0.1:0",
		"client_keys":    []string{clientKey},
		"management_key": managementKeyHash,
		"extension": map[string]any{
			"manifest": filepath.Join(binDir, "pluxy-extension.json"),
			"accounts": []any{map[string]any{
				"id":         "upstream-1",
				"settings":   map[string]any{"base_url": u.URL + "/v1"},
				"credential": map[string]any{"kind": "api_key", "api_key": upstreamKey},
			}},
		},
	}
	for _, o := range options {
		o(cfg)
	}
	return runCoreLogged(t, cfg)
}

func runCore(t *testing.T, cfg map[string]any) string {
	t.Helper()
	base, _ := runCoreLogged(t, cfg)
	return base
}

func runCoreLogged(t *testing.T, cfg map[string]any) (string, *coreLog) {
	t.Helper()
	base, _, logs := runCoreArgs(t, cfg)
	return base, logs
}

func runCoreArgs(t *testing.T, cfg map[string]any, args ...string) (string, string, *coreLog) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.json")
	writeConfig(t, path, cfg)
	base, logs := runCoreFile(t, path, args...)
	return base, path, logs
}

func runCoreFile(t *testing.T, path string, args ...string) (string, *coreLog) {
	t.Helper()
	return runCoreBin(t, filepath.Join(binDir, "pluxy"), path, args...)
}

func runCoreBin(t *testing.T, bin, path string, args ...string) (string, *coreLog) {
	t.Helper()
	base, logs, err := startCoreBin(t, bin, path, args...)
	if err != nil {
		t.Fatal(err)
	}
	return base, logs
}

func startCoreBin(t *testing.T, bin, path string, args ...string) (string, *coreLog, error) {
	t.Helper()
	return startCoreArgv(t, bin, append([]string{"-config", path}, args...)...)
}

func startCoreArgv(t *testing.T, bin string, argv ...string) (string, *coreLog, error) {
	t.Helper()
	base, logs, _, err := startCoreEnv(t, nil, bin, argv...)
	return base, logs, err
}

func ownerOnly(t *testing.T, path string) bool {
	t.Helper()
	ok, err := testenv.PrivateFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return ok
}

func testHomeEnv(home string) []string {
	xdg := filepath.Join(home, ".xdg")
	return []string{
		"HOME=" + home,
		"USERPROFILE=" + home,
		"APPDATA=" + filepath.Join(home, "AppData", "Roaming"),
		"LOCALAPPDATA=" + filepath.Join(home, "AppData", "Local"),
		"XDG_CONFIG_HOME=" + filepath.Join(home, ".config"),
		"XDG_DATA_HOME=" + filepath.Join(xdg, "data"),
		"XDG_STATE_HOME=" + filepath.Join(xdg, "state"),
		"XDG_CACHE_HOME=" + filepath.Join(xdg, "cache"),
		"CODEX_HOME=" + filepath.Join(home, ".codex"),
		"CLAUDE_CONFIG_DIR=" + filepath.Join(home, ".claude"),
		"T3CODE_HOME=" + filepath.Join(home, ".t3"),
		"PLUXY_TAILSCALE=" + filepath.Join(home, "no-tailscale"),
	}
}

func startCoreEnv(t *testing.T, env []string, bin string, argv ...string) (string, *coreLog, func(), error) {
	t.Helper()
	return startCoreDir(t, env, "", bin, argv...)
}

func startCoreDir(t *testing.T, env []string, dir, bin string, argv ...string) (string, *coreLog, func(), error) {
	t.Helper()
	if env == nil {
		env = append(os.Environ(), testHomeEnv(t.TempDir())...)
	}
	logs := &coreLog{}
	ctx, cancel := context.WithCancel(context.Background())
	cmd := exec.CommandContext(ctx, bin, argv...)
	cmd.Env = env
	cmd.Dir = dir
	testenv.Interruptible(cmd)
	cmd.Cancel = func() error { return testenv.Interrupt(cmd.Process) }
	cmd.WaitDelay = 10 * time.Second
	addr := make(chan string, 1)
	w := &lineWriter{fn: func(line string) {
		t.Logf("core: %.4096s", line)
		logs.add(line)
		if rest, ok := strings.CutPrefix(line, "pluxy: listening on "); ok {
			select {
			case addr <- rest:
			default:
			}
		}
	}}
	cmd.Stderr = w
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	exited := make(chan struct{})
	go func() {
		_ = cmd.Wait()
		w.flush()
		close(addr)
		close(exited)
	}()
	stop := sync.OnceFunc(func() {
		http.DefaultClient.CloseIdleConnections()
		cancel()
		<-exited
	})
	t.Cleanup(stop)
	a, ok := <-addr
	if !ok {
		return "", logs, stop, errors.New("core exited before listening")
	}
	return a, logs, stop, nil
}

func startCoreStoppable(t *testing.T, bin string, argv ...string) (string, *coreLog, func(), error) {
	t.Helper()
	return startCoreEnv(t, nil, bin, argv...)
}

func startOnFreePort(t *testing.T, bin, path string, content func(port int) []byte, args ...string) (string, int, *coreLog) {
	t.Helper()
	for attempt := 1; ; attempt++ {
		port := freePort(t)
		if err := os.WriteFile(path, content(port), 0o600); err != nil {
			t.Fatal(err)
		}
		base, logs, err := startCoreBin(t, bin, path, args...)
		if err == nil {
			return base, port, logs
		}
		if attempt == 5 || !logs.addressInUse() {
			t.Fatal(err)
		}
		t.Logf("port %d was taken before core bound it; starting core on another port", port)
	}
}

func post(t *testing.T, ctx context.Context, base, key, body string) *http.Response {
	t.Helper()
	return postPath(t, ctx, base, "/v1/chat/completions", key, body)
}

func postPath(t *testing.T, ctx context.Context, base, path, key, body string) *http.Response {
	t.Helper()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	return resp
}

type chunk struct {
	ID      string `json:"id"`
	Object  string `json:"object"`
	Model   string `json:"model"`
	Choices []struct {
		Index int `json:"index"`
		Delta struct {
			Role    string `json:"role"`
			Content string `json:"content"`
		} `json:"delta"`
		FinishReason *string `json:"finish_reason"`
	} `json:"choices"`
	Usage *struct {
		PromptTokens     int `json:"prompt_tokens"`
		CompletionTokens int `json:"completion_tokens"`
		TotalTokens      int `json:"total_tokens"`
	} `json:"usage"`
}

func readData(t *testing.T, r *bufio.Reader) string {
	t.Helper()
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			t.Fatalf("stream ended early: %v", err)
		}
		if data, ok := strings.CutPrefix(strings.TrimRight(line, "\r\n"), "data: "); ok {
			return data
		}
	}
}

func TestStreamingChatThroughExtension(t *testing.T) {
	t.Parallel()
	u := newUpstream(t)
	u.respond = u.streamReply
	base := startCore(t, u)

	body := `{"model":"gpt-test","stream":true,"stream_options":{"include_usage":true},` +
		`"messages":[{"role":"user","content":"Say hello"}],"x_vendor_field":{"keep":true}}`
	resp := post(t, context.Background(), base, clientKey, body)
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(resp.Body)
		t.Fatalf("status %d: %s", resp.StatusCode, b)
	}
	if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/event-stream") {
		t.Fatalf("Content-Type = %q, want text/event-stream", ct)
	}
	r := bufio.NewReader(resp.Body)

	var text strings.Builder
	var sawRole bool
	var finish string
	var usage *chunk
	for !strings.Contains(text.String(), "Hello") {
		var c chunk
		if err := json.Unmarshal([]byte(readData(t, r)), &c); err != nil {
			t.Fatal(err)
		}
		if c.ID != "chatcmpl-up1" || c.Object != "chat.completion.chunk" || c.Model != "gpt-test-upstream" {
			t.Fatalf("chunk header = %q %q %q", c.ID, c.Object, c.Model)
		}
		for _, ch := range c.Choices {
			sawRole = sawRole || ch.Delta.Role == "assistant"
			text.WriteString(ch.Delta.Content)
		}
	}
	close(u.release)
	for {
		data := readData(t, r)
		if data == "[DONE]" {
			break
		}
		var c chunk
		if err := json.Unmarshal([]byte(data), &c); err != nil {
			t.Fatal(err)
		}
		for _, ch := range c.Choices {
			text.WriteString(ch.Delta.Content)
			if ch.FinishReason != nil {
				finish = *ch.FinishReason
			}
		}
		if c.Usage != nil {
			usage = &c
		}
	}
	if !sawRole {
		t.Error("no chunk carried role assistant")
	}
	if got := text.String(); got != "Hello, world!" {
		t.Errorf("text = %q, want %q", got, "Hello, world!")
	}
	if finish != "stop" {
		t.Errorf("finish_reason = %q, want stop", finish)
	}
	if usage == nil || len(usage.Choices) != 0 || usage.Usage.PromptTokens != 9 || usage.Usage.CompletionTokens != 3 || usage.Usage.TotalTokens != 12 {
		t.Errorf("usage chunk = %+v, want prompt 9, completion 3, total 12 with no choices", usage)
	}

	bodies, auth := u.received()
	if len(bodies) != 1 {
		t.Fatalf("upstream got %d requests, want 1", len(bodies))
	}
	if string(bodies[0]) != body {
		t.Errorf("upstream body changed:\n got %s\nwant %s", bodies[0], body)
	}
	if auth[0] != "Bearer "+upstreamKey {
		t.Errorf("upstream Authorization = %q, want the account's key", auth[0])
	}
}

func TestNonStreamingChat(t *testing.T) {
	t.Parallel()
	u := newUpstream(t)
	u.respond = func(w http.ResponseWriter, r *http.Request, _ []byte) {
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"id":"chatcmpl-up2","object":"chat.completion","created":1700000001,"model":"gpt-test-upstream",`+
			`"choices":[{"index":0,"message":{"role":"assistant","content":"Hi there."},"finish_reason":"length"}],`+
			`"usage":{"prompt_tokens":4,"completion_tokens":2,"total_tokens":6}}`)
	}
	base := startCore(t, u)
	body := `{"model":"gpt-test","messages":[{"role":"user","content":"hi"}]}`
	resp := post(t, context.Background(), base, clientKey, body)
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status %d: %s", resp.StatusCode, raw)
	}
	var got struct {
		ID      string `json:"id"`
		Object  string `json:"object"`
		Model   string `json:"model"`
		Choices []struct {
			Message struct {
				Role    string `json:"role"`
				Content string `json:"content"`
			} `json:"message"`
			FinishReason string `json:"finish_reason"`
		} `json:"choices"`
		Usage struct {
			PromptTokens     int `json:"prompt_tokens"`
			CompletionTokens int `json:"completion_tokens"`
			TotalTokens      int `json:"total_tokens"`
		} `json:"usage"`
	}
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("%v: %s", err, raw)
	}
	if got.ID != "chatcmpl-up2" || got.Object != "chat.completion" || got.Model != "gpt-test-upstream" {
		t.Errorf("header = %q %q %q", got.ID, got.Object, got.Model)
	}
	if len(got.Choices) != 1 || got.Choices[0].Message.Role != "assistant" || got.Choices[0].Message.Content != "Hi there." || got.Choices[0].FinishReason != "length" {
		t.Errorf("choices = %+v", got.Choices)
	}
	if got.Usage.PromptTokens != 4 || got.Usage.CompletionTokens != 2 || got.Usage.TotalTokens != 6 {
		t.Errorf("usage = %+v", got.Usage)
	}
	bodies, _ := u.received()
	if len(bodies) != 1 || string(bodies[0]) != body {
		t.Errorf("upstream bodies = %q, want the client's body unchanged", bodies)
	}
}

func TestNonStreamingChatPutsOtherChoicesTogether(t *testing.T) {
	t.Parallel()
	for _, last := range []string{
		`{"index":1,"delta":{},"finish_reason":"tool_calls"}`,
		`{"index":1,"finish_reason":"tool_calls"}`,
	} {
		t.Run(last, func(t *testing.T) {
			u := newUpstream(t)
			u.respond = func(w http.ResponseWriter, r *http.Request, _ []byte) {
				w.Header().Set("Content-Type", "text/event-stream")
				const head = `"id":"c1","object":"chat.completion.chunk","created":1,"model":"m"`
				for _, choices := range []string{
					`{"index":0,"delta":{"role":"assistant","content":""},"finish_reason":null},{"index":1,"delta":{"role":"assistant","content":""},"finish_reason":null}`,
					`{"index":0,"delta":{"content":"First"},"finish_reason":null},{"index":1,"delta":{"content":"Sec"},"logprobs":{"content":[{"token":"Sec","logprob":-0.5}]},"finish_reason":null}`,
					`{"index":1,"delta":{"role":"assistant","content":"ond"},"logprobs":{"content":[{"token":"ond","logprob":-0.25}]},"finish_reason":null}`,
					`{"index":1,"delta":{"tool_calls":[{"index":0,"id":"call_1","type":"function","function":{"name":"f","arguments":"{\"a\""}}]},"finish_reason":null}`,
					`{"index":1,"delta":{"tool_calls":[{"index":0,"function":{"arguments":":1}"}}]},"finish_reason":null}`,
					`{"index":0,"delta":{},"finish_reason":"stop"},` + last,
				} {
					fmt.Fprintf(w, "data: {%s,\"choices\":[%s]}\n\n", head, choices)
				}
				io.WriteString(w, "data: [DONE]\n\n")
			}
			base := startCore(t, u)
			resp := post(t, context.Background(), base, clientKey, `{"model":"gpt-test","n":2,"messages":[{"role":"user","content":"hi"}]}`)
			defer resp.Body.Close()
			raw, _ := io.ReadAll(resp.Body)
			if resp.StatusCode != http.StatusOK {
				t.Fatalf("status %d: %s", resp.StatusCode, raw)
			}
			var got struct {
				Choices []any `json:"choices"`
			}
			if err := json.Unmarshal(raw, &got); err != nil {
				t.Fatalf("%v: %s", err, raw)
			}
			var want []any
			json.Unmarshal([]byte(`[
				{"index":0,"message":{"role":"assistant","content":"First"},"finish_reason":"stop"},
				{"index":1,"message":{"role":"assistant","content":"Second","tool_calls":[{"id":"call_1","type":"function","function":{"name":"f","arguments":"{\"a\":1}"}}]},
				 "logprobs":{"content":[{"token":"Sec","logprob":-0.5},{"token":"ond","logprob":-0.25}]},"finish_reason":"tool_calls"}
			]`), &want)
			if !reflect.DeepEqual(got.Choices, want) {
				g, _ := json.Marshal(got.Choices)
				w, _ := json.Marshal(want)
				t.Errorf("choices\n got %s\nwant %s", g, w)
			}
		})
	}
}

func TestUpstreamRateLimitBecomesClientError(t *testing.T) {
	t.Parallel()
	u := newUpstream(t)
	u.respond = func(w http.ResponseWriter, r *http.Request, _ []byte) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Retry-After", "20")
		w.WriteHeader(http.StatusTooManyRequests)
		io.WriteString(w, `{"error":{"message":"Rate limit reached","type":"requests","code":"rate_limit_exceeded"}}`)
	}
	base := startCore(t, u)
	resp := post(t, context.Background(), base, clientKey, `{"model":"gpt-test","stream":true,"messages":[{"role":"user","content":"hi"}]}`)
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("status %d, want 429: %s", resp.StatusCode, raw)
	}
	var got struct {
		Error struct {
			Message string `json:"message"`
			Type    string `json:"type"`
			Code    string `json:"code"`
		} `json:"error"`
	}
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("%v: %s", err, raw)
	}
	if got.Error.Message != "Rate limit reached" || got.Error.Type != "rate_limit_error" || got.Error.Code != "rate_limit_exceeded" {
		t.Errorf("error = %+v", got.Error)
	}
}

func TestClientKeyRequired(t *testing.T) {
	t.Parallel()
	u := newUpstream(t)
	u.respond = u.streamReply
	base := startCore(t, u)
	for _, key := range []string{"", "wrong-key"} {
		resp := post(t, context.Background(), base, key, `{"model":"gpt-test","messages":[{"role":"user","content":"hi"}]}`)
		resp.Body.Close()
		if resp.StatusCode != http.StatusUnauthorized {
			t.Errorf("key %q: status %d, want 401", key, resp.StatusCode)
		}
	}
	if bodies, _ := u.received(); len(bodies) != 0 {
		t.Errorf("upstream got %d requests from unauthenticated clients", len(bodies))
	}
}

func TestClientDisconnectCancelsUpstream(t *testing.T) {
	t.Parallel()
	u := newUpstream(t)
	u.respond = u.streamReply
	base := startCore(t, u)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	resp := post(t, ctx, base, clientKey, `{"model":"gpt-test","stream":true,"messages":[{"role":"user","content":"hi"}]}`)
	r := bufio.NewReader(resp.Body)
	for data := ""; !strings.Contains(data, "Hello"); {
		data = readData(t, r)
	}
	cancel()
	resp.Body.Close()
	select {
	case <-u.cancelled:
	case <-time.After(5 * time.Second):
		t.Fatal("upstream request was not cancelled after the client disconnected")
	}
}

func TestNonStreamingChatCountsKeptFields(t *testing.T) {
	t.Parallel()
	big := strings.Repeat("f", 8<<20)
	for _, c := range []struct{ name, first, usage string }{
		{"fingerprint", fmt.Sprintf(`,"system_fingerprint":%q`, big), ""},
		{"usage", "", fmt.Sprintf(`{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2,"extra":%q}`, big)},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			u := newUpstream(t)
			u.respond = func(w http.ResponseWriter, r *http.Request, _ []byte) {
				w.Header().Set("Content-Type", "text/event-stream")
				const head = `"id":"c1","object":"chat.completion.chunk","created":1,"model":"m"`
				fmt.Fprintf(w, "data: {%s%s,\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"content\":\"\"}}]}\n\n", head, c.first)
				content := strings.Repeat("x", 64<<10)
				for sent := 0; sent < 124<<20; sent += len(content) {
					if _, err := fmt.Fprintf(w, "data: {%s,\"choices\":[{\"index\":0,\"delta\":{\"content\":%q}}]}\n\n", head, content); err != nil {
						return
					}
				}
				fmt.Fprintf(w, "data: {%s,\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"stop\"}]}\n\n", head)
				if c.usage != "" {
					fmt.Fprintf(w, "data: {%s,\"choices\":[],\"usage\":%s}\n\n", head, c.usage)
				}
				fmt.Fprint(w, "data: [DONE]\n\n")
			}
			base := startCore(t, u, withoutFiller)
			resp := post(t, context.Background(), base, clientKey, `{"model":"gpt-test","messages":[{"role":"user","content":"hi"}]}`)
			defer resp.Body.Close()
			raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
			if resp.StatusCode != http.StatusBadGateway || !strings.Contains(string(raw), "128 MiB") {
				t.Fatalf("status %d, want 502 naming the 128 MiB limit; body starts %.200s", resp.StatusCode, raw)
			}
		})
	}
}

func TestNonStreamingReplyCountsIDAndModel(t *testing.T) {
	t.Parallel()
	for _, c := range []struct{ path, body string }{
		{"/v1/messages", `{"model":"gpt-test","max_tokens":64,"messages":[{"role":"user","content":"hi"}]}`},
		{"/v1beta/models/gpt-test:generateContent", `{"contents":[{"role":"user","parts":[{"text":"hi"}]}]}`},
	} {
		path, body := c.path, c.body
		t.Run(path, func(t *testing.T) {
			t.Parallel()
			u := newUpstream(t)
			u.respond = func(w http.ResponseWriter, r *http.Request, _ []byte) {
				w.Header().Set("Content-Type", "text/event-stream")
				big := strings.Repeat("i", 6<<20)
				fmt.Fprintf(w, "data: {\"id\":%q,\"object\":\"chat.completion.chunk\",\"created\":1,\"model\":%q,\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"content\":\"\"}}]}\n\n", big, big)
				const head = `"id":"c1","object":"chat.completion.chunk","created":1,"model":"m"`
				content := strings.Repeat("x", 64<<10)
				for sent := 0; sent < 120<<20; sent += len(content) {
					if _, err := fmt.Fprintf(w, "data: {%s,\"choices\":[{\"index\":0,\"delta\":{\"content\":%q}}]}\n\n", head, content); err != nil {
						return
					}
				}
				fmt.Fprintf(w, "data: {%s,\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n", head)
			}
			base := startCore(t, u, withoutFiller)
			resp := postPath(t, context.Background(), base, path, clientKey, body)
			defer resp.Body.Close()
			raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
			if resp.StatusCode != http.StatusBadGateway || !strings.Contains(string(raw), "128 MiB") {
				t.Fatalf("status %d, want 502 naming the 128 MiB limit; body starts %.200s", resp.StatusCode, raw)
			}
		})
	}
}

func TestNonStreamingReplyCountsUsage(t *testing.T) {
	t.Parallel()
	for _, c := range []struct{ path, body string }{
		{"/v1/responses", `{"model":"gpt-test","input":"hi"}`},
		{"/v1/messages", `{"model":"gpt-test","max_tokens":64,"messages":[{"role":"user","content":"hi"}]}`},
		{"/v1beta/models/gpt-test:generateContent", `{"contents":[{"role":"user","parts":[{"text":"hi"}]}]}`},
	} {
		path, body := c.path, c.body
		t.Run(path, func(t *testing.T) {
			t.Parallel()
			u := newUpstream(t)
			u.respond = func(w http.ResponseWriter, r *http.Request, _ []byte) {
				w.Header().Set("Content-Type", "text/event-stream")
				const head = `"id":"c1","object":"chat.completion.chunk","created":1,"model":"m"`
				content := strings.Repeat("x", 64<<10)
				for sent := 0; sent < 124<<20; sent += len(content) {
					if _, err := fmt.Fprintf(w, "data: {%s,\"choices\":[{\"index\":0,\"delta\":{\"content\":%q}}]}\n\n", head, content); err != nil {
						return
					}
				}
				fmt.Fprintf(w, "data: {%s,\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"stop\"}]}\n\n", head)
				fmt.Fprintf(w, "data: {%s,\"choices\":[],\"usage\":{\"prompt_tokens\":1,\"completion_tokens\":1,\"total_tokens\":2,\"extra\":%q}}\n\ndata: [DONE]\n\n", head, strings.Repeat("u", 8<<20))
			}
			base := startCore(t, u, withoutFiller)
			resp := postPath(t, context.Background(), base, path, clientKey, body)
			defer resp.Body.Close()
			raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
			if resp.StatusCode != http.StatusBadGateway || !strings.Contains(string(raw), "128 MiB") {
				t.Fatalf("status %d, want 502 naming the 128 MiB limit; body starts %.200s", resp.StatusCode, raw)
			}
		})
	}
}

func TestNonStreamingReplyIsBounded(t *testing.T) {
	t.Parallel()
	for _, c := range []struct{ path, body string }{
		{"/v1/chat/completions", `{"model":"gpt-test","messages":[{"role":"user","content":"hi"}]}`},
		{"/v1/responses", `{"model":"gpt-test","input":"hi"}`},
		{"/v1/messages", `{"model":"gpt-test","max_tokens":64,"messages":[{"role":"user","content":"hi"}]}`},
		{"/v1beta/models/gpt-test:generateContent", `{"contents":[{"role":"user","parts":[{"text":"hi"}]}]}`},
	} {
		path, body := c.path, c.body
		t.Run(path, func(t *testing.T) {
			t.Parallel()
			const total = 192 << 20
			u := newUpstream(t)
			u.respond = func(w http.ResponseWriter, r *http.Request, _ []byte) {
				w.Header().Set("Content-Type", "text/event-stream")
				const head = `"id":"chatcmpl-big","object":"chat.completion.chunk","created":1700000000,"model":"gpt-test-upstream"`
				content := strings.Repeat("x", 64<<10)
				fmt.Fprintf(w, "data: {%s,\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"content\":\"\"}}]}\n\n", head)
				for sent := 0; sent < total; sent += len(content) {
					if _, err := fmt.Fprintf(w, "data: {%s,\"choices\":[{\"index\":0,\"delta\":{\"content\":%q}}]}\n\n", head, content); err != nil || r.Context().Err() != nil {
						close(u.cancelled)
						return
					}
				}
				fmt.Fprintf(w, "data: {%s,\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n", head)
			}
			base := startCore(t, u, withoutFiller)
			ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
			defer cancel()
			resp := postPath(t, ctx, base, path, clientKey, body)
			defer resp.Body.Close()
			raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
			if resp.StatusCode != http.StatusBadGateway {
				t.Fatalf("status %d, want 502; body starts %.200s", resp.StatusCode, raw)
			}
			var got struct {
				Error struct {
					Message string `json:"message"`
				} `json:"error"`
			}
			if err := json.Unmarshal(raw, &got); err != nil {
				t.Fatalf("%v: %s", err, raw)
			}
			if !strings.Contains(got.Error.Message, "128 MiB") || !strings.Contains(got.Error.Message, "stream") {
				t.Errorf("error message = %q, want it to name the 128 MiB limit and streaming", got.Error.Message)
			}
			select {
			case <-u.cancelled:
			case <-time.After(10 * time.Second):
				t.Fatal("the upstream request was not cancelled after the limit was reached")
			}
		})
	}
}
