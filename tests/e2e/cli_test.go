package e2e

import (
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
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"
)

type cliResult struct {
	stdout, stderr string
	code           int
}

func runCLI(t *testing.T, env []string, args ...string) cliResult {
	t.Helper()
	return runCLIIn(t, t.TempDir(), append([]string{"HOME=" + t.TempDir(), "PATH=" + os.Getenv("PATH")}, env...), args...)
}

func runCLIIn(t *testing.T, dir string, env []string, args ...string) cliResult {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, filepath.Join(binDir, "pluxy"), args...)
	cmd.Env = env
	cmd.Dir = dir
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	code := 0
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		code = exit.ExitCode()
	} else if err != nil {
		t.Fatal(err)
	}
	return cliResult{stdout.String(), stderr.String(), code}
}

var shaFlagShown = regexp.MustCompile(`--sha256 ([0-9a-f]{64})`)

func agreeFlags(t *testing.T, refused cliResult) []string {
	t.Helper()
	var flags []string
	for _, m := range shaFlagShown.FindAllStringSubmatch(refused.stdout+refused.stderr, -1) {
		flags = append(flags, "--sha256", m[1])
	}
	if len(flags) == 0 && strings.Contains(refused.stdout+refused.stderr, "run again with --unverified") {
		flags = []string{"--unverified"}
	}
	if len(flags) == 0 {
		t.Fatalf("the refusal names no digest and no --unverified to run again with: %s", refused)
	}
	return flags
}

func withFlags(args, flags []string) []string {
	at := 2
	if len(args) > 0 && args[0] == "setup" && (len(args) == 1 || args[1] != "apply") {
		at = 1
	}
	out := append([]string{}, args[:at]...)
	out = append(out, flags...)
	return append(out, args[at:]...)
}

func agreeing(t *testing.T, run func(args ...string) cliResult, args ...string) cliResult {
	t.Helper()
	first := run(args...)
	out := first.stdout + first.stderr
	if first.code == 0 || (!shaFlagShown.MatchString(out) && !strings.Contains(out, "run again with --unverified")) {
		return first
	}
	return run(withFlags(args, agreeFlags(t, first))...)
}

func runCLIAgreeing(t *testing.T, env []string, args ...string) cliResult {
	t.Helper()
	return agreeing(t, func(a ...string) cliResult { return runCLI(t, env, a...) }, args...)
}

func runCLIInAgreeing(t *testing.T, dir string, env []string, args ...string) cliResult {
	t.Helper()
	return agreeing(t, func(a ...string) cliResult { return runCLIIn(t, dir, env, a...) }, args...)
}

func (r cliResult) String() string {
	return fmt.Sprintf("exit %d\nstdout: %s\nstderr: %s", r.code, r.stdout, r.stderr)
}

func TestCLIExitCodes(t *testing.T) {
	t.Parallel()
	base := startCore(t, newUpstream(t), func(cfg map[string]any) { cfg["management_key"] = managementKeyHash })
	target := []string{"--url", base, "--key", managementKey}
	waitChecks(t, base, func(states map[string]string) bool {
		state, checked := states["upstream-1"]
		return checked && state != "checking"
	})

	r := runCLI(t, nil, append([]string{"status", "--json"}, target...)...)
	if r.code != 0 || r.stderr != "" {
		t.Fatalf("status --json: %s", r)
	}
	req, _ := http.NewRequest(http.MethodGet, base+"/v0/management/status", nil)
	req.Header.Set("Authorization", "Bearer "+managementKey)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	var fromCLI, fromAPI any
	if err := json.Unmarshal([]byte(r.stdout), &fromCLI); err != nil {
		t.Fatalf("status --json printed no JSON: %v\n%s", err, r)
	}
	_ = json.Unmarshal(body, &fromAPI)
	memory := regexp.MustCompile(`"memory_bytes":\d+`)
	withoutMemory := func(v any) string { return memory.ReplaceAllString(mustJSON(v), `"memory_bytes":0`) }
	if a, b := withoutMemory(fromCLI), withoutMemory(fromAPI); a != b {
		t.Errorf("status --json printed\n%s\nthe API answers\n%s", a, b)
	}
	env := []string{"PLUXY_URL=" + base, "PLUXY_MANAGEMENT_KEY=" + managementKey}
	if r := runCLI(t, env, "status"); r.code != 0 || !strings.Contains(r.stdout, "pluxy/openai-compatible") {
		t.Errorf("status with PLUXY_URL and PLUXY_MANAGEMENT_KEY: %s", r)
	}

	if r := runCLI(t, nil, "status", "--config", filepath.Join(t.TempDir(), "missing.json")); r.code != 5 || r.stdout != "" || r.stderr == "" {
		t.Errorf("status with missing config: %s; want exit 5 and the error on standard error", r)
	}

	for _, args := range [][]string{{"no-such-command"}, {"status", "--no-such-flag"}, {"key", "remove"}} {
		if r := runCLI(t, env, args...); r.code != 2 {
			t.Errorf("%q: %s; want exit 2", args, r)
		}
	}
	if r := runCLI(t, env, "logs"); r.code != 1 || !strings.Contains(r.stderr, "pluxy settings set logs.to_file=true") {
		t.Errorf("logs with file logging off: %s; want exit 1 and how to turn it on", r)
	}

	stopped := "http://127.0.0.1:0"
	if r := runCLI(t, nil, "status", "--json", "--url", stopped, "--key", managementKey); r.code != 3 || r.stdout != "" {
		t.Errorf("status with no core: %s; want exit 3 and nothing on standard output", r)
	}

	r = runCLI(t, nil, "status", "--json", "--url", base, "--key", "wrong-key")
	var apiErr struct {
		Error struct{ Code string } `json:"error"`
	}
	if r.code != 4 || r.stdout != "" || json.Unmarshal([]byte(r.stderr), &apiErr) != nil || apiErr.Error.Code != "unauthorized" {
		t.Errorf("status with a wrong key: %s; want exit 4 and the error object on standard error", r)
	}

	if r := runCLI(t, env, "ext", "enable", "nobody/nothing"); r.code != 5 {
		t.Errorf("ext enable of a package that is not installed: %s; want exit 5", r)
	}

	r = runCLI(t, env, "key", "list", "--json")
	var keys struct {
		Keys []struct{ ID string } `json:"keys"`
	}
	if r.code != 0 || json.Unmarshal([]byte(r.stdout), &keys) != nil || len(keys.Keys) != 1 {
		t.Fatalf("key list --json: %s", r)
	}
	if r := runCLI(t, env, "key", "show", keys.Keys[0].ID); r.code != 0 || r.stdout != clientKey+"\n" || r.stderr != "" {
		t.Errorf("key show: %s; want the client key on standard output", r)
	}
	if r := runCLI(t, env, "key", "show", "no-such-key"); r.code != 5 || r.stdout != "" || strings.Contains(r.stderr, clientKey) {
		t.Errorf("key show of an ID no key has: %s; want exit 5 and no key", r)
	}
	if r := runCLI(t, env, "key", "remove", keys.Keys[0].ID); r.code != 6 || !strings.Contains(r.stderr, "last client key") {
		t.Errorf("removing the last client key: %s; want exit 6", r)
	}
}

func TestCLIServe(t *testing.T) {
	t.Parallel()
	u := newUpstream(t)
	saved := fmt.Sprintf("127.0.0.1:%d", freePort(t))
	cfg := map[string]any{
		"listen":         saved,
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
	dir := t.TempDir()
	b, _ := json.Marshal(cfg)
	path := filepath.Join(dir, "config.json")
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatal(err)
	}
	base, _, err := startCoreArgv(t, filepath.Join(binDir, "pluxy"), "serve", "--config", path, "-listen", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	want := "answers at " + strings.TrimPrefix(base, "http://") + "; " + saved + " is saved for the next restart"
	if r := runCLI(t, nil, "status", "--url", base, "--key", managementKey); r.code != 0 || !strings.Contains(r.stdout, want) {
		t.Errorf("status of a core started with pluxy serve -listen: %s; want %q", r, want)
	}
}

func mustJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

func TestCLIModelRefresh(t *testing.T) {
	t.Parallel()
	var (
		mu     sync.Mutex
		models = []string{"m-cli-1"}
	)
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/v1/models" {
			mu.Lock()
			cur := append([]string(nil), models...)
			mu.Unlock()
			var data []map[string]any
			for _, id := range cur {
				data = append(data, map[string]any{"id": id, "object": "model"})
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"object": "list", "data": data})
			return
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(up.Close)

	base := runCore(t, map[string]any{
		"listen":         "127.0.0.1:0",
		"client_keys":    []string{clientKey},
		"management_key": managementKeyHash,
		"extension": map[string]any{
			"manifest": filepath.Join(binDir, "pluxy-extension.json"),
			"accounts": []any{map[string]any{
				"id":         "upstream-1",
				"settings":   map[string]any{"base_url": up.URL + "/v1"},
				"credential": map[string]any{"kind": "api_key", "api_key": upstreamKey},
			}},
		},
	})
	env := []string{"PLUXY_URL=" + base, "PLUXY_MANAGEMENT_KEY=" + managementKey}

	mu.Lock()
	models = []string{"m-cli-1", "m-cli-2"}
	mu.Unlock()

	r := runCLI(t, env, "model", "refresh", "--json")
	if r.code != 0 || !strings.Contains(r.stdout, "m-cli-2") {
		t.Fatalf("model refresh --json: %s", r)
	}
	if r := runCLI(t, env, "model", "list"); r.code != 0 || !strings.Contains(r.stdout, "m-cli-2") {
		t.Fatalf("model list after refresh: %s", r)
	}
	if r := runCLI(t, env, "model", "refresh", "--account", "upstream-1"); r.code != 0 || !strings.Contains(r.stdout, "upstream-1") {
		t.Fatalf("model refresh --account upstream-1: %s", r)
	}
	if r := runCLI(t, env, "model", "refresh", "--account", "nobody"); r.code != 5 {
		t.Fatalf("model refresh --account nobody: %s; want exit 5", r)
	}
}
