package e2e

import (
	"net/http"
	"path/filepath"
	"testing"

	"github.com/stdotwork/pluxy/next/examples/oauth/oauthtest"
)

type verifyAuthFileCore struct {
	t          *testing.T
	srv        *oauthtest.Server
	configPath string
	credDir    string
}

func newVerifyAuthFileCore(t *testing.T) *verifyAuthFileCore {
	t.Helper()
	dir := t.TempDir()
	c := &verifyAuthFileCore{
		t:          t,
		srv:        oauthtest.New(t),
		configPath: filepath.Join(dir, "config.json"),
		credDir:    filepath.Join(dir, "credentials"),
	}
	writeConfig(t, c.configPath, map[string]any{
		"listen":          "127.0.0.1:0",
		"client_keys":     []string{clientKey},
		"management_key":  managementKeyHash,
		"credentials_dir": c.credDir,
		"extension": map[string]any{
			"manifest": filepath.Join(binDir, "oauth", "pluxy-extension.json"),
			"accounts": []any{},
		},
	})
	return c
}

func (c *verifyAuthFileCore) start() (string, func()) {
	c.t.Helper()
	base, _, stop, err := c.tryStart()
	if err != nil {
		c.t.Fatal(err)
	}
	return base, stop
}

func (c *verifyAuthFileCore) tryStart() (string, *coreLog, func(), error) {
	c.t.Helper()
	argv := append([]string{"-config", c.configPath}, noWatch...)
	return startCoreStoppable(c.t, filepath.Join(binDir, "pluxy"), argv...)
}

func TestVerifyAuthFilePatchPreservesFieldsAcrossRestart(t *testing.T) {
	t.Parallel()
	c := newVerifyAuthFileCore(t)
	base, stop := c.start()
	deviceLogin(t, base, c.srv, "work")

	var changed struct{ Account accountView }
	if code := manage(t, base, "PATCH", "/accounts/work", map[string]any{"priority": 3}, &changed); code != http.StatusOK {
		t.Fatalf("PATCH priority: %d", code)
	}
	if changed.Account.Priority != 3 || changed.Account.Disabled {
		t.Fatalf("after PATCH priority: %+v", changed.Account)
	}

	var disabled struct{ Account accountView }
	if code := manage(t, base, "PATCH", "/accounts/work", map[string]any{"disabled": true}, &disabled); code != http.StatusOK {
		t.Fatalf("PATCH disabled: %d", code)
	}
	if !disabled.Account.Disabled || disabled.Account.Priority != 3 {
		t.Fatalf("disabled-only PATCH lost a field: %+v", disabled.Account)
	}
	if a := getAccount(t, base, "work"); !a.Disabled || a.Priority != 3 {
		t.Fatalf("listed after the two PATCHes: %+v", a)
	}

	stop()
	base, _ = c.start()
	a := getAccount(t, base, "work")
	if !a.Disabled || a.Priority != 3 {
		t.Fatalf("after restart: disabled %v, priority %d; want true and 3", a.Disabled, a.Priority)
	}
}
