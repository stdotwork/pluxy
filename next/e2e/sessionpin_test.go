package e2e

import (
	"encoding/json"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	mgmt "github.com/stdotwork/pluxy/next/management"
)

func pinAccounts(u *upstream, keys ...string) []any {
	var out []any
	for _, k := range keys {
		out = append(out, map[string]any{
			"id":         "acct-" + k,
			"settings":   map[string]any{"base_url": u.URL + "/v1"},
			"credential": map[string]any{"kind": "api_key", "api_key": k},
		})
	}
	return out
}

func sessionPins(t *testing.T, base string) []mgmt.SessionPin {
	t.Helper()
	var r mgmt.SessionPinsReply
	if code := manage(t, base, http.MethodGet, "/session-pins", nil, &r); code != http.StatusOK {
		t.Fatalf("GET /session-pins: %d", code)
	}
	return r.Pins
}

func TestASessionPinnedToAnAccountStaysThereUntilTheAccountGoes(t *testing.T) {
	t.Parallel()
	u := okUpstream(t)
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	cfg := map[string]any{
		"listen":          "127.0.0.1:0",
		"client_keys":     []string{clientKey},
		"management_key":  managementKeyHash,
		"credentials_dir": filepath.Join(dir, "credentials"),
		"routing":         map[string]any{"strategy": "fill-first"},
		"extension": map[string]any{
			"manifest": filepath.Join(binDir, "pluxy-extension.json"),
			"accounts": pinAccounts(u, "sk-a", "sk-b"),
		},
	}
	writeConfig(t, path, cfg)
	base, _ := runCoreFile(t, path, noWatch...)
	ids, _ := publicIDs(t, base)

	if got := sessionPost(t, base, "s1"); got != ids["acct-sk-a"] {
		t.Fatalf("before the pin s1 went to %s, want acct-sk-a (%s)", got, ids["acct-sk-a"])
	}
	var pin mgmt.SessionPin
	if code := manage(t, base, http.MethodPut, "/session-pins/s1", map[string]any{"account": ids["acct-sk-b"]}, &pin); code != http.StatusOK ||
		pin.Session != "s1" || pin.ID != "acct-sk-b" || pin.Account != ids["acct-sk-b"] || pin.Expires.Before(time.Now().Add(59*time.Minute)) {
		t.Fatalf("PUT /session-pins/s1: %d %+v", code, pin)
	}
	for range 3 {
		if got := sessionPost(t, base, "s1"); got != ids["acct-sk-b"] {
			t.Errorf("pinned s1 went to %s, want acct-sk-b (%s)", got, ids["acct-sk-b"])
		}
	}
	if got := sessionPost(t, base, "s2"); got != ids["acct-sk-a"] {
		t.Errorf("unpinned s2 went to %s, want acct-sk-a", got)
	}

	var plan mgmt.RouteReply
	if code := manage(t, base, http.MethodGet, "/route?model=gpt-test&session=s1", nil, &plan); code != http.StatusOK ||
		plan.SessionPin == nil || !plan.SessionPin.Applies || plan.SessionPin.ID != "acct-sk-b" ||
		len(plan.Order) != 1 || plan.Order[0].ID != "acct-sk-b" || plan.Order[0].Pick != "pinned" {
		t.Errorf("GET /route for s1: %d, pin %+v, order %+v", code, plan.SessionPin, plan.Order)
	}

	for _, c := range []struct {
		method, path string
		body         any
		want         int
	}{
		{http.MethodPut, "/session-pins/s9", map[string]any{"account": "nobody"}, http.StatusNotFound},
		{http.MethodPut, "/session-pins/s9", map[string]any{}, http.StatusBadRequest},
		{http.MethodPut, "/session-pins/%20", map[string]any{"account": "acct-sk-a"}, http.StatusBadRequest},
		{http.MethodDelete, "/session-pins/s9", nil, http.StatusNotFound},
	} {
		if code := manage(t, base, c.method, c.path, c.body, nil); code != c.want {
			t.Errorf("%s %s: %d, want %d", c.method, c.path, code, c.want)
		}
	}

	var l loginReply
	if code := manage(t, base, http.MethodPost, "/accounts", map[string]any{
		"id": "login-c", "method": "api_key", "input": map[string]string{"api_key": "sk-c"},
		"settings": map[string]string{"base_url": u.URL + "/v1", "wire_api": "chat"},
	}, &l); code != http.StatusAccepted {
		t.Fatalf("login: %d", code)
	}
	for deadline := time.Now().Add(10 * time.Second); l.Login.State == "pending" && time.Now().Before(deadline); {
		time.Sleep(20 * time.Millisecond)
		manage(t, base, http.MethodGet, "/logins/"+l.Login.ID, nil, &l)
	}
	if l.Login.State != "done" {
		t.Fatalf("login: %+v", l.Login)
	}
	if code := manage(t, base, http.MethodPut, "/session-pins/s3", map[string]any{"account": "login-c"}, nil); code != http.StatusOK {
		t.Fatalf("pin s3 to login-c: %d", code)
	}
	if code := manage(t, base, http.MethodDelete, "/accounts/login-c", nil, nil); code != http.StatusNoContent {
		t.Fatalf("DELETE /accounts/login-c: %d", code)
	}
	if pins := sessionPins(t, base); len(pins) != 1 || pins[0].Session != "s1" {
		t.Errorf("pins after login-c was removed: %+v, want only s1's", pins)
	}

	cfg["extension"].(map[string]any)["accounts"] = pinAccounts(u, "sk-a")
	writeConfig(t, path, cfg)
	if code := manage(t, base, http.MethodPost, "/reload", nil, nil); code != http.StatusOK {
		t.Fatalf("reload: %d", code)
	}
	if pins := sessionPins(t, base); len(pins) != 0 {
		t.Errorf("pins after acct-sk-b left the config: %+v, want none", pins)
	}
	if got := sessionPost(t, base, "s1"); got != ids["acct-sk-a"] {
		t.Errorf("s1 after its account went: %s, want acct-sk-a", got)
	}
}

func TestUnpinnedSessionRoutesAsUsual(t *testing.T) {
	t.Parallel()
	u := okUpstream(t)
	base := startCoreAccounts(t, u, map[string]any{"strategy": "fill-first"}, "sk-a", "sk-b")
	ids, _ := publicIDs(t, base)
	if code := manage(t, base, http.MethodPut, "/session-pins/s1", map[string]any{"account": "acct-sk-b"}, nil); code != http.StatusOK {
		t.Fatalf("pin: %d", code)
	}
	sessionPost(t, base, "s1")
	if code := manage(t, base, http.MethodDelete, "/session-pins/s1", nil, nil); code != http.StatusNoContent {
		t.Fatalf("DELETE /session-pins/s1: %d", code)
	}
	var plan mgmt.RouteReply
	code := manage(t, base, http.MethodGet, "/route?model=gpt-test&session=s1", nil, &plan)
	raw, _ := json.Marshal(plan)
	if code != http.StatusOK || plan.SessionPin != nil || len(plan.Order) != 2 || plan.Order[0].Pick == "pinned" ||
		plan.Order[0].ID != "acct-sk-b" || plan.Order[1].ID != "acct-sk-a" {
		t.Errorf("GET /route after unpin: %d %s", code, raw)
	}
	if got := sessionPost(t, base, "s1"); got != ids["acct-sk-b"] {
		t.Errorf("s1 after unpin: %s, want acct-sk-b still, which affinity keeps it on", got)
	}
	if pins := sessionPins(t, base); len(pins) != 0 {
		t.Errorf("pins after unpin: %+v", pins)
	}
}

func sessionAsk(t *testing.T, base, session, model string) (code int, account, body string) {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, base+"/v1/chat/completions", strings.NewReader(`{"model":"`+model+`","messages":[{"role":"user","content":"hi"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+clientKey)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Session-Id", session)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, resp.Header.Get("X-Pluxy-Account"), string(b)
}

func TestASessionPinnedToAnAccountWhoseProviderIsOffRoutesAsUsual(t *testing.T) {
	t.Parallel()
	local := testPackageID(t, "test/local", "0.1.0")
	alpha := testPackageID(t, "test/alpha", "0.1.0")
	dir := t.TempDir()
	key := func(k string) map[string]any { return map[string]any{"kind": "api_key", "api_key": k} }
	base := runCore(t, map[string]any{
		"listen": "127.0.0.1:0", "client_keys": []string{clientKey}, "management_key": managementKeyHash,
		"credentials_dir": filepath.Join(dir, "credentials"),
		"packages":        map[string]any{"dir": filepath.Join(dir, "packages")},
		"extension": map[string]any{"manifest": filepath.Join(local, "pluxy-extension.json"), "accounts": []any{
			map[string]any{"id": "local-1", "models": []string{"fake-model"}, "credential": key("fake-local")},
		}},
		"extensions": map[string]any{"test/alpha": map[string]any{"accounts": []any{
			map[string]any{"id": "alpha-1", "models": []string{"alpha-model"}, "credential": key("fake-alpha-1")},
			map[string]any{"id": "alpha-2", "models": []string{"alpha-model"}, "credential": key("fake-alpha-2")},
		}}},
	})
	if code := manage(t, base, http.MethodPost, "/packages", map[string]any{"source": map[string]any{"kind": "folder", "path": alpha},
		"enable": true, "allow_unverified": true}, nil); code != http.StatusOK {
		t.Fatalf("installing test/alpha: %d", code)
	}
	ids, _ := publicIDs(t, base)
	if code := manage(t, base, http.MethodPut, "/session-pins/s1", map[string]any{"account": "alpha-2"}, nil); code != http.StatusOK {
		t.Fatalf("pin s1 to alpha-2: %d", code)
	}
	within(t, 30*time.Second, "the pinned session's alpha-model request goes to alpha-2", func() bool {
		code, got, _ := sessionAsk(t, base, "s1", "alpha-model")
		return code == http.StatusOK && got == ids["alpha-2"]
	})
	if code := manage(t, base, http.MethodPost, "/packages/test/alpha/disable", nil, nil); code != http.StatusOK {
		t.Fatalf("turning test/alpha off: %d", code)
	}

	if code, got, body := sessionAsk(t, base, "s1", "fake-model"); code != http.StatusOK || got != ids["local-1"] {
		t.Errorf("fake-model in s1 with alpha-2's provider off: %d from %q, want 200 from local-1 (%s): %s", code, got, ids["local-1"], body)
	}
	var plan mgmt.RouteReply
	if code := manage(t, base, http.MethodGet, "/route?model=fake-model&session=s1", nil, &plan); code != http.StatusOK ||
		plan.SessionPin == nil || plan.SessionPin.Applies || plan.SessionPin.ID != "alpha-2" || len(plan.Order) != 1 || plan.Order[0].ID != "local-1" || plan.Order[0].Pick == "pinned" {
		raw, _ := json.Marshal(plan)
		t.Errorf("GET /route for fake-model in s1: %d %s; want the pin shown, not applying, and local-1 in order", code, raw)
	}
	if pins := sessionPins(t, base); len(pins) != 1 || pins[0].Session != "s1" || pins[0].ID != "alpha-2" {
		t.Errorf("pins while alpha-2's provider is off: %+v, want s1's kept", pins)
	}
}
