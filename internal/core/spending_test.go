package core

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/internal/cred"
	"github.com/stdotwork/pluxy/internal/link"
	"github.com/stdotwork/pluxy/internal/route"
	"github.com/stdotwork/pluxy/internal/usage"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

func TestSpendingStopsPaidRequests(t *testing.T) {
	for _, by := range []string{"account", "key"} {
		t.Run(by, func(t *testing.T) {
			r := startEchoCore(t, func(doc map[string]any) {
				doc["models"] = map[string]any{"prices": map[string]any{"m": map[string]any{"input": 1, "output": 2}}}
			})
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

func TestSpendingEditReportsReservations(t *testing.T) {
	c := startRulesCore(t).core
	m := c.Management()
	save := func(rev int, spent, reserved float64) {
		t.Helper()
		body := fmt.Sprintf(`{"revision":%d,"limits":[{"by":"account","id":"a","period":"day","action":"stop","usd":%d}]}`, rev, rev+1)
		put := manageCall(t, m, "PUT", "/spending", body)
		get := manageCall(t, m, "GET", "/spending", "")
		if put.Code != 200 || get.Code != 200 || put.Body.String() != get.Body.String() {
			t.Fatalf("PUT %d %s, GET %d %s", put.Code, put.Body, get.Code, get.Body)
		}
		var reply spendSettings
		if err := json.Unmarshal(put.Body.Bytes(), &reply); err != nil || len(reply.Limits) != 1 || reply.Limits[0].Spent != spent || reply.Limits[0].Reserved != reserved {
			t.Fatalf("got %s, want %v spent %v reserved", put.Body, spent, reserved)
		}
		if reserved == 0 && strings.Contains(put.Body.String(), `"reserved"`) {
			t.Fatalf("zero reservation should be omitted: %s", put.Body)
		}
	}
	save(0, 0, 0)
	if !c.holdSpend("device", link.SpendRequest{Account: "a", ID: "active", USD: .2}) {
		t.Fatal("reservation refused")
	}
	c.spending.mu.Lock()
	c.spending.saved.Holds = append(c.spending.saved.Holds, spendHold{Account: "a", ID: "expired", USD: .1, Start: time.Now().Add(-24 * time.Hour)})
	c.spending.mu.Unlock()
	save(1, 0, .2)
	cost := .03
	c.usage.Add(usage.Event{Timestamp: time.Now(), Account: "a", AccountKind: "api_key", Device: "device", SpendID: "active", CostUSD: &cost})
	save(2, cost, 0)
}

func TestSimultaneousHoldsShareOneBudget(t *testing.T) {
	c := startRulesCore(t).core
	m := c.Management()
	put := manageCall(t, m, "PUT", "/spending", `{"revision":0,"limits":[{"by":"account","id":"a","period":"day","action":"stop","usd":1}]}`)
	if put.Code != 200 {
		t.Fatal(put.Body.String())
	}
	var wg sync.WaitGroup
	admitted := make(chan link.SpendRequest, 32)
	for i := range 32 {
		wg.Go(func() {
			q := link.SpendRequest{Account: "a", ID: fmt.Sprint(i), USD: .20}
			if c.holdSpend("device", q) {
				admitted <- q
			}
		})
	}
	wg.Wait()
	close(admitted)
	if len(admitted) != 5 {
		t.Fatalf("reserved %d of 32, want 5", len(admitted))
	}
	q := <-admitted
	check := func(spent, held float64) {
		t.Helper()
		var reply spendSettings
		got := manageCall(t, m, "GET", "/spending", "")
		if err := json.Unmarshal(got.Body.Bytes(), &reply); err != nil || len(reply.Limits) != 1 || reply.Limits[0].Spent != spent || reply.Limits[0].Reserved != held || len(reply.Holds) != 0 {
			t.Fatalf("got %s, want %v spent %v held", got.Body, spent, held)
		}
	}
	check(0, 1)
	c.holdSpend("other", link.SpendRequest{Cancel: true, ID: q.ID})
	check(0, 1)
	cost := .03
	c.usage.Add(usage.Event{Timestamp: time.Now(), Account: "a", AccountKind: "api_key", Device: "device", SpendID: q.ID, CostUSD: &cost})
	check(.03, .8)
	var reloaded spending
	if err := reloaded.open(StateDir(c.opts.ConfigPath)); err != nil {
		t.Fatal(err)
	}
	if reloaded.held(reloaded.saved.Limits[0], time.Now()) != .8 {
		t.Fatal("outstanding reservations were lost")
	}
	if c.holdSpend("", link.SpendRequest{Account: "a", ID: "large", USD: .18}) {
		t.Fatal("accepted above the remaining 17 cents")
	}
	if !c.holdSpend("", link.SpendRequest{Account: "a", ID: "fits", USD: .17}) {
		t.Fatal("exact remainder refused")
	}
	check(.03, .97)
	c.holdSpend("", link.SpendRequest{Cancel: true, ID: "fits"})
	check(.03, .8)
}

func TestDeviceAppliesHomeSettingsDuringSpendLimitEdit(t *testing.T) {
	setTestHome(t)
	home, _ := startCoreWith(t, homeConfig)
	device, _ := startCoreWith(t, deviceConfig)
	_, err := device.creds.Create(cred.Record{
		ID: "local", Extension: "test/local", State: cred.StateActive,
		Account:    route.Account{ID: "local"},
		Credential: protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: t.Name()},
	})
	if err != nil {
		t.Fatal(err)
	}
	linkCores(t, home, device)
	waitFor(t, "initial routing", func() bool { return device.Config().Routing.MaxAttempts == 4 })

	m := device.Management()
	stays := m.StaysHere
	m.StaysHere = func(r cred.Record) (*bool, string) {
		update := manageCall(t, home.Management(), "PATCH", "/settings", `{"routing":{"max_attempts":8}}`)
		if update.Code != 200 {
			t.Fatalf("home settings: %d %s", update.Code, update.Body)
		}
		waitFor(t, "updated routing during account lookup", func() bool { return device.Config().Routing.MaxAttempts == 8 })
		return stays(r)
	}
	save := manageCall(t, m, "PUT", "/spending", `{"revision":0,"limits":[{"by":"account","id":"local","period":"day","action":"stop","usd":1}]}`)
	if save.Code != 200 || device.Config().Routing.MaxAttempts != 8 {
		t.Fatalf("spending: %d %s, routing attempts: %d", save.Code, save.Body, device.Config().Routing.MaxAttempts)
	}
}
