package e2e

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestQuotaReadsWithAMaxAgeServeAFreshReadingAndNeverAskTheProviderForNoQuota(t *testing.T) {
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
	if code := quota("none", ""); code != http.StatusUnprocessableEntity || reads("none") != asked+1 {
		t.Fatalf("a plain read of it: %d, %d provider reads, want 422 and %d: only a read that takes an age is spared", code, reads("none"), asked+1)
	}
}
