package core

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/next/management"
)

func linkCores(t *testing.T, home, device *Core) {
	t.Helper()
	address := serveLink(t, home)
	if rec := manageCall(t, home.Management(), http.MethodPost, "/devices/linking", `{"seconds":600}`); rec.Code != http.StatusOK {
		t.Fatalf("POST /devices/linking = %d %s", rec.Code, rec.Body)
	}
	if rec := manageCall(t, device.Management(), http.MethodPost, "/link", `{"address":"`+address+`","name":"laptop"}`); rec.Code != http.StatusAccepted {
		t.Fatalf("POST /link = %d %s", rec.Code, rec.Body)
	}
	waitFor(t, "the home gets the request", func() bool { return len(devicesOf(t, home).Requests) == 1 })
	id := devicesOf(t, home).Requests[0].ID
	if rec := manageCall(t, home.Management(), http.MethodPost, "/devices/requests/"+id+"/approve", ""); rec.Code != http.StatusOK {
		t.Fatalf("approve = %d %s", rec.Code, rec.Body)
	}
	waitFor(t, "the device is online", func() bool { return linkOf(t, device).Connection == management.ConnectionOnline })
}

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatalf("not within 10s: %s", what)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func keysOf(t *testing.T, c *Core, path string) []management.ClientKey {
	t.Helper()
	rec := manageCall(t, c.Management(), http.MethodGet, path, "")
	var r management.ClientKeysReply
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &r) != nil {
		t.Fatalf("GET %s = %d %s", path, rec.Code, rec.Body)
	}
	return r.Keys
}

func newKeyOn(t *testing.T, c *Core, path, label string) management.NewClientKeyReply {
	t.Helper()
	rec := manageCall(t, c.Management(), http.MethodPost, path, `{"label":"`+label+`"}`)
	var r management.NewClientKeyReply
	if rec.Code != http.StatusCreated || json.Unmarshal(rec.Body.Bytes(), &r) != nil {
		t.Fatalf("POST %s = %d %s", path, rec.Code, rec.Body)
	}
	return r
}

func TestADeviceListsItsHomesKeysAndRefusesToChangeThem(t *testing.T) {
	setTestHome(t)
	home, device := startLinkCore(t), startLinkCore(t)
	homeName := home.node.Status().Name
	client := newKeyOn(t, home, "/client-keys", "home tools")
	quota := newKeyOn(t, home, "/quota-keys", "home quota")
	own := keysOf(t, device, "/client-keys")
	linkCores(t, home, device)

	fromHome := func(path, id string) (management.ClientKey, bool) {
		keys := keysOf(t, device, path)
		i := slices.IndexFunc(keys, func(k management.ClientKey) bool { return k.ID == id })
		if i < 0 {
			return management.ClientKey{}, false
		}
		return keys[i], true
	}
	waitFor(t, "the device lists the home's client key", func() bool { _, ok := fromHome("/client-keys", client.Key.ID); return ok })
	k, _ := fromHome("/client-keys", client.Key.ID)
	if k.Source != management.KeySourceHome || k.Label != "home tools" || k.Masked != client.Key.Masked {
		t.Errorf("the home's client key on the device = %+v, want source home, its label and its masked form", k)
	}
	if keys := keysOf(t, device, "/client-keys"); len(keys) != 2 || keys[0].ID != own[0].ID || keys[0].Source != "" {
		t.Errorf("the device's client keys = %+v, want its own one first, then the home's new one (the key both have is listed once, as the device's own)", keys)
	}
	if q, ok := fromHome("/quota-keys", quota.Key.ID); !ok || q.Source != management.KeySourceHome {
		t.Errorf("the home's quota key on the device = %+v, %v", q, ok)
	}

	for _, c := range []struct{ method, path, body string }{
		{http.MethodPatch, "/client-keys/" + client.Key.ID, `{"label":"mine"}`},
		{http.MethodDelete, "/client-keys/" + client.Key.ID, ""},
		{http.MethodPost, "/client-keys/" + client.Key.ID + "/reveal", ""},
		{http.MethodPatch, "/quota-keys/" + quota.Key.ID, `{"label":"mine"}`},
		{http.MethodDelete, "/quota-keys/" + quota.Key.ID, ""},
		{http.MethodPost, "/quota-keys/" + quota.Key.ID + "/reveal", ""},
	} {
		rec := manageCall(t, device.Management(), c.method, c.path, c.body)
		if rec.Code != http.StatusConflict || errorCodeOf(t, rec) != "conflict" || !strings.Contains(rec.Body.String(), homeName) {
			t.Errorf("%s %s on the device = %d %s, want 409 conflict naming the home %q", c.method, c.path, rec.Code, rec.Body, homeName)
		}
		if strings.Contains(rec.Body.String(), client.Value) || strings.Contains(rec.Body.String(), quota.Value) {
			t.Errorf("%s %s on the device carries a home key: %s", c.method, c.path, rec.Body)
		}
	}
	if rec := manageCall(t, device.Management(), http.MethodPatch, "/client-keys/"+own[0].ID, `{"label":"still mine"}`); rec.Code != http.StatusOK {
		t.Errorf("renaming the device's own key = %d %s", rec.Code, rec.Body)
	}

	if rec := manageCall(t, home.Management(), http.MethodPatch, "/client-keys/"+client.Key.ID, `{"label":"renamed on home"}`); rec.Code != http.StatusOK {
		t.Fatalf("renaming on the home = %d %s", rec.Code, rec.Body)
	}
	waitFor(t, "the device follows the home's change", func() bool {
		k, ok := fromHome("/client-keys", client.Key.ID)
		return ok && k.Label == "renamed on home"
	})

	if rec := manageCall(t, device.Management(), http.MethodDelete, "/link", ""); rec.Code != http.StatusOK {
		t.Fatalf("DELETE /link = %d %s", rec.Code, rec.Body)
	}
	if _, ok := fromHome("/client-keys", client.Key.ID); ok {
		t.Error("the device lists the home's client key after unlinking")
	}
	if _, ok := fromHome("/quota-keys", quota.Key.ID); ok {
		t.Error("the device lists the home's quota key after unlinking")
	}
	if rec := manageCall(t, device.Management(), http.MethodDelete, "/client-keys/"+client.Key.ID, ""); rec.Code != http.StatusNotFound {
		t.Errorf("removing the home's old key after unlinking = %d %s, want 404", rec.Code, rec.Body)
	}
}

func editConfigJSON(t *testing.T, c *Core, edit func(m map[string]any)) *httptest.ResponseRecorder {
	t.Helper()
	rec := manageCall(t, c.Management(), http.MethodGet, "/config", "")
	var cfg management.Config
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &cfg) != nil {
		t.Fatalf("GET /config = %d %s", rec.Code, rec.Body)
	}
	var m map[string]any
	if err := json.Unmarshal([]byte(cfg.Content), &m); err != nil {
		t.Fatal(err)
	}
	edit(m)
	content, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(map[string]string{"content": string(content)})
	return manageCall(t, c.Management(), http.MethodPut, "/config", string(body))
}

func TestADeviceKeepsAHomeKeyItsConfigHoldsAndRefusesEditsThatWouldDropIt(t *testing.T) {
	setTestHome(t)
	home, device := startLinkCore(t), startLinkCore(t)
	homeName := home.node.Status().Name
	client := newKeyOn(t, home, "/client-keys", "home tools")
	quota := newKeyOn(t, home, "/quota-keys", "home quota")
	if rec := editConfigJSON(t, device, func(m map[string]any) {
		m["client_keys"] = append(m["client_keys"].([]any), client.Value)
	}); rec.Code != http.StatusOK {
		t.Fatalf("PUT /config on the device before linking = %d %s", rec.Code, rec.Body)
	}
	copyID := device.keyID(client.Value)
	linkCores(t, home, device)
	ownCopy := func() bool {
		return slices.ContainsFunc(keysOf(t, device, "/client-keys"), func(k management.ClientKey) bool { return k.ID == copyID && k.Source == "" })
	}
	waitFor(t, "the device has the home's keys", func() bool {
		return slices.ContainsFunc(keysOf(t, device, "/quota-keys"), func(k management.ClientKey) bool {
			return k.ID == quota.Key.ID && k.Source == management.KeySourceHome
		})
	})
	if !ownCopy() {
		t.Fatal("the device does not list the key it has as its own once it has the home's keys")
	}

	rec := manageCall(t, device.Management(), http.MethodDelete, "/client-keys/"+copyID, "")
	if rec.Code != http.StatusConflict || errorCodeOf(t, rec) != "conflict" || !strings.Contains(rec.Body.String(), homeName) {
		t.Errorf("DELETE of the device's copy of the home's key = %d %s, want 409 conflict naming the home %q", rec.Code, rec.Body, homeName)
	}
	for _, c := range []struct {
		what string
		edit func(m map[string]any)
	}{
		{"removing the device's copy of the home's key", func(m map[string]any) {
			m["client_keys"] = []any{"fake-client-key-1"}
		}},
		{"relabelling a key only the home has", func(m map[string]any) {
			m["client_key_labels"] = map[string]any{quota.Key.ID: "mine"}
		}},
	} {
		rec := editConfigJSON(t, device, c.edit)
		if rec.Code != http.StatusConflict || errorCodeOf(t, rec) != "conflict" || !strings.Contains(rec.Body.String(), homeName) {
			t.Errorf("PUT /config %s = %d %s, want 409 conflict naming the home %q", c.what, rec.Code, rec.Body, homeName)
		}
	}
	if rec := editConfigJSON(t, device, func(m map[string]any) {
		m["client_key_labels"] = map[string]any{copyID: "my copy"}
	}); rec.Code != http.StatusOK {
		t.Errorf("PUT /config labelling the device's own copy of a shared key = %d %s, want 200", rec.Code, rec.Body)
	}
	if !ownCopy() {
		t.Error("the refused edits dropped the device's copy of the home's key")
	}

	if rec := manageCall(t, device.Management(), http.MethodDelete, "/link", ""); rec.Code != http.StatusOK {
		t.Fatalf("DELETE /link = %d %s", rec.Code, rec.Body)
	}
	if rec := manageCall(t, device.Management(), http.MethodDelete, "/client-keys/"+copyID, ""); rec.Code != http.StatusNoContent {
		t.Errorf("removing the device's own copy after unlinking = %d %s, want 204", rec.Code, rec.Body)
	}
}

func TestHomeNameIsSafeWithoutALinkNode(t *testing.T) {
	if got := (&Core{}).homeName(); got == "" {
		t.Error("homeName() without a link node = an empty name, want a placeholder")
	}
}
