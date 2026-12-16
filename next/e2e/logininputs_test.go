package e2e

import (
	"net/http"
	"path/filepath"
	"strings"
	"testing"
)

func TestManageAccountsRefuseInputsALoginMethodDoesNotTake(t *testing.T) {
	t.Parallel()
	pkg := testPackage(t, "0.1.0")
	base := runCore(t, map[string]any{
		"listen": "127.0.0.1:0", "client_keys": []string{clientKey}, "management_key": managementKeyHash,
		"credentials_dir": filepath.Join(t.TempDir(), "credentials"),
		"extension":       map[string]any{"manifest": filepath.Join(pkg, "pluxy-extension.json"), "accounts": []any{}},
	})
	var e struct {
		Error struct{ Code, Message string }
	}
	code := manage(t, base, "POST", "/accounts", map[string]any{"id": "gateway", "method": "api_key",
		"input": map[string]string{"api_key": "k", "base_url": "https://fake.example/v1"}}, &e)
	if code != http.StatusBadRequest || e.Error.Code != "invalid_request" ||
		!strings.Contains(e.Error.Message, `no input "base_url"`) || !strings.Contains(e.Error.Message, "api_key, label") {
		t.Fatalf("POST /accounts with an input the method does not list: %d, %+v; want 400 naming base_url and the inputs it takes", code, e)
	}
	code = manage(t, base, "POST", "/accounts", map[string]any{"id": "gateway", "method": "device",
		"input": map[string]string{"typo": "x"}}, &e)
	if code != http.StatusBadRequest || !strings.Contains(e.Error.Message, `no input "typo"`) || !strings.Contains(e.Error.Message, "takes no inputs") {
		t.Fatalf("POST /accounts of a method with no inputs: %d, %+v; want 400", code, e)
	}
	var accounts struct{ Accounts []struct{ ID string } }
	manage(t, base, "GET", "/accounts", nil, &accounts)
	for _, a := range accounts.Accounts {
		if a.ID == "gateway" {
			t.Fatalf("a refused sign-in added account %q", a.ID)
		}
	}
	var l loginReply
	if code := manage(t, base, "POST", "/accounts", map[string]any{"id": "gateway", "method": "api_key",
		"input": map[string]string{"api_key": "k", "label": "Mine"}}, &l); code != http.StatusAccepted {
		t.Fatalf("POST /accounts with the inputs the method lists: %d", code)
	}
	if code := manage(t, base, "POST", "/accounts/gateway/login", map[string]any{"method": "api_key",
		"input": map[string]string{"api_key": "k", "base_url": "x"}}, &e); code != http.StatusBadRequest || !strings.Contains(e.Error.Message, `no input "base_url"`) {
		t.Fatalf("POST /accounts/{id}/login with an input the method does not list: %d, %+v; want 400", code, e)
	}
}
