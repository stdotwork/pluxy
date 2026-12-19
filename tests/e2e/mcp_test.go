package e2e

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func TestMCPServesCoreToAnAgent(t *testing.T) {
	t.Parallel()
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v1/models":
			io.WriteString(w, `{"object":"list","data":[{"id":"m-mcp","object":"model"}]}`)
		default:
			w.WriteHeader(http.StatusInternalServerError)
			io.WriteString(w, `{"error":{"message":"the upstream broke","type":"server_error"}}`)
		}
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
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, filepath.Join(binDir, "pluxy"), "mcp", "--url", base)
	cmd.Env = []string{"HOME=" + t.TempDir(), "PATH=" + os.Getenv("PATH"), "PLUXY_MANAGEMENT_KEY=" + managementKey}
	stdin, _ := cmd.StdinPipe()
	stdout, _ := cmd.StdoutPipe()
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	replies := bufio.NewScanner(stdout)
	replies.Buffer(nil, 1<<20)
	ask := func(method, params string) map[string]any {
		t.Helper()
		if _, err := io.WriteString(stdin, `{"jsonrpc":"2.0","id":1,"method":"`+method+`","params":`+params+"}\n"); err != nil {
			t.Fatal(err)
		}
		if !replies.Scan() {
			t.Fatalf("%s: no reply: %v", method, replies.Err())
		}
		var r map[string]any
		if err := json.Unmarshal(replies.Bytes(), &r); err != nil {
			t.Fatalf("%s: %q is not JSON", method, replies.Text())
		}
		return r
	}
	meta := `"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28","io.modelcontextprotocol/clientCapabilities":{}}`
	call := func(tool, args string) map[string]any {
		t.Helper()
		r := ask("tools/call", `{"name":"`+tool+`","arguments":`+args+`,`+meta+`}`)
		res, _ := r["result"].(map[string]any)
		if res == nil || res["isError"] != false {
			t.Fatalf("%s: %v", tool, r)
		}
		var out map[string]any
		content := res["content"].([]any)[0].(map[string]any)["text"].(string)
		if err := json.Unmarshal([]byte(content), &out); err != nil {
			t.Fatalf("%s: %q", tool, content)
		}
		return out
	}

	if r := ask("server/discover", `{`+meta+`}`); r["result"].(map[string]any)["resultType"] != "complete" {
		t.Fatalf("server/discover: %v", r)
	}
	tools := ask("tools/list", `{`+meta+`}`)["result"].(map[string]any)["tools"].([]any)
	if len(tools) < 8 {
		t.Errorf("%d tools", len(tools))
	}
	models := call("models", `{}`)["models"].([]any)
	if len(models) == 0 {
		t.Fatal("no models")
	}
	model := models[0].(map[string]any)["id"].(string)
	order := call("route", `{"model":"`+model+`"}`)["order"].([]any)
	if len(order) != 1 || order[0].(map[string]any)["id"] != "upstream-1" {
		t.Errorf("route %s: %v", model, order)
	}
	resp := post(t, ctx, base, clientKey, `{"model":"m-mcp","messages":[{"role":"user","content":"hi"}]}`)
	io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	if resp.StatusCode < 400 {
		t.Fatalf("a request the upstream cannot answer: %d", resp.StatusCode)
	}
	failed := call("recent_requests", `{"failed":true}`)["requests"].([]any)
	if len(failed) != 1 || failed[0].(map[string]any)["model"] != "m-mcp" || failed[0].(map[string]any)["status"] != float64(resp.StatusCode) {
		t.Errorf("recent failed requests: %v", failed)
	}
	if status := call("status", `{}`); status["providers"] == nil || status["attention"] == nil {
		t.Errorf("status: %v", status)
	}
	if clients := call("clients", `{}`)["clients"].([]any); len(clients) == 0 {
		t.Error("no coding tools listed")
	}
	stdin.Close()
	if err := cmd.Wait(); err != nil {
		t.Errorf("pluxy mcp did not end cleanly when its input closed: %v", err)
	}
}
