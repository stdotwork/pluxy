package e2e

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	mgmt "github.com/stdotwork/pluxy/next/management"
)

func accountQuota(t *testing.T, base, id string) *mgmt.QuotaReply {
	t.Helper()
	code, b := mcall(t, base, managementKey, http.MethodGet, "/accounts", nil)
	if code != http.StatusOK {
		t.Fatalf("GET /accounts: %d %s", code, b)
	}
	var r mgmt.AccountsReply
	if err := json.Unmarshal(b, &r); err != nil {
		t.Fatal(err)
	}
	for _, a := range r.Accounts {
		if a.ID == id {
			return a.Quota
		}
	}
	t.Fatalf("GET /accounts has no account %q: %s", id, b)
	return nil
}

func fiveHourUsed(q *mgmt.QuotaReply) float64 {
	if q == nil || q.Quota == nil {
		return -1
	}
	for _, l := range q.Quota.Limits {
		if l.ID == "five_hour" && l.UsedPercent != nil {
			return *l.UsedPercent
		}
	}
	return -1
}

func TestRepliesMoveTheQuotaReadingAndItSurvivesARestart(t *testing.T) {
	t.Setenv("PLUXY_TEST_CHECK_INTERVAL_MS", "1500")
	pkg := testPackageID(t, "test/replyquota", "1.0.0")
	quotaLog := filepath.Join(t.TempDir(), "quota.log")
	reads := func() int {
		b, err := os.ReadFile(quotaLog)
		if err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
		return len(strings.Fields(string(b))) / 2
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	writeConfig(t, path, map[string]any{
		"listen":         "127.0.0.1:0",
		"client_keys":    []string{clientKey},
		"management_key": managementKeyHash,
		"extension": map[string]any{
			"manifest": filepath.Join(pkg, "pluxy-extension.json"),
			"accounts": []any{map[string]any{"id": "a", "settings": map[string]any{
				"reply_quota": true, "quota_log": quotaLog, "five_hour_percent": 10,
				"five_hour_resets_at": time.Now().Add(3 * time.Hour).Unix(),
			}}},
		},
	})
	bin := filepath.Join(binDir, "pluxy")
	base, _, stop, err := startCoreStoppable(t, bin, "-config", path)
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(30 * time.Second)
	for accountQuota(t, base, "a") == nil {
		if time.Now().After(deadline) {
			t.Fatal("no quota reading 30 s after start")
		}
		time.Sleep(50 * time.Millisecond)
	}
	if q := accountQuota(t, base, "a"); q.Source != "check" || fiveHourUsed(q) != 10 || reads() != 1 {
		t.Fatalf("reading at start = %+v (five_hour %v), %d reads, want one check at 10%%", q, fiveHourUsed(q), reads())
	}

	const body = `{"model":"plain","messages":[{"role":"user","content":"hi"}]}`
	for range 3 {
		postOK(t, base, body)
	}
	q := accountQuota(t, base, "a")
	if q.Source != "reply" || fiveHourUsed(q) != 13 || q.Quota.Plan != "Test plan" {
		t.Fatalf("reading after 3 replies = %+v (five_hour %v), want 13%% from the replies with the check's plan kept", q, fiveHourUsed(q))
	}
	time.Sleep(2 * time.Second)
	if n := reads(); n != 1 {
		t.Fatalf("quota reads after 3 replies = %d, want only the one at start", n)
	}
	stop()

	for _, name := range []string{"quota.json", "quota-history.jsonl"} {
		b, err := os.ReadFile(filepath.Join(dir, "state", name))
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(b), `"raw"`) {
			t.Errorf("%s keeps the provider's reply: %s", name, b)
		}
	}

	base, _, _, err = startCoreStoppable(t, bin, "-config", path)
	if err != nil {
		t.Fatal(err)
	}
	if q := accountQuota(t, base, "a"); q == nil || q.Source != "reply" || fiveHourUsed(q) != 13 {
		t.Fatalf("reading after the restart = %+v, want the last reply's 13%%", q)
	}
	time.Sleep(2 * time.Second)
	if n := reads(); n != 1 {
		t.Errorf("quota reads after the restart = %d, want none: the kept reading is fresh", n)
	}

	code, b := mcall(t, base, managementKey, http.MethodGet, "/accounts/a/quota/history?since=1h", nil)
	if code != http.StatusOK {
		t.Fatalf("GET /accounts/a/quota/history: %d %s", code, b)
	}
	var h mgmt.QuotaHistoryReply
	if err := json.Unmarshal(b, &h); err != nil {
		t.Fatal(err)
	}
	if h.Account != "a" || len(h.Readings) < 2 || h.Readings[0].Source != "check" || h.Readings[len(h.Readings)-1].Source != "reply" ||
		fiveHourUsed(&h.Readings[0]) != 10 || fiveHourUsed(&h.Readings[len(h.Readings)-1]) != 13 {
		t.Fatalf("history = %s, want the check at 10%% first and the last reply at 13%% last", b)
	}
	if code, b := mcall(t, base, managementKey, http.MethodGet, "/accounts/nope/quota/history", nil); code != http.StatusNotFound {
		t.Errorf("history of an unknown account: %d %s, want 404", code, b)
	}
	if code, b := mcall(t, base, managementKey, http.MethodGet, "/accounts/a/quota/history?since=yesterday", nil); code != http.StatusBadRequest {
		t.Errorf("history with a bad since: %d %s, want 400", code, b)
	}
}
