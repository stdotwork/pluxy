package core

import (
	"bufio"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/internal/events"
	"github.com/stdotwork/pluxy/internal/route"
	"github.com/stdotwork/pluxy/internal/usage"
	"github.com/stdotwork/pluxy/management"
	"github.com/stdotwork/pluxy/sdk/llm"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

func awaitEvent[T any](t *testing.T, sub *events.Subscription, typ string) (T, management.Event) {
	t.Helper()
	var data T
	select {
	case ev, ok := <-sub.Events():
		if !ok {
			t.Fatal("the event stream closed")
		}
		if ev.Type != typ {
			t.Fatalf("event %q %s, want %s", ev.Type, ev.Data, typ)
		}
		if err := json.Unmarshal(ev.Data, &data); err != nil {
			t.Fatal(err)
		}
		return data, ev
	case <-time.After(10 * time.Second):
		t.Fatalf("no %s event", typ)
	}
	return data, management.Event{}
}

func (r *rulesCore) chatModel(model string) int {
	r.t.Helper()
	body := `{"model":"` + model + `","messages":[{"role":"user","content":"hi"}]}`
	req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer fake-client-key-1")
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	r.handler.ServeHTTP(rec, req)
	return rec.Code
}

func (r *rulesCore) editConfig(change func(doc map[string]any)) {
	r.t.Helper()
	path := r.core.opts.ConfigPath
	b, err := os.ReadFile(path)
	if err != nil {
		r.t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(b, &doc); err != nil {
		r.t.Fatal(err)
	}
	change(doc)
	b, _ = json.Marshal(doc)
	if err := os.WriteFile(path, b, 0o600); err != nil {
		r.t.Fatal(err)
	}
}

func (r *rulesCore) account(id string) management.Account {
	r.t.Helper()
	rec := manageCall(r.t, r.core.Management(), http.MethodGet, "/accounts", "")
	var reply management.AccountsReply
	if err := json.Unmarshal(rec.Body.Bytes(), &reply); err != nil {
		r.t.Fatal(err)
	}
	for _, a := range reply.Accounts {
		if a.ID == id {
			return a
		}
	}
	r.t.Fatalf("GET /accounts lists no account %q", id)
	return management.Account{}
}

func TestRequestFinishedIsTheUsageRecordGETShows(t *testing.T) {
	r := startRulesCore(t)
	sub := r.core.Events().Subscribe([]string{management.EventRequestFinished}, "")
	defer sub.Close()
	r.chat()
	got, _ := awaitEvent[usage.Event](t, sub, management.EventRequestFinished)
	if got.Seq == 0 || got.Model != "m" || got.Endpoint != "/v1/chat/completions" || got.Account != "a" || got.AccountName != "a" || got.Provider != echoFakeID || got.Failed || got.Status != http.StatusOK {
		t.Fatalf("event = %+v", got)
	}
	rec := manageCall(t, r.core.Management(), http.MethodGet, "/usage/events", "")
	var stored management.UsageEventsReply
	if err := json.Unmarshal(rec.Body.Bytes(), &stored); err != nil {
		t.Fatal(err)
	}
	if len(stored.Events) != 1 || !reflect.DeepEqual(stored.Events[0], got) {
		t.Fatalf("stored events %+v, want exactly the event %+v", stored.Events, got)
	}
}

func TestRequestFinishedIsPublishedAlsoWithUsageStatisticsOff(t *testing.T) {
	r := startEchoCore(t, func(doc map[string]any) { doc["usage"] = map[string]any{"enabled": false} })
	sub := r.core.Events().Subscribe([]string{management.EventRequestFinished}, "")
	defer sub.Close()
	r.chat()
	got, _ := awaitEvent[usage.Event](t, sub, management.EventRequestFinished)
	if got.Seq != 0 || got.Model != "m" || got.Account != "a" || got.Status != http.StatusOK {
		t.Fatalf("event = %+v, want seq 0 and the request's record", got)
	}
	rec := manageCall(t, r.core.Management(), http.MethodGet, "/usage/events", "")
	var stored management.UsageEventsReply
	if err := json.Unmarshal(rec.Body.Bytes(), &stored); err != nil {
		t.Fatal(err)
	}
	if stored.Enabled || len(stored.Events) != 0 {
		t.Fatalf("usage statistics are off but GET /usage/events = %+v", stored)
	}
}

func TestRequestFinishedForAFailedRequest(t *testing.T) {
	r := startRulesCore(t)
	sub := r.core.Events().Subscribe([]string{management.EventRequestFinished}, "")
	defer sub.Close()
	if code := r.chatModel("limited"); code != http.StatusTooManyRequests {
		t.Fatalf("status %d, want 429", code)
	}
	got, _ := awaitEvent[usage.Event](t, sub, management.EventRequestFinished)
	if !got.Failed || got.ErrorCode != "rate_limit" || got.Model != "limited" {
		t.Fatalf("event = %+v", got)
	}
}

func TestRequestStartedComesBeforeRoutingWithTheIDRequestFinishedCarries(t *testing.T) {
	r := startRulesCore(t)
	sub := r.core.Events().Subscribe([]string{management.EventRequestStarted, management.EventRequestFinished}, "")
	defer sub.Close()
	r.chat()
	started, _ := awaitEvent[management.RequestStarted](t, sub, management.EventRequestStarted)
	finished, _ := awaitEvent[usage.Event](t, sub, management.EventRequestFinished)
	if started.ID == "" || started.ID != finished.ID || started.Model != "m" || started.Endpoint != "/v1/chat/completions" || started.Stream ||
		started.KeyID != finished.KeyID || started.Label != finished.Label || !started.StartedAt.Equal(finished.Timestamp) {
		t.Fatalf("request.started = %+v, request.finished = %+v", started, finished)
	}
}

func TestRequestStartedHoldsNoAccountAndNoSecret(t *testing.T) {
	r := startRulesCore(t)
	sub := r.core.Events().Subscribe([]string{management.EventRequestStarted}, "")
	defer sub.Close()
	r.chat()
	_, ev := awaitEvent[management.RequestStarted](t, sub, management.EventRequestStarted)
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(ev.Data, &fields); err != nil {
		t.Fatal(err)
	}
	for name := range fields {
		switch name {
		case "id", "started_at", "endpoint", "stream", "model", "key_id", "label":
		default:
			t.Errorf("request.started has %q: %s", name, ev.Data)
		}
	}
	if strings.Contains(string(ev.Data), "fake-client-key-1") {
		t.Errorf("request.started holds the client key: %s", ev.Data)
	}
}

func TestRequestFinishedOfARequestNoAccountTookCarriesItsStartedID(t *testing.T) {
	r := startRulesCore(t)
	sub := r.core.Events().Subscribe([]string{management.EventRequestStarted, management.EventRequestFinished}, "")
	defer sub.Close()
	if code := r.chatModel("no-such-model"); code == http.StatusOK {
		t.Fatal("a model no account serves was served")
	}
	started, _ := awaitEvent[management.RequestStarted](t, sub, management.EventRequestStarted)
	finished, _ := awaitEvent[usage.Event](t, sub, management.EventRequestFinished)
	if !finished.Failed || finished.Account != "" || started.ID == "" || finished.ID != started.ID {
		t.Fatalf("request.started = %+v, request.finished = %+v", started, finished)
	}
}

func TestAPackageCannotListenToRequestStarted(t *testing.T) {
	if _, ok := protocol.EventPermission(management.EventRequestStarted); ok {
		t.Fatal("request.started reaches packages, but the extension protocol does not carry it")
	}
}

func TestAccountChangedFollowsACooldownThatEndsByItself(t *testing.T) {
	r := startRulesCore(t)
	sub := r.core.Events().Subscribe([]string{management.EventAccountChanged}, "")
	defer sub.Close()
	r.chatModel("limited")
	cooling, _ := awaitEvent[management.AccountChanged](t, sub, management.EventAccountChanged)
	if cooling.ID != "a" || cooling.OldState != "ok" || cooling.State != "cooling" || cooling.Until == nil || cooling.Reason == "" || cooling.Provider != echoFakeID || cooling.PublicID == "" {
		t.Fatalf("event = %+v", cooling)
	}
	shown := r.account("a")
	if shown.Health.State != "cooling" || shown.Health.Until == nil || !shown.Health.Until.Equal(*cooling.Until) || shown.Health.Why != cooling.Reason {
		t.Fatalf("GET /accounts shows %+v, the event %+v", shown.Health, cooling)
	}
	back, _ := awaitEvent[management.AccountChanged](t, sub, management.EventAccountChanged)
	if late := time.Since(*cooling.Until); back.ID != "a" || back.OldState != "cooling" || back.State != "ok" || back.Until != nil || late > time.Second {
		t.Fatalf("event %+v arrived %v after the cooldown ended, want cooling → ok within a second", back, late)
	}
	expectNoEvent(t, sub)
}

func recheckAccountsEvery(t *testing.T, d time.Duration) {
	was := accountRecheck
	accountRecheck = d
	t.Cleanup(func() { accountRecheck = was })
}

func TestAccountChangedFollowsAWaitThatEndedWhileTheComputerSlept(t *testing.T) {
	recheckAccountsEvery(t, 20*time.Millisecond)
	r := startRulesCore(t)
	sub := r.core.Events().Subscribe([]string{management.EventAccountChanged}, "")
	defer sub.Close()
	now := time.Now()
	r.core.state.Load([]route.SavedBlock{{Account: "a", Scope: llm.ScopeCredential, Kind: "rate_limit", Source: route.SourceProvider, Until: now.Add(time.Hour)}}, now, nil)
	if got, _ := awaitEvent[management.AccountChanged](t, sub, management.EventAccountChanged); got.State != "cooling" {
		t.Fatalf("event = %+v, want cooling", got)
	}
	r.core.state.OnChange(func() {})
	r.core.state.Reset(route.Account{ID: "a"}, now)
	if got, _ := awaitEvent[management.AccountChanged](t, sub, management.EventAccountChanged); got.OldState != "cooling" || got.State != "ok" {
		t.Fatalf("event = %+v, want cooling → ok though its timer still has an hour to go", got)
	}
}

func TestAccountChangedComesOnceForAPause(t *testing.T) {
	recheckAccountsEvery(t, 5*time.Millisecond)
	r := startEchoCore(t, func(doc map[string]any) {
		doc["routing"] = map[string]any{"pause_provider_after": 1}
		doc["extension"].(map[string]any)["accounts"].([]any)[0].(map[string]any)["models"] = []string{"m", "down"}
	})
	sub := r.core.Events().Subscribe([]string{management.EventAccountChanged}, "")
	defer sub.Close()
	r.chatModel("down")
	for {
		if got, _ := awaitEvent[management.AccountChanged](t, sub, management.EventAccountChanged); strings.HasSuffix(got.Reason, ": paused") {
			break
		}
	}
	expectNoEvent(t, sub)
}

func TestAccountViewsStayCurrentWithNoListener(t *testing.T) {
	r := startRulesCore(t)
	for _, quiet := range []time.Duration{300 * time.Millisecond, time.Second} {
		r.chatModel("limited")
		time.Sleep(quiet)
		sub := r.core.Events().Subscribe([]string{management.EventAccountChanged}, "")
		got, _ := awaitEvent[management.AccountChanged](t, sub, management.EventAccountChanged)
		sub.Close()
		if got.OldState == "cooling" && got.State == "ok" {
			return
		}
		if got.OldState != "ok" || got.State != "cooling" || got.Until == nil {
			t.Fatalf("event = %+v, want cooling → ok: the cooldown began while no one listened", got)
		}
		t.Logf("core saw the cooldown only after %s, once a listener came: trying again with a longer wait", quiet)
		time.Sleep(time.Until(*got.Until) + 500*time.Millisecond)
	}
	t.Fatal("each time, core published the cooldown that began while no one listened only once someone listened")
}

func TestAccountChangedForAnAddedAndARemovedAccount(t *testing.T) {
	r := startRulesCore(t)
	sub := r.core.Events().Subscribe([]string{management.EventAccountChanged}, "")
	defer sub.Close()
	accounts := func(doc map[string]any) *[]any {
		ext := doc["extension"].(map[string]any)
		list := ext["accounts"].([]any)
		return &list
	}
	r.editConfig(func(doc map[string]any) {
		list := append(*accounts(doc), map[string]any{"id": "b", "models": []string{"m"}, "credential": map[string]any{"kind": "api_key", "api_key": "sk-fake-9876543210"}})
		doc["extension"].(map[string]any)["accounts"] = list
	})
	if err := r.core.Reload("test"); err != nil {
		t.Fatal(err)
	}
	added, _ := awaitEvent[management.AccountChanged](t, sub, management.EventAccountChanged)
	if added.ID != "b" || added.OldState != management.AccountNone || added.State != "ok" || added.Provider != echoFakeID || added.PublicID == "" {
		t.Fatalf("event for the added account = %+v", added)
	}
	r.editConfig(func(doc map[string]any) {
		doc["extension"].(map[string]any)["accounts"] = (*accounts(doc))[:1]
	})
	if err := r.core.Reload("test"); err != nil {
		t.Fatal(err)
	}
	removed, _ := awaitEvent[management.AccountChanged](t, sub, management.EventAccountChanged)
	if removed.ID != "b" || removed.OldState != "ok" || removed.State != management.AccountNone || removed.Provider != echoFakeID || removed.Until != nil {
		t.Fatalf("event for the removed account = %+v", removed)
	}
	expectNoEvent(t, sub)
}

func TestQuotaUpdatedFollowsEachReading(t *testing.T) {
	r := startRulesCore(t)
	sub := r.core.Events().Subscribe([]string{management.EventQuotaUpdated}, "")
	defer sub.Close()
	rec := manageCall(t, r.core.Management(), http.MethodGet, "/accounts/a/quota", "")
	var reply management.QuotaReply
	if err := json.Unmarshal(rec.Body.Bytes(), &reply); err != nil || rec.Code != http.StatusOK {
		t.Fatalf("quota: %d %s (%v)", rec.Code, rec.Body, err)
	}
	got, _ := awaitEvent[management.QuotaUpdated](t, sub, management.EventQuotaUpdated)
	if got.Account != "a" || got.PublicID == "" || got.Provider != echoFakeID || !got.FetchedAt.Equal(reply.FetchedAt) || got.Quota == nil ||
		got.Quota.Plan != "fake" || len(got.Quota.Limits) != 1 || got.Quota.Limits[0].ID != "five_hour" || *got.Quota.Limits[0].UsedPercent != 42 {
		t.Fatalf("event = %+v, quota %+v", got, got.Quota)
	}
}

func TestConfigChangedNamesOnlyTheSectionsThatChanged(t *testing.T) {
	r := startRulesCore(t)
	sub := r.core.Events().Subscribe([]string{management.EventConfigChanged}, "")
	defer sub.Close()
	reload := func(why string) {
		t.Helper()
		if err := r.core.Reload(why); err != nil {
			t.Fatal(err)
		}
	}
	reload("nothing changed")
	expectNoEvent(t, sub)

	r.editConfig(func(doc map[string]any) { doc["token_count_estimate"] = false })
	reload("one section")
	one, _ := awaitEvent[management.ConfigChanged](t, sub, management.EventConfigChanged)
	if !reflect.DeepEqual(one.Sections, []string{"token_count_estimate"}) || one.Reason != "one section" || one.Revision != r.core.cur.Load().revision {
		t.Fatalf("event = %+v, revision now %d", one, r.core.cur.Load().revision)
	}

	const newKey = "sk-client-key-that-must-not-leak"
	r.editConfig(func(doc map[string]any) {
		doc["token_count_estimate"] = true
		doc["client_keys"] = []string{"fake-client-key-1", newKey}
		doc["drop_policy"] = "reject"
	})
	reload("three sections")
	three, ev := awaitEvent[management.ConfigChanged](t, sub, management.EventConfigChanged)
	if !reflect.DeepEqual(three.Sections, []string{"client_keys", "drop_policy", "token_count_estimate"}) || three.Reason != "three sections" || three.Revision != one.Revision+1 {
		t.Fatalf("event = %+v", three)
	}
	if strings.Contains(string(ev.Data), newKey) || strings.Contains(string(ev.Data), "reject") {
		t.Fatalf("the event holds a value: %s", ev.Data)
	}
}

func TestCoreStartedAtStartAndAfterAReload(t *testing.T) {
	bus := events.New()
	sub := bus.Subscribe([]string{management.EventCoreStarted}, "")
	defer sub.Close()
	cfg, _ := json.Marshal(map[string]any{
		"listen": "127.0.0.1:0", "client_keys": []string{"fake-client-key-1"}, "management_key": "mgmt-key",
		"packages": map[string]any{"dir": filepath.Join(t.TempDir(), "packages")},
	})
	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(path, cfg, 0o600); err != nil {
		t.Fatal(err)
	}
	c, err := Start(Options{ConfigPath: path, Events: bus})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Stop)
	started, _ := awaitEvent[management.CoreStarted](t, sub, management.EventCoreStarted)
	if started.Version == "" || started.Revision != 1 || started.Reason != "start" {
		t.Fatalf("event at start = %+v", started)
	}
	if rec := manageCall(t, c.Management(), http.MethodPost, "/reload", ""); rec.Code != http.StatusOK {
		t.Fatalf("reload: %d %s", rec.Code, rec.Body)
	}
	reloaded, _ := awaitEvent[management.CoreStarted](t, sub, management.EventCoreStarted)
	if reloaded.Version != started.Version || reloaded.Revision != 2 || reloaded.Reason != "reload" {
		t.Fatalf("event after the reload = %+v", reloaded)
	}
}

func openEventStream(t *testing.T, base, forwardedFor string) <-chan string {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, base+management.Prefix+"/events", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer mgmt-key")
	if forwardedFor != "" {
		req.Header.Set("X-Forwarded-For", forwardedFor)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { resp.Body.Close() })
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /events forwarded for %q = %d", forwardedFor, resp.StatusCode)
	}
	types := make(chan string, 16)
	go func() {
		defer close(types)
		for sc := bufio.NewScanner(resp.Body); sc.Scan(); {
			if typ, ok := strings.CutPrefix(sc.Text(), "event: "); ok {
				types <- typ
			}
		}
	}()
	expectNext(t, types, management.EventReady)
	return types
}

func expectNext(t *testing.T, types <-chan string, want string) {
	t.Helper()
	select {
	case got := <-types:
		if got != want {
			t.Fatalf("next on the event stream: %q, want %q", got, want)
		}
	case <-time.After(10 * time.Second):
		t.Fatalf("nothing on the event stream, want %q", want)
	}
}

func TestTurningRemoteManagementOffEndsOnlyTheStreamsOfOtherComputers(t *testing.T) {
	h, _ := startManagementCore(t, strings.Replace(managementTestConfig, `{`, `{"management_allow_remote":true,`, 1))
	core := httptest.NewServer(h)
	t.Cleanup(core.Close)
	here := openEventStream(t, core.URL, "")
	elsewhere := openEventStream(t, core.URL, "198.51.100.9")

	if rec := manageCall(t, h, http.MethodPatch, "/settings", `{"management_allow_remote": false}`); rec.Code != http.StatusOK {
		t.Fatalf("PATCH /settings = %d %s", rec.Code, rec.Body)
	}
	const ended = ""
	expectNext(t, elsewhere, ended)
	expectNext(t, here, management.EventConfigChanged)
}

func TestAccountChangedForQuotaOnlyEvenWhenHealthStaysOK(t *testing.T) {
	r := startRulesCore(t)
	sub := r.core.Events().Subscribe([]string{management.EventAccountChanged}, "")
	defer sub.Close()
	for _, body := range []string{`{"quota_only":true}`, `{"quota_only":false}`} {
		rec := manageCall(t, r.core.Management(), http.MethodPatch, "/accounts/a", body)
		if rec.Code != http.StatusOK {
			t.Fatalf("PATCH %s: %d %s", body, rec.Code, rec.Body)
		}
		got, _ := awaitEvent[management.AccountChanged](t, sub, management.EventAccountChanged)
		if got.ID != "a" || got.State != "ok" || got.OldState != "ok" {
			t.Fatalf("event after %s = %+v", body, got)
		}
	}
	expectNoEvent(t, sub)
}
