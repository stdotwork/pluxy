package core

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/stdotwork/pluxy/internal/link"
	"github.com/stdotwork/pluxy/internal/route"
	"github.com/stdotwork/pluxy/internal/server"
	"github.com/stdotwork/pluxy/internal/usage"
	"github.com/stdotwork/pluxy/management"
	"github.com/stdotwork/pluxy/sdk/llm"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

func startPricedDevice(t *testing.T, key string) *rulesCore {
	t.Helper()
	return startEchoCore(t, func(doc map[string]any) {
		doc["client_keys"] = []string{key}
		doc["models"] = map[string]any{"prices": map[string]any{"priced": map[string]any{"input": 1, "output": 2}}}
		doc["extension"].(map[string]any)["accounts"].([]any)[0].(map[string]any)["models"] = []string{"priced"}
	})
}

func singleSpendRule(t *testing.T, c *Core) spendRule {
	t.Helper()
	r := manageCall(t, c.Management(), "GET", "/spending", "")
	var reply spendSettings
	if r.Code != 200 || json.Unmarshal(r.Body.Bytes(), &reply) != nil || len(reply.Limits) != 1 {
		t.Fatal(r.Code, r.Body)
	}
	return reply.Limits[0]
}

func startPricedUpload(t *testing.T, api *rulesCore, key string) func() int {
	t.Helper()
	reader, writer := io.Pipe()
	body := io.MultiReader(strings.NewReader(`{"model":"priced","messages":[{"role":"user","content":"hi"}]}`), reader)
	req := httptest.NewRequest("POST", "/v1/chat/completions", body)
	req.Header.Set("Authorization", "Bearer "+key)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	done := make(chan struct{})
	go func() { defer close(done); api.handler.ServeHTTP(rec, req) }()
	t.Cleanup(func() { writer.Close(); <-done })
	waitFor(t, "upload started", func() bool { return api.core.requests.Len() == 1 })
	return func() int { writer.Close(); <-done; return rec.Code }
}

func TestSharedKeyUsageCountsOnEachComputer(t *testing.T) {
	setTestHome(t)
	home := startLinkCore(t)
	shared := newKeyOn(t, home, "/client-keys", "Desk")
	api := startPricedDevice(t, shared.Value)
	device := api.core
	own := device.keyID(shared.Value)
	if own == shared.Key.ID {
		t.Fatal("the two installations need distinct key IDs")
	}
	if r := manageCall(t, device.Management(), "PATCH", "/client-keys/"+own, `{"label":"Laptop"}`); r.Code != 200 {
		t.Fatal(r.Code, r.Body)
	}
	for c, id := range map[*Core]string{home: shared.Key.ID, device: own} {
		body := fmt.Sprintf(`{"revision":0,"limits":[{"by":"key","id":%q,"period":"month","action":"stop","usd":0.01}]}`, id)
		if r := manageCall(t, c.Management(), "PUT", "/spending", body); r.Code != 200 {
			t.Fatal(r.Code, r.Body)
		}
	}
	linkCores(t, home, device)
	waitFor(t, "shared key and limit", func() bool {
		if device.Config().KeyLabel(shared.Key.ID) != "Desk" {
			return false
		}
		device.spending.mu.RLock()
		defer device.spending.mu.RUnlock()
		return len(device.spending.home) == 1 && device.spending.home[0].ID == shared.Key.ID
	})

	if status := startPricedUpload(t, api, shared.Value)(); status != 200 {
		t.Fatalf("paid request returned %d", status)
	}
	waitFor(t, "usage delivered", func() bool {
		s := linkOf(t, device)
		return s.UsagePending != nil && *s.UsagePending == 0
	})
	check := func(c *Core, id, label string) {
		t.Helper()
		events := c.usage.Events(usage.Filter{}, 0, 2).Events
		if len(events) != 1 || events[0].KeyID != id || events[0].Label != label || events[0].SpendID == "" {
			t.Errorf("%s: expected one reserved request under this computer's key and label", label)
		}
		if l := singleSpendRule(t, c); l.Reserved != 0 || l.Spent != .000012 {
			t.Errorf("%s: reserved %v and spent %v, want 0 and 0.000012", label, l.Reserved, l.Spent)
		}
	}
	check(device, own, "Laptop")
	check(home, shared.Key.ID, "Desk")
}

func TestSpendReservationsStayOnTheRequestsLink(t *testing.T) {
	setTestHome(t)
	old, next := startLinkCore(t), startLinkCore(t)
	api := startPricedDevice(t, newKey())
	device := api.core
	limit := func(c *Core) string {
		t.Helper()
		id := c.keyID(c.Config().ClientKeys[0])
		body := fmt.Sprintf(`{"revision":0,"limits":[{"by":"key","id":%q,"period":"day","action":"stop","usd":0.01}]}`, id)
		if r := manageCall(t, c.Management(), "PUT", "/spending", body); r.Code != 200 {
			t.Fatal(r.Code, r.Body)
		}
		return id
	}
	ready := func(key string) {
		t.Helper()
		waitFor(t, "home key and limit", func() bool {
			if _, _, ok := device.Config().CallerWithKey(key); !ok {
				return false
			}
			device.spending.mu.RLock()
			defer device.spending.mu.RUnlock()
			return len(device.spending.home) == 1 && device.spending.home[0].ID == key
		})
	}
	local, first, second := limit(device), limit(old), limit(next)
	linkCores(t, old, device)
	ready(first)
	_, release, why := device.reserveSpend(t.Context(), &route.Account{ID: "paid", Kind: "api_key"}, []string{local, first}, llm.Request{Model: "priced"})
	if why != "" || release == nil || singleSpendRule(t, device).Reserved == 0 || singleSpendRule(t, old).Reserved == 0 {
		t.Fatalf("expected local and home reservations: %s", why)
	}

	finishOld := startPricedUpload(t, api, next.Config().ClientKeys[0])
	old.home.Stop()
	waitFor(t, "offline", func() bool { return linkOf(t, device).Connection == management.ConnectionOffline })
	var messages atomic.Int32
	next.home.OnSpend(func(id string, q link.SpendRequest) bool {
		messages.Add(1)
		return next.holdSpend(id, q)
	})
	code, err := next.home.NewCode(1, 0, []string{serveLink(t, next)}, nil)
	if err != nil {
		t.Fatal(err)
	}
	path := "/link/switch/" + linkOf(t, device).SwitchRevision
	if r := manageCall(t, device.Management(), "POST", path, `{"address":"`+code.Join+`"}`); r.Code != 200 {
		t.Fatalf("switch = %d", r.Code)
	}
	ready(second)
	release()
	if singleSpendRule(t, device).Reserved != 0 {
		t.Error("local hold survived cancellation")
	}
	if status := finishOld(); status != 429 {
		t.Errorf("old upload got %d, want spend refusal", status)
	}
	if r := singleSpendRule(t, next); r.Reserved != 0 || r.Spent != 0 {
		t.Errorf("old request reserved %v and spent %v on the new home", r.Reserved, r.Spent)
	}
	for i := 1; i <= 2; i++ {
		if status := startPricedUpload(t, api, next.Config().ClientKeys[0])(); status != 200 {
			t.Fatalf("fresh request %d got %d", i, status)
		}
		waitFor(t, "usage delivered", func() bool { s := linkOf(t, device); return s.UsagePending != nil && *s.UsagePending == 0 })
		if r := singleSpendRule(t, next); r.Reserved != 0 || r.Spent != float64(i)*.000012 || messages.Load() != int32(i) {
			t.Fatalf("after request %d, %d reservation messages, reserved %v and spent %v", i, messages.Load(), r.Reserved, r.Spent)
		}
	}
}

type heldEndpointInfo struct {
	*Core
	release chan struct{}
}

func (s heldEndpointInfo) Acquire() (*server.Generation, func()) {
	g, done := s.Core.Acquire()
	copy := *g
	copy.Info = func(extension string) protocol.Info {
		<-s.release
		return g.Info(extension)
	}
	return &copy, done
}

func TestSharedKeyUsageBeforeAnAttemptWithoutAModel(t *testing.T) {
	setTestHome(t)
	home := startLinkCore(t)
	shared := newKeyOn(t, home, "/client-keys", "Desk")
	device := startPricedDevice(t, shared.Value).core
	linkCores(t, home, device)
	waitFor(t, "shared key", func() bool { return device.Config().KeyLabel(shared.Key.ID) == "Desk" })

	src := heldEndpointInfo{device, make(chan struct{})}
	body, send := io.Pipe()
	req := httptest.NewRequest("POST", "/v1/alpha/search", body)
	req.Header.Set("Authorization", "Bearer "+shared.Value)
	req.Header.Set("Content-Type", "application/json")
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer body.Close()
		server.NewHandler(src, nil).ServeHTTP(httptest.NewRecorder(), req)
	}()
	defer func() { send.Close(); close(src.release); <-done }()
	if _, err := io.WriteString(send, `{"query":"hi"}`); err != nil {
		t.Fatal(err)
	}
	onHome := func(id string) bool {
		got := home.home.Running()[device.CoreID()]
		return len(got) == 1 && got[0].KeyID == id && got[0].Model == "" && got[0].Provider == ""
	}
	waitFor(t, "home key during upload", func() bool { return onHome(shared.Key.ID) })
	device.shared.Set(nil, nil)
	send.Close()
	own := device.keyID(shared.Value)
	waitFor(t, "device key while selecting an account", func() bool { return onHome(own) })
}

func TestSharedKeyUsageFollowsSharingAtRouting(t *testing.T) {
	setTestHome(t)
	home := startLinkCore(t)
	shared := newKeyOn(t, home, "/client-keys", "Desk")
	api := startPricedDevice(t, shared.Value)
	device := api.core
	body := fmt.Sprintf(`{"revision":0,"limits":[{"by":"key","id":%q,"period":"month","action":"stop","usd":0.01}]}`, shared.Key.ID)
	if r := manageCall(t, home.Management(), "PUT", "/spending", body); r.Code != 200 {
		t.Fatal(r.Code, r.Body)
	}
	linkCores(t, home, device)
	waitFor(t, "shared key and spend stop", func() bool {
		if device.Config().KeyLabel(shared.Key.ID) != "Desk" {
			return false
		}
		device.spending.mu.RLock()
		defer device.spending.mu.RUnlock()
		return len(device.spending.home) == 1
	})
	setShared := func(on bool) {
		t.Helper()
		keys := `"client_key_ids":[]`
		if on {
			keys = `"all_client_keys":true`
		}
		body := fmt.Sprintf(`{"name":"Study","devices":[%q],"limited_to":null,%s}`, device.CoreID(), keys)
		if r := manageCall(t, home.Management(), "PUT", "/devices/group", body); r.Code != 200 {
			t.Fatal(r.Code, r.Body)
		}
		waitFor(t, "key sharing", func() bool {
			_, _, known := device.Config().CallerWithKey(shared.Key.ID)
			return known == on
		})
	}
	setShared(false)
	for i, on := range []bool{true, false} {
		finish := startPricedUpload(t, api, shared.Value)
		setShared(on)
		if status := finish(); status != 200 {
			t.Fatalf("paid request returned %d", status)
		}
		waitFor(t, "usage delivered", func() bool {
			s := linkOf(t, device)
			return s.UsagePending != nil && *s.UsagePending == 0
		})
		got := home.usage.Events(usage.Filter{}, 0, 3).Events
		if len(got) != i+1 {
			t.Fatalf("after %d calls home has %d records", i+1, len(got))
		}
		id, label := device.keyID(shared.Value), ""
		if on {
			id, label = shared.Key.ID, "Desk"
		}
		if got[i].KeyID != id || got[i].Label != label || (got[i].SpendID != "") != on {
			t.Errorf("wrong usage identity with sharing %v at routing", on)
		}
		if l := singleSpendRule(t, home); l.Reserved != 0 || l.Spent != .000012 {
			t.Errorf("sharing %v: reserved %v and spent %v, want 0 and 0.000012", on, l.Reserved, l.Spent)
		}
	}
}

func TestDeviceLimitsOnBothCopiesOfAKey(t *testing.T) {
	setTestHome(t)
	home := startLinkCore(t)
	shared := newKeyOn(t, home, "/client-keys", "Desk")
	api := startPricedDevice(t, newKey())
	device := api.core
	linkCores(t, home, device)
	waitFor(t, "home key", func() bool { return device.Config().KeyLabel(shared.Key.ID) == "Desk" })

	limits := []spendLimit{{By: "key", ID: shared.Key.ID, Period: "month", Action: "stop", USD: .01}}
	save := func(revision int) {
		t.Helper()
		body, err := json.Marshal(map[string]any{"revision": revision, "limits": limits})
		if err != nil {
			t.Fatal(err)
		}
		if r := manageCall(t, device.Management(), "PUT", "/spending", string(body)); r.Code != 200 {
			t.Fatal(r.Code, r.Body)
		}
	}
	save(0)
	if r := editConfigJSON(t, device, func(doc map[string]any) {
		doc["client_keys"] = append(doc["client_keys"].([]any), shared.Value)
	}); r.Code != 200 {
		t.Fatalf("adding local copy returned %d", r.Code)
	}
	own := device.keyID(shared.Value)
	limits = append(limits,
		spendLimit{By: "key", ID: own, Period: "month", Action: "stop", USD: .02},
		spendLimit{By: "key", ID: own, Period: "day", Action: "stop", USD: .02},
		spendLimit{By: "account", ID: "a", Period: "month", Action: "stop", USD: .02},
	)
	save(1)
	check := func(held, spent float64) {
		t.Helper()
		r := manageCall(t, device.Management(), "GET", "/spending", "")
		var reply spendSettings
		if r.Code != 200 || json.Unmarshal(r.Body.Bytes(), &reply) != nil || len(reply.Limits) != len(limits) {
			t.Fatal("missing device limits")
		}
		for _, rule := range reply.Limits {
			if rule.Reserved != held || rule.Spent != spent {
				t.Errorf("%s %s rule: reserved %v, spent %v, want %v and %v", rule.Period, rule.By, rule.Reserved, rule.Spent, held, spent)
			}
		}
	}

	keys := device.Config().CallerOf(shared.Value).Keys
	body := json.RawMessage(`{"model":"priced"}`)
	estimate := float64(len(body)+4096*2) / 1e6
	reserve := func() func() {
		request := llm.Request{Model: "priced", Native: &llm.Native{Format: llm.FormatOpenAIResponses, Body: body}}
		_, release, _ := device.reserveSpend(t.Context(), &route.Account{ID: "a", Kind: "api_key"}, keys, request)
		return release
	}
	release := reserve()
	if release == nil {
		t.Fatal("first hold refused")
	}
	check(estimate, 0)
	if second := reserve(); second != nil {
		second()
		t.Error("a second hold should not fit under the original key limit")
	}
	release()
	check(0, 0)
	if status := startPricedUpload(t, api, shared.Value)(); status != 200 {
		t.Fatalf("paid request returned %d", status)
	}
	check(0, .000012)
	got := device.usage.Events(usage.Filter{}, 0, 2).Events
	if len(got) != 1 || got[0].KeyID != own || got[0].SpendID == "" {
		t.Error("expected one paid request under the local key")
	}

	limits = append(limits, spendLimit{By: "key", ID: shared.Key.ID, Period: "day", Action: "warn", USD: .02})
	save(2)
	check(0, .000012)

	api.restart()
	device = api.core
	waitFor(t, "home key after restart", func() bool { return device.Config().KeyLabel(shared.Key.ID) == "Desk" })
	limits = limits[1:]
	save(3)
	limits = append(limits, spendLimit{By: "key", ID: shared.Key.ID, Period: "month", Action: "stop", USD: .01})
	save(4)
	check(0, .000012)
	if status := startPricedUpload(t, api, shared.Value)(); status != 200 {
		t.Fatalf("second paid request returned %d", status)
	}
	check(0, .000024)
}
