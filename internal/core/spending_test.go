package core

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/internal/link"
	"github.com/stdotwork/pluxy/internal/route"
	"github.com/stdotwork/pluxy/internal/usage"
)

func TestSpendingStopsPaidRequests(t *testing.T) {
	for _, by := range []string{"account", "key"} {
		t.Run(by, func(t *testing.T) {
			r := startRulesCore(t)
			c := r.core
			key := c.keyID(c.Config().ClientKeys[0])
			id := "a"
			if by == "key" {
				id = key
			}
			save := func(rev int, mode string) {
				t.Helper()
				body := fmt.Sprintf(`{"revision":%d,"limits":[{"by":%q,"id":%q,"period":"month","usd":3,"action":%q}]}`, rev, by, id, mode)
				resp := manageCall(t, c.Management(), "PUT", "/spending", body)
				if resp.Code != 200 {
					t.Fatalf("saving: %d %s", resp.Code, resp.Body)
				}
			}
			save(0, "stop")
			cost := 2.0
			e := usage.Event{Account: "a", AccountKind: "api_key", KeyID: key, CostUSD: &cost, Timestamp: time.Now(), Model: "m"}
			c.usage.Add(e)
			r.chat()
			subscription := e
			subscription.AccountKind = usage.KindSubscription
			c.usage.Add(subscription)
			r.chat()
			e.Device = "linked"
			c.usage.Add(e)
			req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(`{"model":"m","messages":[{"role":"user","content":"hi"}]}`))
			req.Header.Set("Authorization", "Bearer "+c.Config().ClientKeys[0])
			req.Header.Set("Content-Type", "application/json")
			rec := httptest.NewRecorder()
			r.handler.ServeHTTP(rec, req)
			if rec.Code != 429 || !strings.Contains(rec.Body.String(), "spend limit") {
				t.Fatalf("paid request: %d %s", rec.Code, rec.Body)
			}
			save(1, "warn")
			r.chat()
		})
	}
}

func TestSpendStopFollowsLentAccountAndExpires(t *testing.T) {
	home := startRulesCore(t).core
	key := home.keyID(home.Config().ClientKeys[0])
	price := 1.50
	home.usage.Add(usage.Event{Timestamp: time.Now(), KeyID: key, Account: "a", AccountKind: "api_key", Model: "m", CostUSD: &price})
	body := fmt.Sprintf(`{"revision":0,"limits":[{"by":"key","id":%q,"period":"day","action":"stop","usd":1},{"by":"account","id":"a","period":"month","action":"stop","usd":1}]}`, key)
	resp := manageCall(t, home.Management(), "PUT", "/spending", body)
	if resp.Code != 200 {
		t.Fatal(resp.Code, resp.Body)
	}
	var persisted spending
	if err := persisted.open(StateDir(home.opts.ConfigPath)); err != nil {
		t.Fatal(err)
	}
	stops := persisted.shared()
	if len(stops) != 2 {
		t.Fatalf("expected both stops from recorded spend, got %v", stops)
	}
	o := homeOwned{Stops: stops}
	limited := o.only([]string{"other"}, nil)
	if len(limited.Stops) != 1 || limited.Stops[0].By != "key" {
		t.Fatalf("unexpected restricted stop list %v", limited.Stops)
	}
	raw, err := json.Marshal(o)
	if err != nil {
		t.Fatal(err)
	}
	device := startRulesCore(t).core
	device.takeHomeSettings(link.HomeSettings{Config: raw})
	paid := route.Account{ID: "local", Kind: "api_key", HomeID: "a", Lent: true}
	now := time.Now()
	if !device.spendBlocked(&paid, nil, now) || device.spendBlocked(&paid, nil, stops[1].Reset) {
		t.Error("loan must stop only through the end of the month")
	}
	paid.Lent = false
	if device.spendBlocked(&paid, nil, now) || !device.spendBlocked(&paid, []string{key}, now) || device.spendBlocked(&paid, []string{key}, stops[0].Reset) {
		t.Error("only a stopped key should affect the local account")
	}
	paid.Kind = "oauth"
	if device.spendBlocked(&paid, []string{key}, now) {
		t.Error("the subscription should still be available")
	}
}

func TestSpendPeriod(t *testing.T) {
	now := time.Date(2028, 2, 29, 23, 59, 0, 0, time.UTC)
	for period, day := range map[string]int{"day": 29, "month": 1} {
		start, end := spendPeriod(now.In(time.FixedZone("east", 11*3600)), period)
		if start.Day() != day || !end.Equal(time.Date(2028, 3, 1, 0, 0, 0, 0, time.UTC)) {
			t.Errorf("%s period %s - %s", period, start, end)
		}
	}
}
