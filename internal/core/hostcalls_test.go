package core

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/internal/cred"
	"github.com/stdotwork/pluxy/internal/host"
	"github.com/stdotwork/pluxy/internal/packages"
	"github.com/stdotwork/pluxy/internal/route"
	"github.com/stdotwork/pluxy/internal/testenv"
	"github.com/stdotwork/pluxy/internal/usage"
	"github.com/stdotwork/pluxy/management"
	"github.com/stdotwork/pluxy/sdk/llm"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

const (
	statePackage    = "coretest/state"
	notifierPackage = "coretest/notifier"
)

func hostCall[T any](t *testing.T, c *Core, pkg, method string, params any) (T, *llm.Error) {
	t.Helper()
	var out T
	raw, err := json.Marshal(params)
	if err != nil {
		t.Fatal(err)
	}
	if s, ok := params.(string); ok {
		raw = json.RawMessage(s)
	}
	result, e := c.calls.Call(context.Background(), pkg, protocol.Minor, method, raw)
	if e != nil {
		return out, e
	}
	if err := json.Unmarshal(result, &out); err != nil {
		t.Fatalf("%s result %s: %v", method, result, err)
	}
	return out, nil
}

func mustHost[T any](t *testing.T, c *Core, pkg, method string, params any) T {
	t.Helper()
	out, e := hostCall[T](t, c, pkg, method, params)
	if e != nil {
		t.Fatalf("%s: %+v", method, e)
	}
	return out
}

func wantCode(t *testing.T, e *llm.Error, code, mentions string) {
	t.Helper()
	if e == nil || e.Code != code || !strings.Contains(e.Message, mentions) {
		t.Errorf("error %+v, want %s mentioning %q", e, code, mentions)
	}
}

func programPackage(t *testing.T) string {
	t.Helper()
	return programPackageWith(t, map[string]any{"id": statePackage, "title": "Core test state"})
}

func programPackageWith(t *testing.T, fields map[string]any) string {
	t.Helper()
	dir := testenv.Dir(t)
	manifest := map[string]any{"manifest_version": 2, "version": "1.0.0", "summary": "Keeps state.",
		"protocol": []int{protocol.Version}, "programs": map[string]string{runtime.GOOS + "/" + runtime.GOARCH: testenv.Program(t, dir, "ext")}}
	maps.Copy(manifest, fields)
	m, _ := json.Marshal(manifest)
	if err := os.WriteFile(filepath.Join(dir, "pluxy-extension.json"), m, 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

type stoppable struct {
	*Core
	once sync.Once
}

func (s *stoppable) stop() { s.once.Do(s.Core.Stop) }

func startHostCore(t *testing.T, path string) *stoppable {
	t.Helper()
	c, err := Start(Options{ConfigPath: path})
	if err != nil {
		t.Fatal(err)
	}
	s := &stoppable{Core: c}
	t.Cleanup(s.stop)
	return s
}

func hostCoreConfig(t *testing.T) (string, string) {
	t.Helper()
	pkgDir := filepath.Join(t.TempDir(), "packages")
	cfg, _ := json.Marshal(map[string]any{"listen": "127.0.0.1:0", "client_keys": []string{"fake-client-key-1"}, "management_key": "mgmt-key",
		"packages": map[string]any{"dir": pkgDir}})
	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(path, cfg, 0o600); err != nil {
		t.Fatal(err)
	}
	return path, pkgDir
}

func installProgram(t *testing.T, c *Core, folder string) {
	t.Helper()
	if _, err := c.Install(context.Background(), InstallRequest{Source: &packages.Source{Kind: packages.SourceFolder, Path: folder}, AllowUnverified: true, Enable: true}); err != nil {
		t.Fatal(err)
	}
}

func TestHostStateSurvivesARestartAndGoesWithThePackage(t *testing.T) {
	path, pkgDir := hostCoreConfig(t)
	folder := programPackage(t)
	c := startHostCore(t, path)
	installProgram(t, c.Core, folder)
	keys := map[string]string{"seen/alpha-1": `{"at":"2026-12-01T09:30:00Z","pct":85}`, "../../escape": "true", "ünï ☃": `"x"`}
	for k, v := range keys {
		mustHost[struct{}](t, c.Core, statePackage, protocol.HostStatePut, protocol.StatePut{Key: k, Value: json.RawMessage(v)})
	}
	if got := mustHost[protocol.StateKeys](t, c.Core, statePackage, protocol.HostStateList, protocol.StateList{Prefix: "seen/"}); !reflect.DeepEqual(got.Keys, []string{"seen/alpha-1"}) {
		t.Fatalf("list seen/ = %q", got.Keys)
	}
	c.stop()

	c = startHostCore(t, path)
	for k, v := range keys {
		got := mustHost[protocol.StateValue](t, c.Core, statePackage, protocol.HostStateGet, protocol.StateKey{Key: k})
		if !got.Found || string(got.Value) != v {
			t.Errorf("after a restart %q = %+v, want %s", k, got, v)
		}
	}
	if _, err := os.Stat(filepath.Join(pkgDir, "escape")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a key with .. wrote outside the state folder: %v", err)
	}
	if _, err := c.SetEnabled(statePackage, false); err != nil {
		t.Fatal(err)
	}
	if _, err := c.SetEnabled(statePackage, true); err != nil {
		t.Fatal(err)
	}
	if got := mustHost[protocol.StateFound](t, c.Core, statePackage, protocol.HostStateDelete, protocol.StateKey{Key: "ünï ☃"}); !got.Found {
		t.Error("turning the package off and on lost its state")
	}
	if err := c.RemovePackage(statePackage, false); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(pkgDir, ".state", "coretest")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the state of a removed package is still on disk: %v", err)
	}
	_, e := hostCall[protocol.StateValue](t, c.Core, statePackage, protocol.HostStateGet, protocol.StateKey{Key: "seen/alpha-1"})
	wantCode(t, e, llm.CodeUnavailable, statePackage)
	installProgram(t, c.Core, folder)
	if got := mustHost[protocol.StateValue](t, c.Core, statePackage, protocol.HostStateGet, protocol.StateKey{Key: "seen/alpha-1"}); got.Found {
		t.Errorf("a package installed again found the state of the one removed: %+v", got)
	}
}

func TestHostStateOfARemovedPackageStaysGoneWhenItsFilesCannotBeDeleted(t *testing.T) {
	path, pkgDir := hostCoreConfig(t)
	folder := programPackage(t)
	c := startHostCore(t, path)
	installProgram(t, c.Core, folder)
	mustHost[struct{}](t, c.Core, statePackage, protocol.HostStatePut, protocol.StatePut{Key: "k", Value: json.RawMessage(`"old"`)})
	publisher := filepath.Join(pkgDir, ".state", "coretest")
	testenv.LockFolder(t, filepath.Join(publisher, "state"))
	t.Cleanup(func() {
		if _, err := os.Lstat(publisher); err == nil {
			testenv.UnlockTree(t, publisher)
		}
	})
	if err := c.RemovePackage(statePackage, false); err != nil {
		t.Fatal(err)
	}
	installProgram(t, c.Core, folder)
	if got := mustHost[protocol.StateValue](t, c.Core, statePackage, protocol.HostStateGet, protocol.StateKey{Key: "k"}); got.Found {
		t.Fatalf("a package installed again found the state of the one removed: %+v", got)
	}
	c.stop()

	testenv.UnlockTree(t, publisher)
	c = startHostCore(t, path)
	if got := mustHost[protocol.StateValue](t, c.Core, statePackage, protocol.HostStateGet, protocol.StateKey{Key: "k"}); got.Found {
		t.Fatalf("after a restart the package found the state of the one removed: %+v", got)
	}
	if entries, err := os.ReadDir(publisher); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("after a restart the publisher's state folder holds %v, %v; want what was set aside deleted and the empty folder with it", entries, err)
	}
}

func TestHostStateParams(t *testing.T) {
	r := startRulesCore(t)
	c := r.core
	_, e := hostCall[struct{}](t, c, echoFakeID, protocol.HostStatePut, `{"key": 5, "value": 1}`)
	wantCode(t, e, llm.CodeInvalidRequest, "key must be a string")
	_, e = hostCall[struct{}](t, c, echoFakeID, protocol.HostStatePut, `{"key": "k"}`)
	wantCode(t, e, llm.CodeInvalidRequest, "value")
	_, e = hostCall[struct{}](t, c, echoFakeID, protocol.HostStateGet, `{"key": ""}`)
	wantCode(t, e, llm.CodeInvalidRequest, "key must be 1 to 256 bytes")
	_, e = hostCall[struct{}](t, c, echoFakeID, protocol.HostStatePut, protocol.StatePut{Key: "big", Value: json.RawMessage(`"` + strings.Repeat("x", protocol.MaxStateValue) + `"`)})
	wantCode(t, e, protocol.CodeTooLarge, "value")
	_, e = hostCall[struct{}](t, c, echoFakeID, protocol.HostStateGet, `[1]`)
	wantCode(t, e, llm.CodeInvalidRequest, "params must be a JSON object")
	got := mustHost[protocol.StateValue](t, c, echoFakeID, protocol.HostStateGet, protocol.StateKey{Key: "none"})
	if got.Found || got.Value != nil {
		t.Errorf("a key never put: %+v", got)
	}
	mustHost[struct{}](t, c, echoFakeID, protocol.HostStatePut, `{"key": "n", "value": null}`)
	if got := mustHost[protocol.StateValue](t, c, echoFakeID, protocol.HostStateGet, protocol.StateKey{Key: "n"}); !got.Found || string(got.Value) != "null" {
		t.Errorf("a null value read back as %+v", got)
	}
}

func TestHostAccountsAndQuotaShowWhatCoreHolds(t *testing.T) {
	r := startRulesCore(t)
	c := r.core
	raw, e := c.calls.Call(context.Background(), echoFakeID, protocol.Minor, protocol.HostAccountsList, nil)
	if e != nil {
		t.Fatal(e)
	}
	if strings.Contains(string(raw), "sk-fake-0123456789") {
		t.Fatalf("accounts.list holds the credential: %s", raw)
	}
	var list protocol.HostAccounts
	if err := json.Unmarshal(raw, &list); err != nil {
		t.Fatal(err)
	}
	shown := r.account("a")
	want := protocol.HostAccount{ID: "a", PublicID: shown.PublicID, Provider: echoFakeID, Kind: shown.Kind, State: "ok"}
	if len(list.Accounts) != 1 || !reflect.DeepEqual(list.Accounts[0], want) {
		t.Fatalf("accounts = %+v, want %+v", list.Accounts, want)
	}
	if _, err := c.setConfigAccountOff("a", cred.Switch{Off: true}, nil); err != nil {
		t.Fatal(err)
	}
	off := mustHost[protocol.HostAccounts](t, c, echoFakeID, protocol.HostAccountsList, nil)
	if len(off.Accounts) != 1 || off.Accounts[0].State != "disabled" || off.Accounts[0].Reason != "turn_on" {
		t.Errorf("a turned-off account in accounts.list = %+v, want state disabled and the reason code turn_on, not its health's text", off.Accounts)
	}
	if _, err := c.setConfigAccountOff("a", cred.Switch{}, nil); err != nil {
		t.Fatal(err)
	}
	if got := mustHost[protocol.HostAccounts](t, c, echoFakeID, protocol.HostAccountsList, protocol.AccountsQuery{Provider: "other/provider"}); len(got.Accounts) != 0 {
		t.Errorf("accounts of another provider: %+v", got.Accounts)
	}

	if got := mustHost[protocol.QuotaReadings](t, c, echoFakeID, protocol.HostQuotaGet, nil); got.Readings == nil || len(got.Readings) != 0 {
		t.Fatalf("readings before core read any = %#v, want an empty list: quota.get must not read", got.Readings)
	}
	if rec := manageCall(t, c.Management(), http.MethodGet, "/accounts/a/quota", ""); rec.Code != http.StatusOK {
		t.Fatalf("GET quota: %d %s", rec.Code, rec.Body)
	}
	got := mustHost[protocol.QuotaReadings](t, c, echoFakeID, protocol.HostQuotaGet, protocol.AccountRef{Account: "a"})
	if len(got.Readings) != 1 {
		t.Fatalf("readings = %+v", got.Readings)
	}
	rd := got.Readings[0]
	if rd.Account != "a" || rd.Provider != echoFakeID || rd.PublicID != shown.PublicID || rd.FetchedAt.IsZero() || rd.Quota == nil || rd.Quota.Plan != "fake" ||
		len(rd.Quota.Limits) != 1 || *rd.Quota.Limits[0].UsedPercent != 42 {
		t.Fatalf("reading = %+v", rd)
	}
	_, e = hostCall[protocol.QuotaReadings](t, c, echoFakeID, protocol.HostQuotaGet, protocol.AccountRef{Account: "nope"})
	wantCode(t, e, llm.CodeNotFound, "nope")
}

func TestHostUsageQueryPagesTheUsageRecord(t *testing.T) {
	r := startRulesCore(t)
	c := r.core
	r.chat()
	r.chat()
	rec := manageCall(t, c.Management(), http.MethodGet, "/usage/events", "")
	var stored management.UsageEventsReply
	if err := json.Unmarshal(rec.Body.Bytes(), &stored); err != nil || len(stored.Events) != 2 {
		t.Fatalf("GET /usage/events: %v %s", err, rec.Body)
	}
	page := mustHost[protocol.UsagePage](t, c, echoFakeID, protocol.HostUsageQuery, protocol.UsageQuery{Model: "m", Limit: 1})
	if len(page.Events) != 1 || !page.More || page.Next != stored.Events[0].Seq {
		t.Fatalf("first page = %+v", page)
	}
	withoutName := stored.Events[0]
	withoutName.AccountName = ""
	wantJSON, _ := json.Marshal(withoutName)
	gotJSON, _ := json.Marshal(page.Events[0])
	if string(gotJSON) != string(wantJSON) {
		t.Fatalf("record %s\nGET shows %s", gotJSON, wantJSON)
	}
	page = mustHost[protocol.UsagePage](t, c, echoFakeID, protocol.HostUsageQuery, protocol.UsageQuery{After: page.Next})
	if len(page.Events) != 1 || page.More || page.Events[0].Seq != stored.Events[1].Seq {
		t.Fatalf("second page = %+v", page)
	}
	failed := true
	if page := mustHost[protocol.UsagePage](t, c, echoFakeID, protocol.HostUsageQuery, protocol.UsageQuery{Failed: &failed}); len(page.Events) != 0 {
		t.Errorf("failed records: %+v", page.Events)
	}
	_, e := hostCall[protocol.UsagePage](t, c, echoFakeID, protocol.HostUsageQuery, protocol.UsageQuery{Limit: protocol.MaxUsageLimit + 1})
	wantCode(t, e, llm.CodeInvalidRequest, "limit")
	_, e = hostCall[protocol.UsagePage](t, c, echoFakeID, protocol.HostUsageQuery, protocol.UsageQuery{Until: "yesterday"})
	wantCode(t, e, llm.CodeInvalidRequest, "until")

	off := startEchoCore(t, func(doc map[string]any) { doc["usage"] = map[string]any{"enabled": false} })
	_, e = hostCall[protocol.UsagePage](t, off.core, echoFakeID, protocol.HostUsageQuery, nil)
	wantCode(t, e, llm.CodeUnavailable, "usage statistics are off")
}

func TestUsageDetailsRequireMinor77(t *testing.T) {
	path, _ := hostCoreConfig(t)
	c := startHostCore(t, path)
	now := time.Now().UTC()
	records := []usage.Event{
		{Timestamp: now, Endpoint: "/v1/chat/completions", Model: "m", ChainStep: 2, ChainModel: "reserve", ReplyNote: usage.ReplyEmpty, CostUSD: new(0.05), CostEstimated: true},
		{Timestamp: now, Endpoint: "/v1/chat/completions", Model: "m", Failed: true, Status: 429, PinnedAccount: "acc_12345678"},
	}
	for i := range records {
		records[i].Seq = c.usage.Add(records[i])
	}
	c.usage.Add(usage.Event{Timestamp: now, Endpoint: "/v1/chat/completions", Model: "m"})
	for _, mode := range []string{"listen-76", "listen-current"} {
		t.Run(mode, func(t *testing.T) {
			dir := programPackageWith(t, map[string]any{"id": "coretest/" + mode, "title": "Usage reader", "permissions": []string{protocol.PermUsageRead},
				"contributes": map[string]any{"events": []string{protocol.EventRequestFinished}}})
			if err := os.WriteFile(filepath.Join(dir, "calls.json"), []byte(`[{"type":"host","id":"h-1","method":"usage.query","params":{"limit":2}}]`), 0o600); err != nil {
				t.Fatal(err)
			}
			ext, err := host.Start(filepath.Join(dir, host.ManifestFile), host.Options{Host: c.calls})
			if err != nil {
				t.Fatal(err)
			}
			defer ext.Stop()
			for _, record := range records {
				c.requestFinished(record)
			}
			var events []json.RawMessage
			var page struct {
				Events []json.RawMessage
				Next   uint64
				More   bool
			}
			for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(5 * time.Millisecond) {
				events = events[:0]
				for _, f := range testenv.ListenerFrames(t, dir) {
					switch {
					case f.Event != nil && f.Event.Type == protocol.EventRequestFinished:
						events = append(events, f.Event.Data)
					case f.Type == protocol.TypeHostResult:
						if err := json.Unmarshal(f.Result, &page); err != nil || len(page.Events) != 2 || page.Next != records[1].Seq || !page.More {
							t.Fatalf("usage.query = %+v, %v", f, err)
						}
					}
				}
				if len(events) == 2 && len(page.Events) == 2 {
					break
				}
				if time.Now().After(deadline) {
					t.Fatalf("got %d request.finished events and %d usage.query records, want 2 each", len(events), len(page.Events))
				}
			}
			for i, record := range records {
				var want map[string]json.RawMessage
				b, _ := json.Marshal(record)
				if err := json.Unmarshal(b, &want); err != nil {
					t.Fatal(err)
				}
				if mode == "listen-76" {
					for _, key := range []string{"chain_model", "reply_note", "pinned_account", "cost_estimated"} {
						delete(want, key)
					}
				}
				for path, data := range map[string]json.RawMessage{"request.finished": events[i], "usage.query": page.Events[i]} {
					var got map[string]json.RawMessage
					if err := json.Unmarshal(data, &got); err != nil || !reflect.DeepEqual(got, want) {
						t.Errorf("%s: got %s, want %s", path, data, want)
					}
				}
			}
		})
	}
}

func TestUsageRecordCarriesEveryFieldOfTheUsageEvent(t *testing.T) {
	n, cost := int64(3), 0.5
	retry := time.Date(2026, 12, 1, 11, 0, 0, 0, time.UTC)
	e := usage.Event{LinkGeneration: 7, HomeKey: &usage.Key{ID: "h", Label: "home"}, SpendID: "internal", ServiceTier: "priority", CostReason: "tool", PaidExtra: true, Seq: 1, ID: "t", Timestamp: time.Date(2026, 12, 1, 9, 30, 0, 0, time.UTC), Endpoint: "/v1/messages", Stream: true, Model: "m",
		UpstreamModel: "u", ServedModel: "s", Provider: "p/x", Account: "a", AccountName: "Jane", ChainStep: 2, ChainModel: "reserve", ReplyNote: usage.ReplyEmpty, Why: "first", PinnedAccount: "acc_12345678", Attempts: 2,
		Tried: []llm.Tried{{Account: "a", Result: "ok"}}, LeftOut: []llm.LeftOut{{Account: "b"}}, KeyID: "k", Label: "l", Package: "acme/x", Device: "d", DeviceName: "laptop",
		ClientIP: "127.0.0.1", Failed: true, Status: 429, ErrorCode: "rate_limit", Error: "slow down", RetryAt: &retry, LatencyMS: 9, TTFTMS: &n, AccountKind: "oauth",
		CostUSD: &cost, CostMissing: usage.MissingPrice, CostSource: usage.SourceUpstream, CostEstimated: true, Reported: &cost, PublicID: "acc_1", Price: &usage.AppliedPrice{Model: "m", Source: usage.SourceModelsDev,
			Rates: usage.Rates{Input: 1, Output: 2, CacheRead: &cost, CacheWrite: &cost, Reasoning: &cost}, Above: 200000, Multiplier: 2, ToolsUSD: .01, MediaUSD: .02},
		Tokens: usage.Tokens{Input: &n, Output: &n, Reasoning: &n, Cached: &n, CacheWrite: &n, Total: &n}}
	v := reflect.ValueOf(e)
	for i := range v.NumField() {
		if f := v.Type().Field(i); f.IsExported() && v.Field(i).IsZero() {
			t.Fatalf("the test's usage.Event leaves %s empty: set it so the comparison covers it", f.Name)
		}
	}
	withoutName := e
	withoutName.AccountName = ""
	withoutName.DeviceName = ""
	withoutName.Error = ""
	want, _ := json.Marshal(withoutName)
	got, _ := json.Marshal(usageRecord(e))
	if string(got) != string(want) {
		t.Fatalf("usage record %s\nusage event  %s", got, want)
	}
	var eventKeys, recordKeys map[string]any
	_ = json.Unmarshal(want, &eventKeys)
	_ = json.Unmarshal(got, &recordKeys)
	if len(eventKeys) != reflect.TypeFor[protocol.UsageRecord]().NumField() {
		t.Fatalf("usage.Event has %d JSON keys and protocol.UsageRecord %d fields", len(eventKeys), reflect.TypeFor[protocol.UsageRecord]().NumField())
	}
}

func TestHostNotifyKeepsTheLastHundredAndPublishesEach(t *testing.T) {
	path, _ := hostCoreConfig(t)
	c := startHostCore(t, path)
	installProgram(t, c.Core, programPackage(t))
	clock := time.Now()
	c.calls.limits.now = func() time.Time { return clock }
	sub := c.Events().Subscribe([]string{management.EventNotification}, "")
	defer sub.Close()

	got := mustHost[protocol.Notified](t, c.Core, statePackage, protocol.HostNotify, protocol.Notify{Title: "Running low", Body: "alpha-1 has 15% left.\nIt resets at 10:00.", Tone: protocol.ToneWarn})
	note, ev := awaitEvent[management.Notification](t, sub, management.EventNotification)
	want := management.Notification{ID: "n-1", Package: statePackage, PackageTitle: "Core test state", Title: "Running low", Body: "alpha-1 has 15% left.\nIt resets at 10:00.", Tone: protocol.ToneWarn, At: note.At}
	if got.ID != "n-1" || note != want || note.At.IsZero() || note.At.Location() != time.UTC {
		t.Fatalf("notify = %+v, event %+v, want %+v", got, note, want)
	}
	if !strings.Contains(string(ev.Data), `"package_title":"Core test state"`) {
		t.Errorf("event data %s", ev.Data)
	}
	if got := mustHost[protocol.Notified](t, c.Core, statePackage, protocol.HostNotify, protocol.Notify{Title: "plain"}); got.ID != "n-2" {
		t.Errorf("second id %q", got.ID)
	}
	if second, _ := awaitEvent[management.Notification](t, sub, management.EventNotification); second.Tone != protocol.ToneInfo {
		t.Errorf("a notification with no tone has %q, want info", second.Tone)
	}

	for _, bad := range []struct {
		n            protocol.Notify
		code, saying string
	}{
		{protocol.Notify{Title: ""}, llm.CodeInvalidRequest, "title"},
		{protocol.Notify{Title: "   "}, llm.CodeInvalidRequest, "title"},
		{protocol.Notify{Title: "two\nlines"}, llm.CodeInvalidRequest, "title must be one line"},
		{protocol.Notify{Title: strings.Repeat("é", protocol.MaxNotifyTitle+1)}, llm.CodeInvalidRequest, "120"},
		{protocol.Notify{Title: "t", Body: strings.Repeat("é", protocol.MaxNotifyBody+1)}, llm.CodeInvalidRequest, "body"},
		{protocol.Notify{Title: "t", Tone: "loud"}, llm.CodeInvalidRequest, "tone"},
		{protocol.Notify{Title: "t", Account: "nope"}, llm.CodeNotFound, "nope"},
	} {
		_, e := hostCall[protocol.Notified](t, c.Core, statePackage, protocol.HostNotify, bad.n)
		wantCode(t, e, bad.code, bad.saying)
	}
	if n := mustHost[protocol.Notified](t, c.Core, statePackage, protocol.HostNotify, protocol.Notify{Title: strings.Repeat("é", protocol.MaxNotifyTitle), Body: strings.Repeat("é", protocol.MaxNotifyBody)}); n.ID != "n-3" {
		t.Errorf("a title and body at their limits got %q; refused calls must not use an id", n.ID)
	}
	for range 100 {
		clock = clock.Add(time.Minute)
		mustHost[protocol.Notified](t, c.Core, statePackage, protocol.HostNotify, protocol.Notify{Title: "again"})
	}
	kept := c.Notifications()
	if len(kept) != 100 || kept[0].ID != "n-103" || kept[99].ID != "n-4" {
		t.Fatalf("kept %d, newest %s, oldest %s; want the last 100, newest first", len(kept), kept[0].ID, kept[len(kept)-1].ID)
	}
	rec := manageCall(t, c.Management(), http.MethodGet, "/notifications", "")
	var reply management.NotificationsReply
	if err := json.Unmarshal(rec.Body.Bytes(), &reply); err != nil || rec.Code != http.StatusOK || !reflect.DeepEqual(reply.Notifications, kept) {
		t.Fatalf("GET /notifications: %d %v, %d notifications", rec.Code, err, len(reply.Notifications))
	}
}

func TestHostRateLimitsArePerPackageAndMethod(t *testing.T) {
	r := startRulesCore(t)
	c := r.core
	clock := time.Now()
	c.calls.limits.now = func() time.Time { return clock }
	for i := range 10 {
		if _, e := hostCall[protocol.Notified](t, c, echoFakeID, protocol.HostNotify, protocol.Notify{Title: "n"}); e != nil {
			t.Fatalf("notify %d of the burst: %+v", i+1, e)
		}
	}
	_, e := hostCall[protocol.Notified](t, c, echoFakeID, protocol.HostNotify, protocol.Notify{Title: "n"})
	wantCode(t, e, llm.CodeRateLimit, "10 times a minute")
	if e == nil || e.RetryAfterMS != 6000 {
		t.Fatalf("retry_after_ms of the 11th notify = %+v, want 6000", e)
	}
	if _, e := hostCall[protocol.Notified](t, c, "acme/other", protocol.HostNotify, protocol.Notify{Title: "n"}); e != nil {
		t.Errorf("another package was limited by this one's calls: %+v", e)
	}
	if _, e := hostCall[struct{}](t, c, echoFakeID, protocol.HostEventsEmit, protocol.Emit{Event: "x"}); e != nil {
		t.Errorf("another method was limited by notify's calls: %+v", e)
	}
	_, e = hostCall[protocol.Notified](t, c, echoFakeID, protocol.HostNotify, protocol.Notify{Title: ""})
	wantCode(t, e, llm.CodeRateLimit, "notify")
	for range 20 {
		_, e := hostCall[protocol.QuotaReadings](t, c, echoFakeID, protocol.HostQuotaGet, protocol.AccountRef{Account: "nope"})
		wantCode(t, e, llm.CodeNotFound, "nope")
	}
	_, e = hostCall[protocol.QuotaReadings](t, c, echoFakeID, protocol.HostQuotaGet, protocol.AccountRef{Account: "nope"})
	wantCode(t, e, llm.CodeRateLimit, "quota.get")
	clock = clock.Add(5999 * time.Millisecond)
	_, e = hostCall[protocol.Notified](t, c, echoFakeID, protocol.HostNotify, protocol.Notify{Title: "n"})
	wantCode(t, e, llm.CodeRateLimit, "notify")
	clock = clock.Add(time.Millisecond)
	if _, e := hostCall[protocol.Notified](t, c, echoFakeID, protocol.HostNotify, protocol.Notify{Title: "n"}); e != nil {
		t.Errorf("notify once the bucket refilled: %+v", e)
	}
}

func TestAListenersFeedOutlivesAManagementKeyChange(t *testing.T) {
	c := startEventsCore(t)
	feed := c.calls.Listen("acme/alerts", protocol.Minor, []string{management.EventCoreStarted})
	defer feed.Close()
	stream := c.Events().Subscribe(nil, "")
	defer stream.Close()
	b, err := os.ReadFile(c.opts.ConfigPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(c.opts.ConfigPath, withManagementKey(t, b, "mgmt-key-2"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := c.Reload("test"); err != nil {
		t.Fatal(err)
	}
	for range stream.Events() {
	}
	select {
	case ev, ok := <-feed.Events():
		if !ok || ev.Type != management.EventCoreStarted {
			t.Fatalf("the listener got %+v (open %v), want the reload's core.started", ev, ok)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the listener got no event after the management key changed")
	}
}

func generateCall(model, account string) protocol.GenerateCall {
	return protocol.GenerateCall{Account: account, Request: llm.Request{Model: model,
		Items: []llm.Item{{Type: llm.ItemMessage, Role: "user", Content: []llm.Part{{Type: llm.PartText, Text: "hi"}}}}}}
}

func TestHostGenerateRoutesLikeAClientAndRecordsThePackage(t *testing.T) {
	r := startRulesCore(t)
	c := r.core
	sub := c.Events().Subscribe([]string{management.EventRequestFinished}, "")
	defer sub.Close()
	got := mustHost[protocol.Generated](t, c, statePackage, protocol.HostGenerate, generateCall("m", ""))
	if got.Account != "a" || got.Provider != echoFakeID || got.Model != "m" || got.Text != "your key is "+repliedKey+" ok" || got.Finish != llm.FinishStop {
		t.Fatalf("generated %+v", got)
	}
	finished, _ := awaitEvent[usage.Event](t, sub, management.EventRequestFinished)
	if finished.Package != statePackage || finished.Endpoint != PackageEndpoint || finished.Account != "a" || finished.Provider != echoFakeID ||
		finished.Model != "m" || finished.Failed || finished.Status != http.StatusOK || finished.Seq == 0 || finished.Attempts != 1 {
		t.Fatalf("request.finished = %+v", finished)
	}
	if local := c.usage.Events(usage.Filter{}, 0, 1).Events; len(local) != 1 || local[0].LinkGeneration != c.LinkGeneration() {
		t.Error("the generated request did not record its link")
	}
	page := mustHost[protocol.UsagePage](t, c, echoFakeID, protocol.HostUsageQuery, nil)
	if len(page.Events) != 1 || page.Events[0].Package != statePackage || page.Events[0].Seq != finished.Seq {
		t.Fatalf("usage records %+v", page.Events)
	}

	_, e := hostCall[protocol.Generated](t, c, statePackage, protocol.HostGenerate, generateCall("limited", "a"))
	wantCode(t, e, llm.CodeRateLimit, "slow down")
	if failed, _ := awaitEvent[usage.Event](t, sub, management.EventRequestFinished); !failed.Failed || failed.ErrorCode != llm.CodeRateLimit || failed.Package != statePackage {
		t.Errorf("request.finished for the failed call = %+v", failed)
	}
	_, e = hostCall[protocol.Generated](t, c, statePackage, protocol.HostGenerate, generateCall("m", "nope"))
	wantCode(t, e, llm.CodeNotFound, "nope")
	_, e = hostCall[protocol.Generated](t, c, statePackage, protocol.HostGenerate, generateCall("", ""))
	wantCode(t, e, llm.CodeInvalidRequest, "request.model")
	_, e = hostCall[protocol.Generated](t, c, statePackage, protocol.HostGenerate, `{"request": {"model": "m", "items": "hi"}}`)
	wantCode(t, e, llm.CodeInvalidRequest, "request.items must be a list")
}

func TestHostRoutingResetLiftsCooldownsOnly(t *testing.T) {
	r := startRulesCore(t)
	c := r.core
	if code := r.chatModel("limited"); code != http.StatusTooManyRequests {
		t.Fatalf("status %d", code)
	}
	if h := r.account("a").Health.State; h != "cooling" {
		t.Fatalf("health %s, want cooling", h)
	}
	got := mustHost[protocol.RoutingReset](t, c, echoFakeID, protocol.HostRoutingReset, protocol.AccountRef{Account: "a"})
	if got.Cleared < 1 || r.account("a").Health.State != "ok" {
		t.Fatalf("reset = %+v, health %s", got, r.account("a").Health.State)
	}
	if again := mustHost[protocol.RoutingReset](t, c, echoFakeID, protocol.HostRoutingReset, protocol.AccountRef{Account: "a"}); again.Cleared != 0 {
		t.Errorf("a second reset cleared %d", again.Cleared)
	}
	_, e := hostCall[protocol.RoutingReset](t, c, echoFakeID, protocol.HostRoutingReset, protocol.AccountRef{Account: "nope"})
	wantCode(t, e, llm.CodeNotFound, "nope")
	_, e = hostCall[protocol.RoutingReset](t, c, echoFakeID, protocol.HostRoutingReset, nil)
	wantCode(t, e, llm.CodeInvalidRequest, "account")
}

func TestHostEmitPublishesThePackagesOwnEvent(t *testing.T) {
	r := startRulesCore(t)
	c := r.core
	typ := protocol.ExtEvent(echoFakeID, "ran_low")
	sub := c.Events().Subscribe([]string{typ}, "")
	defer sub.Close()
	mustHost[struct{}](t, c, echoFakeID, protocol.HostEventsEmit, `{"event": "ran_low", "data": {"account": "a", "left": 15}}`)
	data, _ := awaitEvent[map[string]any](t, sub, typ)
	if data["account"] != "a" || data["left"] != float64(15) {
		t.Fatalf("event data %v", data)
	}
	_, e := hostCall[struct{}](t, c, echoFakeID, protocol.HostEventsEmit, protocol.Emit{Event: "Ran.Low"})
	wantCode(t, e, llm.CodeInvalidRequest, "event must be")
	_, e = hostCall[struct{}](t, c, echoFakeID, protocol.HostEventsEmit, protocol.Emit{Event: "big", Data: json.RawMessage(`"` + strings.Repeat("x", protocol.MaxEmitData) + `"`)})
	wantCode(t, e, protocol.CodeTooLarge, "data")
	_, e = hostCall[struct{}](t, c, echoFakeID, "files.read", nil)
	wantCode(t, e, llm.CodeUnsupported, "files.read")
}

func TestHostStateServesAProgramStartingBeforeItsRevisionIsPublished(t *testing.T) {
	path, _ := hostCoreConfig(t)
	c := startHostCore(t, path)
	mustHost[struct{}](t, c.Core, statePackage, protocol.HostStatePut, protocol.StatePut{Key: "seen", Value: json.RawMessage(`true`)})
	if got := mustHost[protocol.StateValue](t, c.Core, statePackage, protocol.HostStateGet, protocol.StateKey{Key: "seen"}); !got.Found {
		t.Fatal("a package whose program starts before core publishes it lost its state put")
	}
}

func TestHostNotifyFromAProgramStartingNamesItsPackage(t *testing.T) {
	path, _ := hostCoreConfig(t)
	c := startHostCore(t, path)
	sub := c.Events().Subscribe([]string{management.EventNotification}, "")
	defer sub.Close()
	installProgram(t, c.Core, programPackageWith(t, map[string]any{"id": notifierPackage, "title": "Core test notifier", "permissions": []string{protocol.PermNotify, protocol.PermQuotaRead, protocol.PermAccountsRead},
		"contributes": map[string]any{"events": []string{protocol.EventQuotaUpdated}}}))
	note, _ := awaitEvent[management.Notification](t, sub, management.EventNotification)
	if note.Package != notifierPackage || note.PackageTitle != "Core test notifier" || note.Title != "Started" || note.Body != "0 accounts" {
		t.Fatalf("notification sent while the program starts = %+v, want it to name Core test notifier", note)
	}
}

func TestHostCallsFromAListenerStartingWithCoreWaitForItsFirstRevision(t *testing.T) {
	path, _ := hostCoreConfig(t)
	c := startHostCore(t, path)
	installProgram(t, c.Core, programPackageWith(t, map[string]any{"id": notifierPackage, "title": "Core test notifier",
		"permissions": []string{protocol.PermNotify, protocol.PermQuotaRead, protocol.PermAccountsRead},
		"contributes": map[string]any{"events": []string{protocol.EventQuotaUpdated}}}))
	c.stop()

	c = startHostCore(t, path)
	deadline := time.Now().Add(10 * time.Second)
	for {
		notes := c.calls.notes.newestFirst()
		if len(notes) == 1 && notes[0].Title == "Started" && notes[0].Body == "0 accounts" {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("notifications after a restart = %+v, want the listener's Started", notes)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestAPackageHearsAccountEventsWithoutAccountNames(t *testing.T) {
	r := startRulesCore(t)
	all := r.core.Events().Subscribe([]string{management.EventRequestFinished}, "")
	defer all.Close()
	feed := r.core.calls.Listen("acme/x", protocol.Minor, []string{management.EventRequestFinished})
	defer feed.Close()
	r.chat()
	_, shown := awaitEvent[usage.Event](t, all, management.EventRequestFinished)
	if !strings.Contains(string(shown.Data), `"account_name":"a"`) {
		t.Fatalf("the management stream's event has no account_name: %s", shown.Data)
	}
	select {
	case ev := <-feed.Events():
		if ev.Type != management.EventRequestFinished || strings.Contains(string(ev.Data), "account_name") || !strings.Contains(string(ev.Data), `"account":"a"`) {
			t.Fatalf("a package heard %s %s", ev.Type, ev.Data)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the package heard no request.finished")
	}

	for _, ev := range []protocol.Event{
		{Type: management.EventAccountChanged, Data: json.RawMessage(`{"id":"a","name":"jane@example.com","label":"Work","reason":"jane@example.com is over its limit"}`)},
		{Type: management.EventQuotaUpdated, Data: json.RawMessage(`{"account":"a","name":"jane@example.com"}`)},
	} {
		if got := eventForProgram(ev, protocol.Minor); strings.Contains(string(got.Data), "jane@example.com") || !strings.Contains(string(got.Data), `"a"`) {
			t.Errorf("%s reached a package as %s", ev.Type, got.Data)
		}
	}
	dev := eventForProgram(protocol.Event{Type: management.EventRequestFinished, Data: json.RawMessage(`{"device":"d","device_name":"Jane's laptop"}`)}, protocol.Minor)
	if strings.Contains(string(dev.Data), "device_name") || !strings.Contains(string(dev.Data), `"device":"d"`) {
		t.Errorf("a device's name reached a package as %s, want the device's ID without its name", dev.Data)
	}
	if got := eventForProgram(protocol.Event{Type: management.EventQuotaUpdated, Data: json.RawMessage(`not json`)}, protocol.Minor); got.Data != nil {
		t.Errorf("unreadable data reached a package as %s", got.Data)
	}
}

func TestAPackageNeverReadsTheMessageAFailedRequestGotFromItsProvider(t *testing.T) {
	retry := time.Date(2026, 12, 17, 18, 0, 0, 0, time.UTC)
	ev := eventForProgram(protocol.Event{Type: management.EventRequestFinished, Data: json.RawMessage(`{"failed":true,"error":"input_value='my plan'","retry_at":"2026-12-17T18:00:00Z"}`)}, protocol.Minor)
	if strings.Contains(string(ev.Data), "my plan") || !strings.Contains(string(ev.Data), `"retry_at"`) {
		t.Errorf("request.finished reached a package as %s, want retry_at without the error", ev.Data)
	}
	rec, err := json.Marshal(usageRecord(usage.Event{Failed: true, Error: "input_value='my plan'", RetryAt: &retry}))
	if err != nil || strings.Contains(string(rec), "my plan") || !strings.Contains(string(rec), `"retry_at":"2026-12-17T18:00:00Z"`) {
		t.Errorf("usage.query's record = %s (%v), want retry_at without the error", rec, err)
	}
}

func TestHostQuotaRefreshReadsTheProviderNowAndRecordsTheReading(t *testing.T) {
	r := startRulesCore(t)
	c := r.core
	sub := c.Events().Subscribe([]string{management.EventQuotaUpdated}, "")
	defer sub.Close()
	before := time.Now().UTC()
	got := mustHost[protocol.QuotaReading](t, c, echoFakeID, protocol.HostQuotaRefresh, protocol.AccountRef{Account: "a"})
	shown := r.account("a")
	if got.Account != "a" || got.PublicID != shown.PublicID || got.Provider != echoFakeID || got.FetchedAt.Before(before) || got.Quota == nil ||
		got.Quota.Plan != "fake" || len(got.Quota.Limits) != 1 || got.Quota.Limits[0].ID != "five_hour" || *got.Quota.Limits[0].UsedPercent != 42 {
		t.Fatalf("quota.refresh = %+v", got)
	}
	updated, _ := awaitEvent[management.QuotaUpdated](t, sub, management.EventQuotaUpdated)
	if updated.Account != "a" || !updated.FetchedAt.Equal(got.FetchedAt) {
		t.Errorf("quota.updated = %+v, want the reading of a at %v", updated, got.FetchedAt)
	}
	held := mustHost[protocol.QuotaReadings](t, c, echoFakeID, protocol.HostQuotaGet, protocol.AccountRef{Account: "a"})
	if len(held.Readings) != 1 || !held.Readings[0].FetchedAt.Equal(got.FetchedAt) {
		t.Errorf("quota.get after quota.refresh = %+v, want the refreshed reading", held.Readings)
	}

	_, e := hostCall[protocol.QuotaReading](t, c, echoFakeID, protocol.HostQuotaRefresh, protocol.AccountRef{Account: "nope"})
	wantCode(t, e, llm.CodeNotFound, "nope")
	_, e = hostCall[protocol.QuotaReading](t, c, echoFakeID, protocol.HostQuotaRefresh, nil)
	wantCode(t, e, llm.CodeInvalidRequest, "account is missing")
}

func TestHostQuotaRefreshAndAccountsModelsHaveTheirOwnRateLimits(t *testing.T) {
	r := startRulesCore(t)
	c := r.core
	clock := time.Now()
	c.calls.limits.now = func() time.Time { return clock }
	for _, l := range []struct {
		method, rate string
		burst        int
		retryAfterMS int64
	}{
		{protocol.HostQuotaRefresh, "60 times a minute, in bursts of 10", 10, 1000},
		{protocol.HostAccountsModels, "600 times a minute, in bursts of 20", 20, 100},
	} {
		for i := range l.burst {
			_, e := hostCall[json.RawMessage](t, c, echoFakeID, l.method, protocol.AccountRef{Account: "nope"})
			if e == nil || e.Code != llm.CodeNotFound {
				t.Fatalf("%s %d of the burst: %+v, want not_found", l.method, i+1, e)
			}
		}
		_, e := hostCall[json.RawMessage](t, c, echoFakeID, l.method, protocol.AccountRef{Account: "a"})
		wantCode(t, e, llm.CodeRateLimit, l.method+" "+l.rate)
		if e == nil || e.RetryAfterMS != l.retryAfterMS {
			t.Errorf("retry_after_ms of the %s call past the burst = %+v, want %d", l.method, e, l.retryAfterMS)
		}
		if _, e := hostCall[json.RawMessage](t, c, "acme/other", l.method, protocol.AccountRef{Account: "nope"}); e == nil || e.Code != llm.CodeNotFound {
			t.Errorf("another package's %s: %+v, want not_found, not limited by this one's calls", l.method, e)
		}
	}
}

func TestHostQuotaRefreshOfAProviderWithoutQuotaIsUnsupported(t *testing.T) {
	r := startEchoCore(t, func(doc map[string]any) {
		manifest := doc["extension"].(map[string]any)["manifest"].(string)
		if err := os.WriteFile(filepath.Join(filepath.Dir(manifest), noQuotaFile), nil, 0o644); err != nil {
			t.Fatal(err)
		}
	})
	_, e := hostCall[protocol.QuotaReading](t, r.core, echoFakeID, protocol.HostQuotaRefresh, protocol.AccountRef{Account: "a"})
	wantCode(t, e, llm.CodeUnsupported, echoFakeID)
}

func TestHostAccountsModelsListsAnAccountsModelsAsTheManagementAPIDoes(t *testing.T) {
	r := startRulesCore(t)
	c := r.core
	raw, e := c.calls.Call(context.Background(), echoFakeID, protocol.Minor, protocol.HostAccountsModels, json.RawMessage(`{"account":"a"}`))
	if e != nil {
		t.Fatal(e)
	}
	if strings.Contains(string(raw), "sk-fake-0123456789") {
		t.Fatalf("accounts.models holds the credential: %s", raw)
	}
	if want := `{"models":[{"id":"m","names":["m"]},{"id":"limited","names":["limited"]}]}`; string(raw) != want {
		t.Fatalf("accounts.models = %s, want %s", raw, want)
	}
	rec := manageCall(t, c.Management(), http.MethodGet, "/accounts/a/models", "")
	var shown management.AccountModelsReply
	if err := json.Unmarshal(rec.Body.Bytes(), &shown); err != nil || rec.Code != http.StatusOK {
		t.Fatalf("GET /accounts/a/models: %d %s", rec.Code, rec.Body)
	}
	var got protocol.AccountModels
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Models) != len(shown.Models) {
		t.Fatalf("accounts.models %+v, the management API %+v", got.Models, shown.Models)
	}
	for i, m := range shown.Models {
		if !reflect.DeepEqual(got.Models[i], protocol.AccountModel{Model: m.Model, Names: m.Names, Excluded: m.Excluded}) {
			t.Errorf("model %d: accounts.models %+v, the management API %+v", i, got.Models[i], m)
		}
	}

	_, e = hostCall[protocol.AccountModels](t, c, echoFakeID, protocol.HostAccountsModels, protocol.AccountRef{Account: "nope"})
	wantCode(t, e, llm.CodeNotFound, "nope")
	_, e = hostCall[protocol.AccountModels](t, c, echoFakeID, protocol.HostAccountsModels, nil)
	wantCode(t, e, llm.CodeInvalidRequest, "account is missing")
}

func nativeLines(t *testing.T, r *rulesCore) []llm.Native {
	t.Helper()
	return loggedLines[llm.Native](t, r, nativesLog)
}

func TestHostGenerateTakesARequestWithOnlyANativeBody(t *testing.T) {
	r := startRulesCore(t)
	c := r.core
	body := `{"model":"m","max_tokens":16,"messages":[{"role":"user","content":"native hello"}]}`
	call := protocol.GenerateCall{Request: llm.Request{Native: &llm.Native{Format: llm.FormatAnthropicMessages, Body: json.RawMessage(body),
		Headers: map[string]string{"Anthropic-Beta": "warm-1", "x-api-key": "sk-from-a-package", "authorization": "Bearer x"}}}}
	got := mustHost[protocol.Generated](t, c, statePackage, protocol.HostGenerate, call)
	if got.Account != "a" || got.Model != "m" || got.Text != "your key is "+repliedKey+" ok" {
		t.Fatalf("generated %+v", got)
	}
	natives := nativeLines(t, r)
	if len(natives) != 1 || string(natives[0].Body) != body || natives[0].Format != llm.FormatAnthropicMessages || natives[0].Headers["anthropic-beta"] != "warm-1" || len(natives[0].Headers) != 1 {
		t.Fatalf("the provider got native %+v, want the body as sent, byte for byte, with its headers", natives)
	}
	if items := r.upstreamRequests(); len(items) != 1 || !strings.Contains(items[0], "native hello") {
		t.Fatalf("the provider got items %q, want the body's message parsed", items)
	}

	call.Request.Model = "m"
	call.Request.Native.Body = json.RawMessage(`{"model":"unserved","max_tokens":16,"messages":[{"role":"user","content":"native hello"}]}`)
	if got := mustHost[protocol.Generated](t, c, statePackage, protocol.HostGenerate, call); got.Model != "m" {
		t.Fatalf("generated %+v, want request.model m to win over the body's", got)
	}
	if natives := nativeLines(t, r); len(natives) != 2 || string(natives[1].Body) != `{"model":"m","max_tokens":16,"messages":[{"role":"user","content":"native hello"}]}` {
		t.Fatalf("the provider got native %+v, want the body with request.model as its model", natives)
	}

	for _, tc := range []struct {
		name     string
		native   llm.Native
		model    string
		mentions string
	}{
		{"a body that does not parse", llm.Native{Format: llm.FormatAnthropicMessages, Body: json.RawMessage(`{"messages":[]}`)}, "", "request.native.body: model is required"},
		{"a format core does not parse", llm.Native{Format: llm.FormatOpenAIResponsesCompact, Body: json.RawMessage(`{"model":"m","input":"hi"}`)}, "", "request.native.format must be"},
		{"a Gemini body without request.model", llm.Native{Format: llm.FormatGeminiGenerate, Body: json.RawMessage(`{"contents":[{"role":"user","parts":[{"text":"hi"}]}]}`)}, "", "request.model is missing"},
		{"a chat body with no messages", llm.Native{Format: llm.FormatOpenAIChat, Body: json.RawMessage(`{"model":"m","messages":[]}`)}, "", "request.native.body: messages must not be empty"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, e := hostCall[protocol.Generated](t, c, "coretest/"+strings.ReplaceAll(tc.name, " ", "-"), protocol.HostGenerate, protocol.GenerateCall{Request: llm.Request{Model: tc.model, Native: &tc.native}})
			wantCode(t, e, llm.CodeInvalidRequest, tc.mentions)
		})
	}
}

func TestHostGenerateWithItemsCarriesOnlyTheNativeHeadersAClientsRequestMay(t *testing.T) {
	r := startRulesCore(t)
	body := `{"model":"m","max_tokens":16,"messages":[{"role":"user","content":"hello"}]}`
	call := protocol.GenerateCall{Request: llm.Request{Model: "m", Items: []llm.Item{{Type: llm.ItemTypeMessage, Role: llm.RoleUser, Content: []llm.Part{{Type: llm.PartText, Text: "hello"}}}},
		Native: &llm.Native{Format: llm.FormatAnthropicMessages, Body: json.RawMessage(body), Headers: map[string]string{
			"authorization": "Bearer x", "x-api-key": "sk-from-a-package", "anthropic-beta": "warm-1\r\nx-injected: 1", "anthropic-version": "2023-06-01"}}}}
	mustHost[protocol.Generated](t, r.core, statePackage, protocol.HostGenerate, call)
	natives := nativeLines(t, r)
	if len(natives) != 1 || !maps.Equal(natives[0].Headers, map[string]string{"anthropic-version": "2023-06-01"}) {
		t.Fatalf("the provider got native %+v, want only anthropic-version of its headers", natives)
	}
}

func TestAllowedNativeHeaders(t *testing.T) {
	cases := []struct {
		name  string
		given map[string]string
		want  map[string]string
	}{
		{"credentials", map[string]string{"authorization": "Bearer x", "X-Api-Key": "k", "anthropic-beta": "b"}, map[string]string{"anthropic-beta": "b"}},
		{"a tab", map[string]string{"anthropic-beta": "a\tb"}, map[string]string{"anthropic-beta": "a\tb"}},
		{"CR", map[string]string{"anthropic-beta": "a\rb"}, nil},
		{"LF", map[string]string{"anthropic-beta": "a\nb"}, nil},
		{"NUL", map[string]string{"anthropic-beta": "a\x00b"}, nil},
		{"unit separator", map[string]string{"anthropic-beta": "a\x1fb"}, nil},
		{"DEL", map[string]string{"anthropic-beta": "a\x7fb"}, nil},
		{"two spellings", map[string]string{"anthropic-beta": "lower", "Anthropic-Beta": "upper", "ANTHROPIC-BETA": "caps"}, map[string]string{"anthropic-beta": "caps"}},
		{"a name that only folds to an allowed one", map[string]string{"x-ſtainless-os": "linux"}, map[string]string{"x-stainless-os": "linux"}},
		{"two spellings, the first with a control character", map[string]string{"ANTHROPIC-BETA": "caps\n", "anthropic-beta": "lower"}, map[string]string{"anthropic-beta": "lower"}},
	}
	for _, c := range cases {
		for range 20 {
			if got := allowedNativeHeaders(llm.FormatAnthropicMessages, c.given); !maps.Equal(got, c.want) {
				t.Fatalf("%s: allowedNativeHeaders(%q) = %q, want %q", c.name, c.given, got, c.want)
			}
		}
	}
	if got := allowedNativeHeaders(llm.FormatOpenAIChat, map[string]string{"user-agent": "x", "x-app": "cli"}); !maps.Equal(got, map[string]string{"user-agent": "x"}) {
		t.Errorf("openai.chat kept headers %q, want only user-agent", got)
	}
	if got := allowedNativeHeaders(llm.FormatGeminiGenerate, map[string]string{"user-agent": "x"}); got != nil {
		t.Errorf("gemini.generate_content kept headers %q, want none", got)
	}
}

func loggedLines[T any](t *testing.T, r *rulesCore, name string) []T {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(r.dir, name))
	if err != nil {
		t.Fatal(err)
	}
	var out []T
	for line := range strings.Lines(string(b)) {
		var v T
		if err := json.Unmarshal([]byte(line), &v); err != nil {
			t.Fatalf("%s: %v", line, err)
		}
		out = append(out, v)
	}
	return out
}

func TestHostGenerateParsesANativeBodyAsTheClientRouteDoes(t *testing.T) {
	cases := []struct {
		name, path, format, body, model string
		want                            modelOptions
		item                            string
	}{
		{"a chat model with a thinking suffix", "/v1/chat/completions", llm.FormatOpenAIChat, `{"model":"m(high)","messages":[{"role":"user","content":"think hard"}]}`, "",
			modelOptions{Model: "m", Options: llm.Options{ThinkingSuffix: "high", ReasoningEffort: "high"}}, "think hard"},
		{"a messages model with a thinking suffix", "/v1/messages", llm.FormatAnthropicMessages, `{"model":"m(low)","max_tokens":16,"messages":[{"role":"user","content":"think less"}]}`, "",
			modelOptions{Model: "m", Options: llm.Options{ThinkingSuffix: "low", ReasoningEffort: "low", MaxOutputTokens: new(16)}}, "think less"},
		{"a Gemini model with a thinking suffix", "/v1beta/models/m(medium):generateContent", llm.FormatGeminiGenerate, `{"contents":[{"role":"user","parts":[{"text":"think gemini"}]}]}`, "m(medium)",
			modelOptions{Model: "m", Options: llm.Options{ThinkingSuffix: "medium", ReasoningEffort: "medium"}}, "think gemini"},
		{"a completions body", "/v1/completions", llm.FormatOpenAIChat, `{"model":"m","prompt":"say hi","max_tokens":5}`, "",
			modelOptions{Model: "m", Options: llm.Options{MaxOutputTokens: new(5)}}, "say hi"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := startRulesCore(t)
			req := httptest.NewRequest(http.MethodPost, c.path, strings.NewReader(c.body))
			req.Header.Set("Authorization", "Bearer fake-client-key-1")
			req.Header.Set("Content-Type", "application/json")
			rec := httptest.NewRecorder()
			r.handler.ServeHTTP(rec, req)
			if rec.Code != http.StatusOK {
				t.Fatalf("POST %s: %d %s", c.path, rec.Code, rec.Body)
			}
			got := mustHost[protocol.Generated](t, r.core, statePackage, protocol.HostGenerate, protocol.GenerateCall{Request: llm.Request{Model: c.model, Native: &llm.Native{Format: c.format, Body: json.RawMessage(c.body)}}})
			if got.Model != c.want.Model {
				t.Errorf("generate was served by model %q, want %q", got.Model, c.want.Model)
			}
			options := loggedLines[modelOptions](t, r, optionsLog)
			natives := nativeLines(t, r)
			items := r.upstreamRequests()
			if len(options) != 2 || len(natives) != 2 || len(items) != 2 {
				t.Fatalf("the provider got %d, %d and %d calls, want 2", len(options), len(natives), len(items))
			}
			if !reflect.DeepEqual(options[1], options[0]) || !reflect.DeepEqual(options[1], c.want) {
				t.Errorf("generate's model and options %+v, the client's %+v, want %+v", options[1], options[0], c.want)
			}
			if string(natives[1].Body) != string(natives[0].Body) || natives[1].Format != natives[0].Format {
				t.Errorf("generate's native body %s %s, the client's %s %s", natives[1].Format, natives[1].Body, natives[0].Format, natives[0].Body)
			}
			if items[1] != items[0] || !strings.Contains(items[1], c.item) {
				t.Errorf("generate's items %s, the client's %s, want them to hold %q", items[1], items[0], c.item)
			}
		})
	}
}

func TestHostGenerateRecordsTimeToFirstTokenAccountKindAndWhyThereIsNoCost(t *testing.T) {
	r := startRulesCore(t)
	sub := r.core.Events().Subscribe([]string{management.EventRequestFinished}, "")
	defer sub.Close()
	mustHost[protocol.Generated](t, r.core, statePackage, protocol.HostGenerate, generateCall("m", ""))
	finished, _ := awaitEvent[usage.Event](t, sub, management.EventRequestFinished)
	if finished.TTFTMS == nil || *finished.TTFTMS < 0 || *finished.TTFTMS > finished.LatencyMS {
		t.Errorf("time to first token %v, latency %d ms", finished.TTFTMS, finished.LatencyMS)
	}
	if finished.AccountKind != protocol.CredentialAPIKey {
		t.Errorf("account kind %q, want %q", finished.AccountKind, protocol.CredentialAPIKey)
	}
	if finished.CostUSD != nil || finished.Price != nil || finished.CostMissing != usage.MissingTokens {
		t.Errorf("cost %v, price %+v, missing %q, want none and %q: the reply reported no tokens", finished.CostUSD, finished.Price, finished.CostMissing, usage.MissingTokens)
	}
}

func TestHostGenerateThatFailsBeforeAnyOutputRecordsNoTimeToFirstToken(t *testing.T) {
	r := startRulesCore(t)
	sub := r.core.Events().Subscribe([]string{management.EventRequestFinished}, "")
	defer sub.Close()
	hostCall[protocol.Generated](t, r.core, statePackage, protocol.HostGenerate, generateCall("limited", "a"))
	failed, _ := awaitEvent[usage.Event](t, sub, management.EventRequestFinished)
	if !failed.Failed || failed.TTFTMS != nil || failed.AccountKind != protocol.CredentialAPIKey || failed.CostMissing != usage.MissingTokens {
		t.Errorf("event %+v", failed)
	}
}

func TestClientRequestRecordsTimeToFirstTokenAndAccountKind(t *testing.T) {
	r := startRulesCore(t)
	sub := r.core.Events().Subscribe([]string{management.EventRequestFinished}, "")
	defer sub.Close()
	r.chat()
	finished, _ := awaitEvent[usage.Event](t, sub, management.EventRequestFinished)
	if finished.TTFTMS == nil || *finished.TTFTMS > finished.LatencyMS || finished.AccountKind != protocol.CredentialAPIKey || finished.CostMissing != usage.MissingTokens {
		t.Errorf("event %+v", finished)
	}
}

func TestHostGenerateRecordsAPausedProviderAsItsOwnCode(t *testing.T) {
	g := &generation{}
	paused := &llm.Error{Code: llm.CodeUnavailable, Status: 503, ProviderCode: route.ProviderPaused}
	if got := g.record(time.Now(), protocol.Generated{}, paused).ErrorCode; got != route.ProviderPaused {
		t.Errorf("error_code = %q, want %q", got, route.ProviderPaused)
	}
}

func TestHostGenerateRecordsAFailureWithItsErrorAndWhenToRetry(t *testing.T) {
	g := &generation{}
	before := time.Now().UTC()
	limited := &llm.Error{Code: llm.CodeRateLimit, Status: 429, Message: "slow down\nBearer sk-abcdefghijklmnopqrstuvwxyz0123456789", RetryAfterMS: 30000}
	got := g.record(time.Now(), protocol.Generated{}, limited)
	if got.Error == "" || strings.ContainsAny(got.Error, "\n") || strings.Contains(got.Error, "sk-abcdefghijklmnopqrstuvwxyz0123456789") || !strings.HasPrefix(got.Error, "slow down") {
		t.Errorf("error = %q, want one line without the secret", got.Error)
	}
	if got.RetryAt == nil || got.RetryAt.Before(before.Add(30*time.Second)) || got.RetryAt.After(before.Add(40*time.Second)) {
		t.Errorf("retry_at = %v, want about 30 seconds on", got.RetryAt)
	}
	bad := g.record(time.Now(), protocol.Generated{}, &llm.Error{Code: llm.CodeUpstream, Status: 500, Message: "boom"})
	if bad.Error != "boom" || bad.RetryAt != nil {
		t.Errorf("a 500: error %q, retry_at %v, want boom and none", bad.Error, bad.RetryAt)
	}
}
