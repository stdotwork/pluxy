package core

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/internal/server"
	"github.com/stdotwork/pluxy/management"
)

const twoAccountsConfig = `{"listen":"127.0.0.1:0","client_keys":["fake-client-key-1"],"management_key":"mgmt-key",
	"extensions":{"pluxy/fake":{"accounts":[
		{"id":"work","models":["m-work"],"credential":{"kind":"api_key","api_key":"fake-upstream-1"}},
		{"id":"play","models":["m-play"],"credential":{"kind":"api_key","api_key":"fake-upstream-2"}}]}}}`

func sendKey(t *testing.T, c *Core, method, path, body string, want int) management.ClientKey {
	t.Helper()
	rec := manageCall(t, c.Management(), method, path, body)
	if rec.Code != want {
		t.Fatalf("%s %s %s = %d %s, want %d", method, path, body, rec.Code, rec.Body, want)
	}
	var made management.NewClientKeyReply
	if method == http.MethodPost {
		json.Unmarshal(rec.Body.Bytes(), &made)
		return made.Key
	}
	json.Unmarshal(rec.Body.Bytes(), &made.Key)
	return made.Key
}

func TestAClientKeyTakesAnEndAndAListOfAccounts(t *testing.T) {
	c, _ := startCoreWith(t, twoAccountsConfig)
	ends := time.Now().Add(24 * time.Hour).UTC().Truncate(time.Second)
	at := ends.Format(time.RFC3339)

	k := sendKey(t, c, http.MethodPost, "/client-keys", `{"label":"sam","ends_at":"`+at+`","accounts":["play","play"]}`, http.StatusCreated)
	if k.EndsAt == nil || !k.EndsAt.Equal(ends) || k.Ended || k.Accounts == nil || !slices.Equal(*k.Accounts, []string{"play"}) {
		t.Fatalf("the new key = %+v", k)
	}
	path := "/client-keys/" + k.ID
	if k = sendKey(t, c, http.MethodPatch, path, `{"label":"samira"}`, http.StatusOK); k.Label != "samira" || k.EndsAt == nil || k.Accounts == nil {
		t.Errorf("a new name changed the limits: %+v", k)
	}
	past := time.Now().Add(-time.Minute).UTC().Format(time.RFC3339)
	if k = sendKey(t, c, http.MethodPatch, path, `{"ends_at":"`+past+`"}`, http.StatusOK); !k.Ended || k.Label != "samira" || k.Accounts == nil {
		t.Errorf("ended now = %+v", k)
	}
	if k = sendKey(t, c, http.MethodPatch, path, `{"ends_at":null,"accounts":null}`, http.StatusOK); k.EndsAt != nil || k.Accounts != nil || k.Ended {
		t.Errorf("with both taken off = %+v", k)
	}
	if n := len(c.Config().ClientKeyLimits); n != 0 {
		t.Errorf("the config keeps %d limits of a key that has none", n)
	}

	for _, body := range []string{`{"ends_at":"` + past + `"}`, `{"ends_at":"tomorrow"}`, `{"accounts":[]}`, `{"accounts":"play"}`, `{"accounts":["nobody"]}`} {
		sendKey(t, c, http.MethodPost, "/client-keys", body, http.StatusBadRequest)
	}
	sendKey(t, c, http.MethodPatch, path, `{}`, http.StatusBadRequest)
}

func TestEndingAccessRecordsWhenWithoutMovingTheCutoff(t *testing.T) {
	c, _ := startCoreWith(t, twoAccountsConfig)
	future := time.Now().Add(time.Hour).UTC().Format(time.RFC3339)
	k := sendKey(t, c, http.MethodPost, "/client-keys", `{"ends_at":"`+future+`","accounts":["play"]}`, http.StatusCreated)
	path := "/client-keys/" + k.ID
	const end = `{"ends_at":"1970-01-01T00:00:00.000Z"}`
	before := time.Now().Truncate(time.Second)
	k = sendKey(t, c, http.MethodPatch, path, end, http.StatusOK)
	if !k.Ended || k.EndedAt == nil || k.EndedAt.Before(before) || k.EndedAt.After(time.Now()) {
		t.Fatalf("manual end = %+v", k)
	}
	for _, patch := range []string{end, `{"accounts":["work"]}`} {
		got := sendKey(t, c, http.MethodPatch, path, patch, http.StatusOK)
		l := c.Config().ClientKeyLimits[k.ID]
		if !got.Ended || got.EndedAt == nil || !got.EndedAt.Equal(*k.EndedAt) || l.EndsAt == nil || !l.EndsAt.Equal(time.Unix(0, 0)) {
			t.Errorf("after %s: key %+v, limit %+v", patch, got, l)
		}
	}
	k = sendKey(t, c, http.MethodPatch, path, `{"ends_at":"2020-07-01T00:00:00Z"}`, http.StatusOK)
	if !k.Ended || k.EndedAt != nil || k.EndsAt == nil || k.EndsAt.Year() != 2020 {
		t.Errorf("replacing the end kept a stale time: %+v", k)
	}
}

func TestAKeysLimitsGoWithTheKeyAndSurviveAConfigRestore(t *testing.T) {
	h := newHistoryHarness(t)
	h.mark(t, "cli", "before")
	past := h.entries(t)[0].ID
	ends := time.Now().Add(time.Hour).UTC().Format(time.RFC3339)
	k := sendKey(t, h.core, http.MethodPost, "/client-keys", `{"ends_at":"`+ends+`"}`, http.StatusCreated)
	if rec := h.do(http.MethodPost, fmt.Sprintf("/config/history/%d/restore", past), "", "cli"); rec.Code != http.StatusOK {
		t.Fatalf("restore = %d %s", rec.Code, rec.Body)
	}
	if l := h.core.Config().ClientKeyLimits[k.ID]; l.EndsAt == nil {
		t.Fatal("restoring an older config opened a key that has an end")
	}
	sendKey(t, h.core, http.MethodDelete, "/client-keys/"+k.ID, "", http.StatusNoContent)
	b, err := os.ReadFile(h.path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), k.ID) {
		t.Errorf("the config still names the removed key:\n%s", b)
	}
}

func TestAnAccountIsKeptOnlyForToolsAndKeysThatExist(t *testing.T) {
	c, _ := startCoreWith(t, twoAccountsConfig)
	k := sendKey(t, c, http.MethodPost, "/client-keys", `{"label":"sam"}`, http.StatusCreated)
	patch := func(body string) *httptest.ResponseRecorder {
		return manageCall(t, c.Management(), http.MethodPatch, "/accounts/work", body)
	}
	for body, why := range map[string]string{
		`{"only_for":["codx"]}`:                            "codx",
		`{"only_for":[]}`:                                  "only_for",
		`{"not_for":"codex"}`:                              "not_for",
		`{"only_for":["codex"],"not_for":["claude-code"]}`: "not_for",
	} {
		if rec := patch(body); rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), why) {
			t.Errorf("PATCH %s = %d %s, want 400 naming %s", body, rec.Code, rec.Body, why)
		}
	}
	rec := patch(`{"only_for":["codex","` + k.ID + `"]}`)
	var r management.AccountReply
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &r) != nil || !slices.Equal(r.Account.OnlyFor, []string{"codex", k.ID}) {
		t.Fatalf("PATCH only_for = %d %s", rec.Code, rec.Body)
	}
	if rec := patch(`{"not_for":["claude-code"]}`); rec.Code != http.StatusBadRequest {
		t.Errorf("not_for on an account with only_for = %d %s, want 400", rec.Code, rec.Body)
	}
	if rec := patch(`{"only_for":null,"not_for":["claude-code"]}`); rec.Code != http.StatusOK {
		t.Errorf("changing one for the other = %d %s", rec.Code, rec.Body)
	}
}

func TestRouteAnswersForAToolOrAKey(t *testing.T) {
	c, _ := startCoreWith(t, twoAccountsConfig)
	k := sendKey(t, c, http.MethodPost, "/client-keys", `{"label":"sam","accounts":["play"]}`, http.StatusCreated)
	if rec := manageCall(t, c.Management(), http.MethodPatch, "/accounts/work", `{"only_for":["codex"]}`); rec.Code != http.StatusOK {
		t.Fatalf("PATCH = %d %s", rec.Code, rec.Body)
	}
	ask := func(query string) management.RouteReply {
		t.Helper()
		rec := manageCall(t, c.Management(), http.MethodGet, "/route?model=m-work"+query, "")
		var r management.RouteReply
		if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &r) != nil {
			t.Fatalf("GET /route%s = %d %s", query, rec.Code, rec.Body)
		}
		return r
	}
	reason := func(r management.RouteReply) string {
		for _, l := range r.LeftOut {
			if l.ID == "work" {
				return l.Reason
			}
		}
		return ""
	}
	if r := ask("&key=claude-code"); reason(r) != "kept_for_others" || r.Key == nil || r.Key.Tool != "claude-code" {
		t.Errorf("for Claude Code = %+v, key %+v", r.LeftOut, r.Key)
	}
	for _, q := range []string{"", "&key=codex"} {
		if r := ask(q); reason(r) == "kept_for_others" {
			t.Errorf("GET /route%s leaves the account out: %+v", q, r.LeftOut)
		}
	}
	if r := ask("&key=" + k.ID); reason(r) != "" || r.Key == nil || r.Key.Label != "sam" {
		t.Errorf("for a key limited to the other account = %+v, key %+v, want no word of work", r.LeftOut, r.Key)
	}
	if rec := manageCall(t, c.Management(), http.MethodGet, "/route?model=m-work&key=nobody", ""); rec.Code != http.StatusNotFound {
		t.Errorf("an unknown key = %d %s", rec.Code, rec.Body)
	}
}

func TestAKeyKeepsItsLimitsInAConfigCopiedToAnotherPluxy(t *testing.T) {
	c, path := startCoreWith(t, twoAccountsConfig)
	k := sendKey(t, c, http.MethodPost, "/client-keys", `{"accounts":["play"]}`, http.StatusCreated)
	i := slices.IndexFunc(c.Config().ClientKeys, func(key string) bool { return c.keyID(key) == k.ID })
	key := c.Config().ClientKeys[i]
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if rec := manageCall(t, c.Management(), http.MethodGet, "/config", ""); strings.Contains(rec.Body.String(), server.KeyDigest(key)) {
		t.Error("the config shown holds the hash of a key")
	}

	other, _ := startCoreWith(t, string(b))
	allowed := func(want ...string) {
		t.Helper()
		if got := other.Config().CallerOf(key).Accounts; got == nil || !slices.Equal(*got, want) {
			t.Fatalf("the key may use %v, want only %q", got, want)
		}
	}
	id := other.keyID(key)
	if id == k.ID {
		t.Fatal("the copy gives the key the same ID, so this test proves nothing")
	}
	allowed("play")
	other.forgetKeyAccount("play")
	allowed()
	sendKey(t, other, http.MethodPatch, "/client-keys/"+id, `{"accounts":["work"]}`, http.StatusOK)
	allowed("work")
	sendKey(t, other, http.MethodPatch, "/client-keys/"+id, `{"accounts":null}`, http.StatusOK)
	if got := other.Config().ClientKeyLimits; len(got) != 0 {
		t.Errorf("a key whose limits were taken off still has %v", got)
	}
}

func TestAnAccountKeptFromAKeyThatIsGoneSaysSo(t *testing.T) {
	c, path := startCoreWith(t, twoAccountsConfig)
	k := sendKey(t, c, http.MethodPost, "/client-keys", `{"label":"sam"}`, http.StatusCreated)
	patch := func(c *Core, body string) {
		t.Helper()
		if rec := manageCall(t, c.Management(), http.MethodPatch, "/accounts/work", body); rec.Code != http.StatusOK {
			t.Fatalf("PATCH %s = %d %s", body, rec.Code, rec.Body)
		}
	}
	says := func(c *Core, want ...string) {
		t.Helper()
		var r management.AccountReply
		rec := manageCall(t, c.Management(), http.MethodGet, "/accounts/work", "")
		if err := json.Unmarshal(rec.Body.Bytes(), &r); err != nil || !slices.Equal(r.Account.GoneKeys, want) {
			t.Fatalf("gone_keys = %q, %v, want %q", r.Account.GoneKeys, err, want)
		}
		notices := strings.Join(readGlanceReply(t, c).Notices, "\n")
		if said := strings.Contains(notices, "work is kept from a key that no longer exists here"); said != (len(want) > 0) {
			t.Fatalf("notices = %q with gone keys %q", notices, want)
		}
	}
	patch(c, `{"not_for":["codex","`+k.ID+`"]}`)
	says(c)
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	moved, _ := startCoreWith(t, string(b))
	says(moved, k.ID)
	patch(moved, `{"not_for":["codex"]}`)
	says(moved)

	if rec := manageCall(t, c.Management(), http.MethodDelete, "/client-keys/"+k.ID, ""); rec.Code != http.StatusNoContent {
		t.Fatalf("DELETE the key = %d %s", rec.Code, rec.Body)
	}
	says(c, k.ID)
}
