package e2e

import (
	"context"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/next/extensions/codex/codextest"
)

func codexLinkCore(t *testing.T) linkCore {
	t.Helper()
	base, path, _ := runCoreArgs(t, map[string]any{
		"listen":          "127.0.0.1:0",
		"client_keys":     []string{clientKey},
		"management_key":  managementKeyHash,
		"credentials_dir": filepath.Join(t.TempDir(), "credentials"),
		"extension": map[string]any{
			"manifest": filepath.Join(binDir, "codex", "pluxy-extension.json"),
			"accounts": []any{},
		},
	})
	return linkCore{base: base, state: filepath.Join(filepath.Dir(path), "state"),
		env: []string{"PLUXY_URL=" + base, "PLUXY_MANAGEMENT_KEY=" + managementKey}}
}

func TestTwoDevicesRefusedAtOnceCostTheirHomeOneCodexRefresh(t *testing.T) {
	t.Parallel()
	srv := codextest.New(t)
	home := codexLinkCore(t)
	devices := []linkCore{codexLinkCore(t), codexLinkCore(t)}

	var l loginReply
	settings := map[string]any{"base_url": srv.URL + "/backend-api/codex", "auth_base_url": srv.URL}
	if code := manage(t, home.base, "POST", "/accounts", map[string]any{"id": "chatgpt", "method": "device", "settings": settings}, &l); code != http.StatusAccepted ||
		l.Login.Prompt == nil {
		t.Fatalf("starting the login: status %d, %+v", code, l.Login)
	}
	srv.ApproveDevice(l.Login.Prompt.UserCode)
	within(t, 15*time.Second, "the Codex login finishes", func() bool {
		manage(t, home.base, "GET", "/logins/"+l.Login.ID, nil, &l)
		return l.Login.State != "pending"
	})
	if l.Login.State != "done" {
		t.Fatalf("login ended %s: %+v", l.Login.State, l.Login.Error)
	}

	for _, dev := range devices {
		linkDevice(t, home, dev)
		within(t, 10*time.Second, "the device lists the home's account", func() bool {
			return dev.sources(t)["chatgpt"] == "home"
		})
	}

	srv.RefuseToken(srv.LatestAccessToken())
	refreshed := srv.RefreshCalls()
	start := make(chan struct{})
	var wg sync.WaitGroup
	status := make([]int, len(devices))
	text := make([]string, len(devices))
	for i, dev := range devices {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			resp := postPath(t, ctx, dev.base, "/v1/responses", clientKey, `{"model":"gpt-6.1-sol","input":"Say hello"}`)
			b, _ := io.ReadAll(resp.Body)
			resp.Body.Close()
			status[i], text[i] = resp.StatusCode, string(b)
		}()
	}
	close(start)
	wg.Wait()
	for i := range devices {
		if status[i] != http.StatusOK || !strings.Contains(text[i], "Hello from the conformance kit.") {
			t.Errorf("device %d: status %d, body %s", i+1, status[i], text[i])
		}
	}
	refusals := 0
	for _, r := range srv.Log() {
		if r.Status == http.StatusUnauthorized && strings.HasPrefix(r.Path, "/backend-api/codex/") {
			refusals++
		}
	}
	if refusals == 0 {
		t.Error("no request reached the upstream with the refused token")
	}
	if n := srv.RefreshCalls() - refreshed; n != 1 {
		t.Errorf("refresh calls after the token was refused = %d, want 1", n)
	}
}
