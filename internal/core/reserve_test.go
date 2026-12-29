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
	"github.com/stdotwork/pluxy/internal/usage"
	"github.com/stdotwork/pluxy/management"
	"github.com/stdotwork/pluxy/sdk/llm"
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

	req := httptest.NewRequest("POST", "/v1/chat/completions", strings.NewReader(`{"model":"priced","messages":[{"role":"user","content":"hi"}]}`))
	req.Header.Set("Authorization", "Bearer "+shared.Value)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	api.handler.ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Fatalf("paid request returned %d", rec.Code)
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

	start := func() func() int {
		t.Helper()
		reader, writer := io.Pipe()
		body := io.MultiReader(strings.NewReader(`{"model":"priced","messages":[{"role":"user","content":"hi"}]}`), reader)
		req := httptest.NewRequest("POST", "/v1/chat/completions", body)
		req.Header.Set("Authorization", "Bearer "+next.Config().ClientKeys[0])
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		done := make(chan struct{})
		go func() { defer close(done); api.handler.ServeHTTP(rec, req) }()
		t.Cleanup(func() { writer.Close(); <-done })
		waitFor(t, "upload started", func() bool { return device.requests.Len() == 1 })
		return func() int { writer.Close(); <-done; return rec.Code }
	}
	finishOld := start()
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
		if status := start()(); status != 200 {
			t.Fatalf("fresh request %d got %d", i, status)
		}
		waitFor(t, "usage delivered", func() bool { s := linkOf(t, device); return s.UsagePending != nil && *s.UsagePending == 0 })
		if r := singleSpendRule(t, next); r.Reserved != 0 || r.Spent != float64(i)*.000012 || messages.Load() != int32(i) {
			t.Fatalf("after request %d, %d reservation messages, reserved %v and spent %v", i, messages.Load(), r.Reserved, r.Spent)
		}
	}
}
