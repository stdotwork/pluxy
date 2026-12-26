package e2e

import (
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	mgmt "github.com/stdotwork/pluxy/management"
)

type outageCore struct {
	t    *testing.T
	base string
	down string
}

func startOutageCore(t *testing.T) outageCore {
	t.Helper()
	dir := t.TempDir()
	down := filepath.Join(dir, "down")
	accounts := func(model string, settings map[string]any) []any {
		account := func(name string) map[string]any {
			return map[string]any{"id": name, "models": []string{model}, "settings": settings,
				"credential": map[string]any{"kind": "api_key", "api_key": "sk-fake-" + name}}
		}
		return []any{account(model + "-1"), account(model + "-2")}
	}
	base, _, logs := runCoreArgs(t, map[string]any{
		"listen": "127.0.0.1:0", "client_keys": []string{clientKey}, "management_key": managementKeyHash,
		"extension": map[string]any{"manifest": filepath.Join(testPackageID(t, "test/failing", "1.0.0"), "pluxy-extension.json"),
			"accounts": accounts("first", map[string]any{"down_file": down})},
		"extensions": map[string]any{"test/working": map[string]any{"accounts": accounts("second", nil)}},
	}, append([]string{"-bundled", bundledRegistry(t, map[string]string{"test/working": "testext"})}, noWatch...)...)
	logs.waitFor(t, "config revision 1 active")
	installBundled(t, base, "test/working")
	return outageCore{t, base, down}
}

func (o outageCore) goDown() {
	o.t.Helper()
	if err := os.WriteFile(o.down, nil, 0o600); err != nil {
		o.t.Fatal(err)
	}
}

func (o outageCore) outages() []mgmt.Outage {
	o.t.Helper()
	var r mgmt.OutagesReply
	if code := manage(o.t, o.base, http.MethodGet, "/outages", nil, &r); code != http.StatusOK {
		o.t.Fatalf("GET /outages: %d", code)
	}
	return r.Outages
}

func (o outageCore) want(model string, status int) {
	o.t.Helper()
	if code, body := ask(o.t, o.base, model); code != status {
		o.t.Fatalf("%s: %d %s, want %d", model, code, body, status)
	}
}

func TestAnotherModelAnswersUntilAFailingProviderRecovers(t *testing.T) {
	t.Parallel()
	o := startOutageCore(t)
	o.want("first", http.StatusOK)
	const standIn = "/outages/test/failing/stand-in"
	if code := manage(t, o.base, http.MethodPut, standIn, mgmt.StandInRequest{Model: "second"}, nil); code != http.StatusConflict {
		t.Fatalf("a stand-in for a provider that works: %d, want 409", code)
	}
	o.goDown()
	asked := 0
	for deadline := time.Now().Add(time.Minute); len(o.outages()) == 0; asked++ {
		if time.Now().After(deadline) {
			t.Fatal("no outage after a minute of failures")
		}
		o.want("first", http.StatusServiceUnavailable)
		time.Sleep(200 * time.Millisecond)
	}
	o.want("first", http.StatusServiceUnavailable)
	o.want("second", http.StatusOK)
	out := o.outages()
	if len(out) != 1 {
		t.Fatalf("outages %+v, want one", out)
	}
	got := out[0]
	if got.Provider != "test/failing" || len(got.Accounts) != 2 || got.FailedRequests != asked+1 || got.Status != http.StatusServiceUnavailable || got.Unreached || !got.OthersWork {
		t.Fatalf("outage %+v, want test/failing with %d failed requests on both accounts, others working", got, asked+1)
	}
	if len(got.StandIns) != 1 || got.StandIns[0].Model != "second" || got.StandIns[0].Provider != "test/working" || !got.StandIns[0].CostsPerUse {
		t.Fatalf("stand-ins %+v, want only second, said to cost per use", got.StandIns)
	}
	for model, want := range map[string]int{"first": 422, "nothing": 422, "": 422, "second": 204} {
		if code := manage(t, o.base, http.MethodPut, standIn, mgmt.StandInRequest{Model: model}, nil); code != want {
			t.Fatalf("stand-in %q: %d, want %d", model, code, want)
		}
	}
	o.want("first", http.StatusOK)
	if out := o.outages(); len(out) != 1 || out[0].StandIn != "second" {
		t.Fatalf("with a stand-in: %+v", out)
	}
	var limited mgmt.NewClientKeyReply
	if code := manage(t, o.base, http.MethodPost, "/client-keys", map[string]any{"accounts": []string{"first-1"}}, &limited); code != http.StatusCreated {
		t.Fatalf("a limited key: %d", code)
	}
	if code, body := askWith(t, o.base, "first", limited.Value); code == http.StatusOK {
		t.Fatalf("a key limited to the failing provider was answered by the stand-in: %s", body)
	}
	if code := manage(t, o.base, http.MethodDelete, standIn, nil, nil); code != http.StatusNoContent {
		t.Fatalf("DELETE stand-in: %d", code)
	}
	if code := manage(t, o.base, http.MethodPut, standIn, mgmt.StandInRequest{Model: "second"}, nil); code != http.StatusNoContent {
		t.Fatalf("stand-in again: %d", code)
	}
	if err := os.Remove(o.down); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(time.Minute); len(o.outages()) > 0; time.Sleep(200 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the outage did not end though the provider answers")
		}
		o.want("first", http.StatusOK)
	}
	if code := manage(t, o.base, http.MethodDelete, standIn, nil, nil); code != http.StatusNotFound {
		t.Fatalf("the stand-in outlived the outage: %d", code)
	}
}
