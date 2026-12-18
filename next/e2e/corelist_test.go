package e2e

import (
	"context"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	mgmt "github.com/stdotwork/pluxy/next/management"
)

func startTestextCore(t *testing.T, routing map[string]any, accounts ...map[string]any) string {
	t.Helper()
	pkg := testPackageID(t, "test/core-list", "1.0.0")
	list := make([]any, len(accounts))
	for i, a := range accounts {
		list[i] = a
	}
	return runCore(t, map[string]any{
		"listen":         "127.0.0.1:0",
		"client_keys":    []string{clientKey},
		"management_key": managementKeyHash,
		"routing":        routing,
		"extension": map[string]any{
			"manifest": filepath.Join(pkg, "pluxy-extension.json"),
			"accounts": list,
		},
	})
}

func servedBy(t *testing.T, path string) []string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return strings.Fields(string(b))
}

func askModel(t *testing.T, base, model string) (int, string) {
	t.Helper()
	resp := post(t, context.Background(), base, clientKey, `{"model":"`+model+`","messages":[{"role":"user","content":"hi"}]}`)
	raw, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	return resp.StatusCode, string(raw)
}

func writeResetAt(t *testing.T, path string, at time.Time) {
	t.Helper()
	if err := os.WriteFile(path, []byte(strconv.FormatInt(at.Unix(), 10)), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestCoreListEarlyQuotaResetBringsTheAccountBack(t *testing.T) {
	t.Setenv("PLUXY_TEST_CHECK_INTERVAL_MS", "1500")
	dir := t.TempDir()
	exhausted, served := filepath.Join(dir, "exhausted"), filepath.Join(dir, "served")
	resetAt := time.Now().Add(3 * time.Hour)
	writeResetAt(t, exhausted, resetAt)
	base := startTestextCore(t, nil, map[string]any{"id": "a", "settings": map[string]any{"exhausted_file": exhausted, "generate_log": served}})

	if code, body := askModel(t, base, "plain"); code != http.StatusTooManyRequests {
		t.Fatalf("while the window is used up: status %d, want 429: %s", code, body)
	}
	h := accountHealth(t, base, "a")
	if h.State != mgmt.HealthExhausted || h.Until == nil || h.Until.Sub(resetAt).Abs() > 2*time.Second || h.NextCheck == nil {
		t.Fatalf("after the provider named a reset 3 hours away: %+v, want exhausted until then, with a check before it", h)
	}

	if err := os.Remove(exhausted); err != nil {
		t.Fatal(err)
	}
	waitHealth(t, base, "a", "the check to find the window reset early", func(h mgmt.Health) bool { return h.State == mgmt.HealthOK })
	if code, body := askModel(t, base, "plain"); code != http.StatusOK {
		t.Fatalf("after the early reset: status %d, want 200: %s", code, body)
	}
	if got := servedBy(t, served); !slices.Equal(got, []string{"a", "a"}) {
		t.Errorf("requests = %v, want a twice: the refused one and the one after the early reset", got)
	}
}

func TestCoreListOneModelOrKeyDoesNotFreezeItsSiblings(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	exhausted, served := filepath.Join(dir, "exhausted"), filepath.Join(dir, "served")
	base := startTestextCore(t, map[string]any{"strategy": "fill-first"},
		map[string]any{"id": "a", "settings": map[string]any{"exhausted_file": exhausted, "generate_log": served}},
		map[string]any{"id": "b", "settings": map[string]any{"generate_log": served}},
	)

	if code, body := askModel(t, base, "rate-limited"); code != http.StatusTooManyRequests {
		t.Fatalf("rate-limited model: status %d, want 429: %s", code, body)
	}
	if code, body := askModel(t, base, "plain"); code != http.StatusOK {
		t.Fatalf("another model of the same accounts: status %d, want 200: %s", code, body)
	}
	if got := servedBy(t, served); !slices.Equal(got, []string{"a", "b", "a"}) {
		t.Fatalf("requests = %v, want a and b for the rate-limited model, then a again for the other model", got)
	}

	writeResetAt(t, exhausted, time.Now().Add(3*time.Hour))
	for range 2 {
		if code, body := askModel(t, base, "plain"); code != http.StatusOK {
			t.Fatalf("with a's whole key out of quota: status %d, want 200 from b: %s", code, body)
		}
	}
	if code, body := askModel(t, base, "other"); code != http.StatusOK {
		t.Fatalf("a third model with a's key out of quota: status %d, want 200 from b: %s", code, body)
	}
	if got := servedBy(t, served)[3:]; !slices.Equal(got, []string{"a", "b", "b", "b"}) {
		t.Errorf("requests after a's key ran out = %v, want a once, then b for every model", got)
	}
}

func TestCoreListFailedAccountServesAgainAfterItsCooldown(t *testing.T) {
	t.Parallel()
	u := newUpstream(t)
	var refusals atomic.Int32
	u.respond = func(w http.ResponseWriter, r *http.Request, _ []byte) {
		if keyOf(r) == "sk-a" && refusals.Add(1) == 1 {
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Retry-After", "1")
			w.WriteHeader(http.StatusTooManyRequests)
			io.WriteString(w, `{"error":{"message":"Rate limit reached","type":"requests","code":"rate_limit_exceeded"}}`)
			return
		}
		okReply(w)
	}
	base := startCoreAccounts(t, u, map[string]any{"strategy": "fill-first"}, "sk-a", "sk-b")
	postOK(t, base, plainBody)
	postOK(t, base, plainBody)
	if h := accountHealth(t, base, "acct-sk-a"); h.State != mgmt.HealthCooling || h.Until == nil {
		t.Fatalf("acct-sk-a after its 429: %+v, want cooling with an end", h)
	}
	waitHealth(t, base, "acct-sk-a", "the cooldown to end", func(h mgmt.Health) bool { return h.State == mgmt.HealthOK })
	postOK(t, base, plainBody)
	if got, want := usedKeys(u), []string{"sk-a", "sk-b", "sk-b", "sk-a"}; !slices.Equal(got, want) {
		t.Errorf("upstream keys = %v, want %v: out while cooling, first again once the cooldown ends", got, want)
	}
}

func TestCoreListSessionMovesWithItsAccount(t *testing.T) {
	t.Parallel()
	u := newUpstream(t)
	var refuse atomic.Bool
	u.respond = func(w http.ResponseWriter, r *http.Request, _ []byte) {
		if keyOf(r) == "sk-a" && refuse.Load() {
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Retry-After", "1")
			w.WriteHeader(http.StatusTooManyRequests)
			io.WriteString(w, `{"error":{"message":"Rate limit reached","type":"requests","code":"rate_limit_exceeded"}}`)
			return
		}
		okReply(w)
	}
	base := startCoreAccounts(t, u, nil, "sk-a", "sk-b")
	if got := sessionPost(t, base, "session-1"); got == "" {
		t.Fatal("no account named")
	}
	refuse.Store(true)
	moved := sessionPost(t, base, "session-1")
	refuse.Store(false)
	waitHealth(t, base, "acct-sk-a", "the cooldown to end", func(h mgmt.Health) bool { return h.State == mgmt.HealthOK })
	if got := sessionPost(t, base, "session-1"); got != moved {
		t.Errorf("after the first account came back, session-1 went to %s, want %s, the account it moved to", got, moved)
	}
	if got, want := usedKeys(u), []string{"sk-a", "sk-a", "sk-b", "sk-b"}; !slices.Equal(got, want) {
		t.Errorf("upstream keys = %v, want %v", got, want)
	}
}
