package core

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/internal/usage"
	"github.com/stdotwork/pluxy/management"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

func TestAlertDestination(t *testing.T) {
	c := startRulesCore(t).core
	m := c.Management()
	received := make(chan string, 2)
	hook := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		received <- string(b)
		w.WriteHeader(204)
	}))
	defer hook.Close()
	call := func(method, path, body string, want int) string {
		t.Helper()
		rec := manageCall(t, m, method, path, body)
		if rec.Code != want || strings.Contains(rec.Body.String(), "private-topic") {
			t.Fatalf("%s %s: %d %s", method, path, rec.Code, rec.Body)
		}
		return rec.Body.String()
	}
	call("GET", "/alerts", "", 200)
	body := `{"revision":0,"rules":{"low":10},"url":"` + hook.URL + `/private-topic"}`
	call("PUT", "/alerts", body, 200)
	call("PUT", "/alerts", body, 409)
	call("POST", "/alerts/test", "{}", 200)
	if got := <-received; !strings.Contains(got, "test") {
		t.Fatalf("test message %q", got)
	}
	var v struct {
		Connected bool
		Revision  int
	}
	if err := json.Unmarshal([]byte(call("GET", "/alerts", "", 200)), &v); err != nil || !v.Connected || v.Revision != 1 {
		t.Fatal(v, err)
	}
	call("PUT", "/alerts", `{"revision":1,"rules":{"low":100}}`, 400)
	call("PUT", "/alerts", `{"revision":1,"url":"http://example.org/private-topic"}`, 400)
	call("PUT", "/alerts", `{"revision":1,"url":""}`, 200)
	call("POST", "/alerts/test", "{}", 400)
}

func TestAlertTransitions(t *testing.T) {
	now := time.Now()
	conditions := func(used float64) map[string]string {
		out := map[string]string{}
		a := management.Account{ID: "a", Quota: &management.QuotaReply{FetchedAt: now, Quota: &protocol.Quota{Limits: []protocol.QuotaLimit{
			{ID: "five", UsedPercent: &used}, {ID: "weekly", UsedPercent: &used},
		}}}}
		quotaConditions(out, a, 10, now)
		return out
	}
	before := map[string]string(nil)
	for _, step := range []struct {
		used float64
		want string
	}{{92, ""}, {93, ""}, {45, ""}, {90, "10%"}, {95, ""}, {100, "used up"}, {100, ""}, {25, "again"}, {24, ""}} {
		current := conditions(step.used)
		changes := alertChanges(before, current, true)
		if step.want == "" && len(changes) > 0 || step.want != "" && (len(changes) != 1 || !strings.Contains(changes[0], step.want)) {
			t.Fatalf("used %v, got %q, want %q", step.used, changes, step.want)
		}
		before = current
	}
}

func TestAlertActivity(t *testing.T) {
	now := time.Now()
	price := 3.0
	events := []usage.Event{
		{Timestamp: now, KeyID: "a", CostUSD: &price, AccountKind: usage.KindSubscription},
		{Timestamp: now, KeyID: "b", CostUSD: &price, AccountKind: "api_key"},
		{Timestamp: now.Add(-time.Hour * 2), KeyID: "a", CostUSD: &price, AccountKind: "api_key"},
	}
	rules := alertRules{Spend: 5, Requests: 2}
	out := map[string]string{}
	activityConditions(out, rules, events, now)
	if len(out) != 0 {
		t.Fatal(out)
	}
	activityConditions(out, rules, append(events, events[1]), now)
	if len(out) != 2 || out["spend"] == "" || out["requests/b"] == "" {
		t.Fatal(out)
	}
}
