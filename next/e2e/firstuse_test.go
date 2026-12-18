package e2e

import (
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestARestartedCoreStartsNoProviderUntilARequestNeedsIt(t *testing.T) {
	t.Parallel()
	pkg := testPackage(t, "0.1.0")
	path := filepath.Join(t.TempDir(), "config.json")
	writeConfig(t, path, map[string]any{
		"listen":         "127.0.0.1:0",
		"client_keys":    []string{clientKey},
		"management_key": managementKeyHash,
		"extension": map[string]any{
			"manifest": filepath.Join(pkg, "pluxy-extension.json"),
			"accounts": []any{map[string]any{"id": "acct", "credential": map[string]any{
				"kind": "oauth", "access_token": "test-token", "data": map[string]any{"login": 1},
			}}},
		},
	})
	bin := filepath.Join(binDir, "pluxy")
	starts := func() int {
		b, _ := os.ReadFile(filepath.Join(pkg, "starts"))
		return strings.Count(string(b), "\n")
	}
	models := func(base string) string {
		t.Helper()
		req, err := http.NewRequest(http.MethodGet, base+"/v1/models", nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+clientKey)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("GET /v1/models: %d %s", resp.StatusCode, b)
		}
		return string(b)
	}

	base, _, stop, err := startCoreStoppable(t, bin, "-config", path)
	if err != nil {
		t.Fatal(err)
	}
	if body := models(base); !strings.Contains(body, `"fake-model"`) {
		t.Fatalf("first core's model list %s; want fake-model, read from the provider", body)
	}
	waitAccountChecked(t, base, "acct")
	stop()
	before := starts()

	base, _, stop, err = startCoreStoppable(t, bin, "-config", path)
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	if c := status(t, base).current(); c.State != "idle" || c.PID != 0 {
		t.Fatalf("after a restart the provider is %+v; want idle with no program", c)
	}
	if body := models(base); !strings.Contains(body, `"fake-model"`) {
		t.Errorf("restarted core's model list %s; want fake-model, kept from the last read", body)
	}
	code, b := management(t, http.MethodGet, base, "/v0/management/login-methods")
	if code != http.StatusOK || !strings.Contains(string(b), "Test API key") {
		t.Errorf("GET /login-methods: %d %s; want the provider's methods", code, b)
	}
	time.Sleep(time.Second)
	if n := starts() - before; n != 0 {
		t.Fatalf("the restarted core started the provider %d times before any request; want none", n)
	}
	if body := askOK(t, base, "fake-model"); !strings.Contains(body, "v=0.1.0") {
		t.Errorf("request answered %s", body)
	}
	if n := starts() - before; n != 1 {
		t.Errorf("the first request started the provider %d times; want once", n)
	}
}

func waitAccountChecked(t *testing.T, base, id string) {
	t.Helper()
	for deadline := time.Now().Add(15 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		code, b := management(t, http.MethodGet, base, "/v0/management/accounts")
		if code == http.StatusOK && strings.Contains(string(b), `"check":{"state":"ok"`) {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("account %s was never checked: %d %s", id, code, b)
		}
	}
}
