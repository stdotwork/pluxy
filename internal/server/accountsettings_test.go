package server

import (
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/internal/configdoc"
	"github.com/stdotwork/pluxy/internal/cred"
	"github.com/stdotwork/pluxy/internal/route"
	"github.com/stdotwork/pluxy/internal/secretshapes"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

type settingsGen struct {
	r       *rand.Rand
	secrets []string
	n       int
}

func (g *settingsGen) secret() (string, bool) {
	if len(g.secrets) == 0 {
		return "", false
	}
	s := g.secrets[0]
	g.secrets = g.secrets[1:]
	return s, true
}

func (g *settingsGen) object(depth int) map[string]any {
	shown := []string{"region", "base_url", "model", "max_tokens", "label", "project"}
	hidden := []string{"api_key", "client_secret", "password", "access_token", "private_key", "refresh_token"}
	out := map[string]any{}
	for range 1 + g.r.IntN(4) {
		g.n++
		switch k := g.r.IntN(5); {
		case k == 0 && depth < 2:
			out[fmt.Sprint("group", g.n)] = g.object(depth + 1)
		case k == 1 && depth < 2:
			out[fmt.Sprint("list", g.n)] = []any{g.object(depth + 1), fmt.Sprint("item-", g.n)}
		case k == 2:
			if s, ok := g.secret(); ok {
				out[hidden[g.r.IntN(len(hidden))]+fmt.Sprint(g.n)] = s
				continue
			}
			fallthrough
		default:
			out[shown[g.r.IntN(len(shown))]+fmt.Sprint(g.n)] = fmt.Sprint("shown-", g.n)
		}
	}
	return out
}

func TestKeptAccountSettingsNeverLeakAndPutBackTheSame(t *testing.T) {
	t.Parallel()
	m := NewManagement(func() *Config { return &Config{} }, nil, nil)
	m.Redactor = configdoc.NewRedactor()
	secretshapes.NeverLeaks(t, secretshapes.Leaks{Seed: 31, Rounds: 150, Secrets: 9}, func(c secretshapes.LeakCase) []string {
		g := &settingsGen{r: c.Rand, secrets: c.Secrets}
		settings := g.object(0)
		for len(g.secrets) > 3 {
			s, _ := g.secret()
			settings[fmt.Sprint("token", len(g.secrets))] = s
		}
		headers := map[string]string{"X-Team": "shown-team"}
		proxy := ""
		credential := protocol.Credential{Kind: protocol.CredentialOAuth}
		if s, ok := g.secret(); ok {
			headers["Authorization"] = "Bearer " + s
		}
		if s, ok := g.secret(); ok {
			proxy = "http://user:" + s + "@proxy.example:3128"
		}
		if s, ok := g.secret(); ok {
			credential.AccessToken, credential.RefreshToken = s, s+"-r"
		}
		raw, err := json.Marshal(settings)
		if err != nil {
			t.Fatal(err)
		}
		rec := cred.Record{ID: "a", Extension: "test/x", Credential: credential,
			Account: route.Account{ID: "a", Priority: 3, Settings: raw, Headers: headers, ProxyURL: proxy, Credential: &credential}}
		kept, err := m.KeptRecord(rec)
		if err != nil {
			t.Fatalf("KeptRecord: %v\nsettings %s", err, raw)
		}
		var back AccountSettings
		if err := json.Unmarshal(kept, &back); err != nil {
			t.Fatal(err)
		}
		a := rec.Account
		a.Headers = map[string]string{}
		for k, v := range headers {
			a.Headers[k] = v
		}
		notes := m.restoreAccount(&a, back)
		if len(notes) > 0 {
			t.Fatalf("putting back the account's own settings left notes %v\nkept %s", notes, kept)
		}
		var was, now any
		if json.Unmarshal(raw, &was) != nil || json.Unmarshal(a.Settings, &now) != nil || !reflect.DeepEqual(was, now) {
			t.Fatalf("putting back the settings kept from %s gave %s", raw, a.Settings)
		}
		if !reflect.DeepEqual(a.Headers, headers) || a.ProxyURL != proxy {
			t.Fatalf("putting back gave headers %v and proxy %q, want %v and %q", a.Headers, a.ProxyURL, headers, proxy)
		}
		return []string{string(kept)}
	})
}

func TestRestoredSettingsKeepTheSecretsOfNowAndNeverAPlaceholder(t *testing.T) {
	m := NewManagement(func() *Config { return &Config{} }, nil, nil)
	m.Redactor = configdoc.NewRedactor()
	then := json.RawMessage(`{"region":"eu","client_secret":"fake-secret-then","gone_secret":"fake-secret-gone","pool":[{"api_key":"fake-secret-then"}]}`)
	kept, err := m.KeptRecord(cred.Record{ID: "a", Account: route.Account{ID: "a", Settings: then}})
	if err != nil {
		t.Fatal(err)
	}
	var back AccountSettings
	if err := json.Unmarshal(kept, &back); err != nil {
		t.Fatal(err)
	}
	a := route.Account{ID: "a", Settings: json.RawMessage(`{"region":"us","client_secret":"fake-secret-now","added_token":"fake-secret-added","pool":[{"api_key":"fake-secret-now"}]}`)}
	notes := m.restoreAccount(&a, back)
	var got map[string]any
	if err := json.Unmarshal(a.Settings, &got); err != nil {
		t.Fatal(err)
	}
	want := map[string]any{"region": "eu", "client_secret": "fake-secret-now", "added_token": "fake-secret-added",
		"pool": []any{map[string]any{"api_key": "fake-secret-now"}}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("settings after restoring = %s, want %v", a.Settings, want)
	}
	if strings.Contains(string(a.Settings), configdoc.PlaceholderPrefix) {
		t.Errorf("a placeholder was written into the settings: %s", a.Settings)
	}
	if len(notes) != 1 || !strings.Contains(notes[0], "gone_secret") {
		t.Errorf("notes = %v, want one saying gone_secret stays out", notes)
	}
}

func TestKeptAccountSettingsCoverEverySettingAnAccountHolds(t *testing.T) {
	kept := map[string]bool{}
	for f := range reflect.TypeFor[AccountSettings]().Fields() {
		name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
		kept[name] = true
	}
	notSettings := map[string]bool{"id": true, "endpoint": true, "credential": true}
	for f := range reflect.TypeFor[route.Account]().Fields() {
		name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
		if name == "" || name == "-" || notSettings[name] {
			continue
		}
		if !kept[name] {
			t.Errorf("route.Account.%s (%q) is not kept in config history: add it to AccountSettings and restoreAccount, or to notSettings when it is not a setting", f.Name, name)
		}
	}
}

type racingRedactor struct {
	*configdoc.Redactor
	race func()
}

func (r *racingRedactor) RestoreSettings(sent, current []byte) ([]byte, error) {
	if r.race != nil {
		race := r.race
		r.race = nil
		race()
	}
	return r.Redactor.RestoreSettings(sent, current)
}

func TestPatchKeepsTheRecordItReplacedAsBefore(t *testing.T) {
	m, creds := movedStoreWith(t, protocol.Credential{Kind: protocol.CredentialOAuth, AccessToken: "fake-access-token-7f3a"}, `{"region":"eu"}`)
	red := &racingRedactor{Redactor: configdoc.NewRedactor()}
	red.race = func() {
		if _, err := creds.SetAccount("a", func(a *route.Account) error { a.Priority = 3; return nil }, nil, nil); err != nil {
			t.Error(err)
		}
	}
	m.Redactor = red
	var before, after cred.Record
	m.AccountChanged = func(_ *http.Request, b, a cred.Record) { before, after = b, a }
	if w := patchAccount(m, `{"settings": {"region": "us"}, "weight": 2}`); w.Code != http.StatusOK {
		t.Fatalf("PATCH = %d (%s)", w.Code, w.Body)
	}
	if before.Account.Priority != 3 || before.Version+1 != after.Version {
		t.Errorf("history was handed before = priority %d, version %d (after: version %d); want the record the PATCH replaced, with the change made while it ran", before.Account.Priority, before.Version, after.Version)
	}
}

func TestRestoredHeadersNeverWriteAPlaceholder(t *testing.T) {
	m := NewManagement(func() *Config { return &Config{} }, nil, nil)
	red := configdoc.NewRedactor()
	m.Redactor = red
	kept := map[string]string{"X-Team": "red", "X-Note": red.Placeholder("typed by hand")}
	got, notes := m.restoredHeaders(kept, map[string]string{"Authorization": "Bearer fake-header-secret-2b6f"})
	want := map[string]string{"X-Team": "red", "Authorization": "Bearer fake-header-secret-2b6f"}
	if !reflect.DeepEqual(got, want) || len(notes) != 1 || !strings.Contains(notes[0], "X-Note") {
		t.Errorf("restored headers = %v, notes %v; want %v and a note for X-Note", got, notes, want)
	}
}

func TestRestoredSettingsDropOnlyTheListWhoseSecretIsGone(t *testing.T) {
	m := NewManagement(func() *Config { return &Config{} }, nil, nil)
	red := configdoc.NewRedactor()
	m.Redactor = red
	kept := json.RawMessage(`{"region":"eu","pool":[{"name":"one","api_key":"` + red.Placeholder("fake-secret-then") + `"}],"tags":["a","b"]}`)
	got, notes := m.restoredSettings(kept, nil)
	if string(got) != `{"region":"eu","tags":["a","b"]}` || len(notes) != 1 || !strings.Contains(notes[0], "setting pool held a secret in a list") {
		t.Errorf("restored settings = %s, notes %v", got, notes)
	}
}

func TestARestoreToAnotherAddressSaysHowToMoveTheAccount(t *testing.T) {
	m := NewManagement(func() *Config { return &Config{} }, nil, nil)
	m.Redactor = configdoc.NewRedactor()
	key := protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: "fake-api-key-3c9d"}
	bound := key
	bound.Data = json.RawMessage(`{"base_url":"https://one.example/v1"}`)
	signIn := protocol.Credential{Kind: protocol.CredentialOAuth, AccessToken: "fake-access-token-7f3a"}
	secretHeaders := route.Account{Headers: map[string]string{"Authorization": "Bearer fake-header-secret-2b6f"}}
	for _, c := range []struct {
		name    string
		account route.Account
		cred    protocol.Credential
		want    []string
		notWant []string
	}{
		{"key", route.Account{}, key, []string{"pluxy account set keyed with the new address and api_key=-"}, []string{"secret headers"}},
		{"key and secret headers", secretHeaders, key, []string{"api_key=-", "secret headers and settings written out again"}, nil},
		{"key bound to its address", route.Account{}, bound, []string{"bound by its provider", "remove the account and add it again"}, []string{"api_key=-"}},
		{"sign-in", route.Account{}, signIn, []string{"remove the account and sign in again"}, []string{"api_key=-"}},
		{"no credential secret", secretHeaders, protocol.Credential{Kind: protocol.CredentialOAuth}, []string{"pluxy account set keyed", "secret headers and settings out again"}, []string{"api_key=-"}},
	} {
		msg := m.movedError("keyed", c.account, c.cred).Error()
		for _, w := range c.want {
			if !strings.Contains(msg, w) {
				t.Errorf("%s: %q lacks %q", c.name, msg, w)
			}
		}
		for _, w := range c.notWant {
			if strings.Contains(msg, w) {
				t.Errorf("%s: %q says %q", c.name, msg, w)
			}
		}
		if strings.HasPrefix(msg, "invalid request") || !strings.Contains(msg, "another address") {
			t.Errorf("%s: %q", c.name, msg)
		}
	}
}

func TestConditionalAccountPatchChecksAgainBeforeReplacingTheRecord(t *testing.T) {
	m, creds := movedStoreWith(t, protocol.Credential{Kind: protocol.CredentialOAuth, AccessToken: "fake-access"}, `{"region":"eu"}`)
	red := &racingRedactor{Redactor: configdoc.NewRedactor()}
	m.Redactor = red
	seen, _ := m.View("a")
	red.race = func() {
		if _, err := creds.SetAccount("a", func(a *route.Account) error { a.SpendPaidUsage = true; return nil }, nil, nil); err != nil {
			t.Fatal(err)
		}
	}
	m.AccountChanged = func(*http.Request, cred.Record, cred.Record) { t.Error("a refused change went to history") }
	w := patchAccount(m, fmt.Sprintf(`{"settings_revision":%q,"settings":{"region":"us"},"spend_paid_usage":false}`, seen.SettingsRevision))
	if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), `"settings_changed"`) {
		t.Fatalf("PATCH after a concurrent edit = %d %s", w.Code, w.Body)
	}
	rec, _ := creds.Record("a")
	if string(rec.Account.Settings) != `{"region":"eu"}` || !rec.Account.SpendPaidUsage || rec.Version != seen.Version+1 {
		t.Error("the stale request overwrote the concurrent edit")
	}
}

func TestSettingsRevisionIgnoresStatusButProtectsTheSignIn(t *testing.T) {
	m, creds := movedStoreWith(t, protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: "fake-original"}, `{"region":"eu"}`)
	m.state = route.NewState()
	seen, _ := m.View("a")
	now := time.Now()
	m.state.NoteQuota("a", &protocol.Quota{Limits: []protocol.QuotaLimit{{ID: "daily"}}}, now, now)
	if _, err := creds.SetDisabled("a", true); err != nil {
		t.Fatal(err)
	}
	next, _ := m.View("a")
	if next.Quota == nil || next.Health.State == seen.Health.State || next.Version == seen.Version {
		t.Fatal("the account did not change status")
	}
	if w := patchAccount(m, fmt.Sprintf(`{"settings_revision":%q,"label":"Work"}`, seen.SettingsRevision)); w.Code != http.StatusOK {
		t.Fatalf("PATCH after a status change = %d %s", w.Code, w.Body)
	}
	work, _ := m.View("a")
	if !work.Disabled || work.Label != "Work" || work.SettingsRevision == seen.SettingsRevision {
		t.Fatal("changing the label did not preserve the current state and give a new revision")
	}
	if w := patchAccount(m, `{"api_key":"fake-replacement"}`); w.Code != http.StatusOK {
		t.Fatalf("replacement key = %d %s", w.Code, w.Body)
	}
	w := patchAccount(m, fmt.Sprintf(`{"settings_revision":%q,"spend_paid_usage":true}`, work.SettingsRevision))
	if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), `"settings_changed"`) {
		t.Fatalf("consent for a replaced sign-in = %d %s", w.Code, w.Body)
	}
}

func TestSettingsRevisionCannotChangeWhereAnAccountLives(t *testing.T) {
	m, creds := movedStoreWith(t, protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: "fake-original"}, `{"region":"eu"}`)
	if err := creds.SetLeaseHome("home-1"); err != nil {
		t.Fatal(err)
	}
	seen, _ := m.View("a")
	for _, fields := range []string{
		`"settings_revision":null`, `"settings_revision":""`, `"settings_revision":1`,
		fmt.Sprintf(`"settings_revision":%q,"only_here":false`, seen.SettingsRevision),
		fmt.Sprintf(`"settings_revision":%q,"disabled":true`, seen.SettingsRevision),
	} {
		if w := patchAccount(m, `{"priority":5,`+fields+`}`); w.Code != http.StatusBadRequest {
			t.Fatalf("PATCH %s = %d %s", fields, w.Code, w.Body)
		}
	}
	if got, _ := creds.Record("a"); got.Version != seen.Version || got.ToHome != "" || got.Account.Priority != 0 || got.Disabled {
		t.Fatal("a refused edit changed the account")
	}
}
