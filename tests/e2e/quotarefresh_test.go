package e2e

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	mgmt "github.com/stdotwork/pluxy/management"
)

func TestQuotaReadsWithAMaxAgeServeAFreshReadingAndNeverAskTheProviderForNoQuota(t *testing.T) {
	t.Parallel()
	pkg := testPackageID(t, "test/quotarefresh", "1.0.0")
	dir := t.TempDir()
	logOf := func(id string) string { return filepath.Join(dir, id+".log") }
	reads := func(id string) int {
		b, err := os.ReadFile(logOf(id))
		if err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
		return len(strings.Fields(string(b))) / 2
	}
	base := runCore(t, map[string]any{
		"listen":         "127.0.0.1:0",
		"client_keys":    []string{clientKey},
		"management_key": managementKeyHash,
		"extension": map[string]any{
			"manifest": filepath.Join(pkg, "pluxy-extension.json"),
			"accounts": []any{
				map[string]any{"id": "read", "settings": map[string]any{"quota_log": logOf("read")}},
				map[string]any{"id": "none", "settings": map[string]any{"quota_log": logOf("none"), "no_quota": true}},
			},
		},
		"routing": map[string]any{"quota_refresh_ms": 3_600_000},
	})
	quota := func(id, query string) int {
		code, _ := mcall(t, base, managementKey, http.MethodGet, "/accounts/"+id+"/quota"+query, nil)
		return code
	}

	if code := quota("read", ""); code != http.StatusOK {
		t.Fatalf("a plain read: %d", code)
	}
	start := reads("read")
	if code := quota("read", "?max_age=5m"); code != http.StatusOK || reads("read") != start {
		t.Fatalf("a read that accepts a 5 minute old reading: %d, %d provider reads, want 200 and still %d", code, reads("read"), start)
	}
	if code := quota("read", ""); code != http.StatusOK || reads("read") != start+1 {
		t.Fatalf("a plain read after it: %d, %d provider reads, want 200 and %d", code, reads("read"), start+1)
	}
	if code := quota("read", "?max_age=0s"); code != http.StatusOK || reads("read") != start+2 {
		t.Fatalf("a read that accepts no age: %d, %d provider reads, want 200 and %d", code, reads("read"), start+2)
	}
	if code := quota("read", "?max_age=soon"); code != http.StatusBadRequest {
		t.Fatalf("a read with a max_age that is no duration: %d, want 400", code)
	}

	if code := quota("none", "?max_age=2m"); code != http.StatusUnprocessableEntity {
		t.Fatalf("a read of an account with no quota: %d, want 422", code)
	}
	asked := reads("none")
	for range 5 {
		if code := quota("none", "?max_age=2m"); code != http.StatusUnprocessableEntity {
			t.Fatalf("a repeated read of an account with no quota: %d, want 422", code)
		}
	}
	if got := reads("none"); got != asked {
		t.Fatalf("the provider was asked %d times for an account it said has no quota, want it to stay at %d", got, asked)
	}
	var listed struct {
		Accounts []struct {
			ID      string `json:"id"`
			NoQuota string `json:"no_quota"`
		} `json:"accounts"`
	}
	if code, body := mcall(t, base, managementKey, http.MethodGet, "/accounts", nil); code != http.StatusOK || json.Unmarshal(body, &listed) != nil {
		t.Fatalf("GET /accounts: %d %s", code, body)
	}
	for _, a := range listed.Accounts {
		if (a.ID == "none") != (a.NoQuota != "") {
			t.Errorf("account %s lists no_quota %q: want it only on the account the provider said has none, so the panel does not ask", a.ID, a.NoQuota)
		}
	}
	if code := quota("none", ""); code != http.StatusUnprocessableEntity || reads("none") != asked+1 {
		t.Fatalf("a plain read of it: %d, %d provider reads, want 422 and %d: only a read that takes an age is spared", code, reads("none"), asked+1)
	}
}

func TestQuotaOfATurnedOffAccountIsItsLastReadingOrHowToTurnItOn(t *testing.T) {
	t.Parallel()
	pkg := testPackageID(t, "test/quotarefresh", "1.0.0")
	dir := t.TempDir()
	log := filepath.Join(dir, "read.log")
	reads := func() int {
		b, err := os.ReadFile(log)
		if err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
		return len(strings.Fields(string(b))) / 2
	}
	base := runCore(t, map[string]any{
		"listen":         "127.0.0.1:0",
		"client_keys":    []string{clientKey},
		"management_key": managementKeyHash,
		"extension": map[string]any{
			"manifest": filepath.Join(pkg, "pluxy-extension.json"),
			"accounts": []any{
				map[string]any{"id": "read", "settings": map[string]any{"quota_log": log}},
				map[string]any{"id": "never", "settings": map[string]any{"quota_log": log, "no_quota": true}},
			},
		},
		"routing": map[string]any{"quota_refresh_ms": 3_600_000},
	})
	var before mgmt.QuotaReply
	if code := manage(t, base, http.MethodGet, "/accounts/read/quota", nil, &before); code != http.StatusOK || before.Quota == nil {
		t.Fatalf("a read while on: %d %+v", code, before)
	}
	asked := reads()
	if code := manage(t, base, http.MethodPatch, "/accounts/read", map[string]any{"disabled": true}, nil); code != http.StatusOK {
		t.Fatalf("turning it off: %d", code)
	}
	var after mgmt.QuotaReply
	if code := manage(t, base, http.MethodGet, "/accounts/read/quota", nil, &after); code != http.StatusOK || after.Quota == nil || !after.FetchedAt.Equal(before.FetchedAt) {
		t.Fatalf("a read while off: %d %+v, want 200 and the reading from %v", code, after, before.FetchedAt)
	}
	if got := reads(); got != asked {
		t.Fatalf("the provider was asked %d times, want it left alone at %d for a turned-off account", got, asked)
	}
	if code := manage(t, base, http.MethodPatch, "/accounts/never", map[string]any{"disabled": true}, nil); code != http.StatusOK {
		t.Fatalf("turning the other off: %d", code)
	}
	code, body := mcall(t, base, managementKey, http.MethodGet, "/accounts/never/quota", nil)
	if code != http.StatusConflict || !strings.Contains(string(body), "is turned off") || !strings.Contains(string(body), "pluxy account enable never") {
		t.Fatalf("a read of an account turned off with no reading: %d %s, want 409 that says how to turn it on", code, body)
	}
	if got := reads(); got != asked {
		t.Fatalf("the provider was asked %d times, want %d", got, asked)
	}
}

func TestQuotaFollowsTheProviderWhenAnAccountIDIsReused(t *testing.T) {
	first := testPackageID(t, "test/first", "1.0.0")
	second := testPackageID(t, "test/second", "1.0.0")
	path := filepath.Join(t.TempDir(), "config.json")
	use := func(pkg, plan string) {
		writeConfig(t, path, map[string]any{
			"listen":         "127.0.0.1:0",
			"client_keys":    []string{clientKey},
			"management_key": managementKeyHash,
			"routing":        map[string]any{"quota_refresh_ms": 0},
			"extension": map[string]any{
				"manifest": filepath.Join(pkg, "pluxy-extension.json"),
				"accounts": []any{map[string]any{"id": "one", "settings": map[string]any{"plan": plan, "no_limits": true}}},
			},
		})
	}
	start := func() (string, func()) {
		base, _, stop, err := startCoreStoppable(t, filepath.Join(binDir, "pluxy"), "-config", path, "-watch-interval", "0")
		if err != nil {
			t.Fatal(err)
		}
		return base, stop
	}
	read := func(base, want string) {
		t.Helper()
		var got mgmt.QuotaReply
		if code := manage(t, base, http.MethodGet, "/accounts/one/quota?max_age=120s", nil, &got); code != http.StatusOK || got.Quota == nil || got.Quota.Plan != want {
			t.Errorf("quota status %d, reading %v, want plan %s", code, got.Quota, want)
		}
	}
	use(first, "first")
	base, stop := start()
	read(base, "first")
	use(second, "second")
	if code, _ := reload(t, base); code != http.StatusOK {
		t.Fatalf("reload %d", code)
	}
	if got := accountQuota(t, base, "one"); got != nil {
		t.Errorf("list after replacing provider still has a reading")
	}
	read(base, "second")
	use(second, "changed settings")
	if code, _ := reload(t, base); code != http.StatusOK {
		t.Fatalf("reload %d", code)
	}
	read(base, "second")
	stop()
	base, stop = start()
	read(base, "second")
	stop()
	use(first, "first again")
	base, stop = start()
	defer stop()
	if got := accountQuota(t, base, "one"); got != nil {
		t.Errorf("restart restored another provider's reading")
	}
	read(base, "first again")
}
