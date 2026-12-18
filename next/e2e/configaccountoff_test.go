package e2e

import (
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	mgmt "github.com/stdotwork/pluxy/next/management"
)

func TestConfigAccountTurnedOffStaysOffAfterRestart(t *testing.T) {
	t.Parallel()
	pkg := testPackageID(t, "test/health", "1.0.0")
	logPath := filepath.Join(t.TempDir(), "generate.log")
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	writeConfig(t, path, map[string]any{
		"listen":         "127.0.0.1:0",
		"client_keys":    []string{clientKey},
		"management_key": managementKeyHash,
		"extension": map[string]any{
			"manifest": filepath.Join(pkg, "pluxy-extension.json"),
			"accounts": []any{
				map[string]any{"id": "a", "settings": map[string]any{"generate_log": logPath}},
				map[string]any{"id": "b", "settings": map[string]any{"generate_log": logPath}},
			},
		},
	})
	served := func() []string {
		b, err := os.ReadFile(logPath)
		if err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
		return strings.Fields(string(b))
	}
	const body = `{"model":"plain","messages":[{"role":"user","content":"hi"}]}`
	bin := filepath.Join(binDir, "pluxy")

	base, _, stop, err := startCoreStoppable(t, bin, "-config", path)
	if err != nil {
		t.Fatal(err)
	}
	target := []string{"--url", base, "--key", managementKey}
	cli := func(args ...string) cliResult {
		t.Helper()
		return runCLI(t, nil, append(args, target...)...)
	}

	if r := cli("account", "disable", "a"); r.code != 0 || r.stdout != "account a disabled\n" {
		t.Fatalf("account disable a: %s", r)
	}
	if h := accountHealth(t, base, "a"); h.State != mgmt.HealthDisabled {
		t.Fatalf("a after account disable: %+v, want disabled", h)
	}
	var listed mgmt.AccountsReply
	if code := manage(t, base, http.MethodGet, "/accounts", nil, &listed); code != http.StatusOK {
		t.Fatalf("GET /accounts: %d", code)
	}
	for _, a := range listed.Accounts {
		if a.ID == "a" && (!a.Disabled || a.Source != "config") || a.ID == "b" && a.Disabled {
			t.Errorf("GET /accounts lists %s as disabled=%v source=%s", a.ID, a.Disabled, a.Source)
		}
	}
	for range 3 {
		postOK(t, base, body)
	}
	if got := served(); !slices.Equal(got, []string{"b", "b", "b"}) {
		t.Fatalf("requests with a turned off = %v, want b alone", got)
	}
	stop()

	file := filepath.Join(dir, "state", "turned-off.json")
	if fi, err := os.Stat(file); err != nil || !ownerOnly(t, file) {
		t.Fatalf("%s: %v %v, want a file with mode 0600", file, fi, err)
	}
	if b, _ := os.ReadFile(file); !strings.Contains(string(b), `"a"`) || strings.Contains(string(b), `"b"`) {
		t.Errorf("%s holds %s, want a alone", file, b)
	}

	base, _, _, err = startCoreStoppable(t, bin, "-config", path)
	if err != nil {
		t.Fatal(err)
	}
	target = []string{"--url", base, "--key", managementKey}
	if h := accountHealth(t, base, "a"); h.State != mgmt.HealthDisabled {
		t.Fatalf("a after the restart: %+v, want disabled", h)
	}
	for range 3 {
		postOK(t, base, body)
	}
	if got := served()[3:]; !slices.Equal(got, []string{"b", "b", "b"}) {
		t.Fatalf("requests after the restart = %v, want b alone", got)
	}
	if r := cli("account", "list"); r.code != 0 || !strings.Contains(r.stdout, "disabled") {
		t.Fatalf("account list: %s", r)
	}

	if r := cli("account", "enable", "a"); r.code != 0 || r.stdout != "account a enabled\n" {
		t.Fatalf("account enable a: %s", r)
	}
	if h := accountHealth(t, base, "a"); h.State != mgmt.HealthOK {
		t.Fatalf("a after account enable: %+v, want ok", h)
	}
	if r := cli("model", "refresh", "--account", "a"); r.code != 0 || !strings.Contains(r.stdout, "\na ") {
		t.Fatalf("model refresh --account a: %s", r)
	}
	for range 4 {
		postOK(t, base, body)
	}
	if got := served()[6:]; !slices.Contains(got, "a") || !slices.Contains(got, "b") {
		t.Errorf("requests after turning a on = %v, want a and b both", got)
	}
}
