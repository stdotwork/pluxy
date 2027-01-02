package core

import (
	"bufio"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/stdotwork/pluxy/internal/cred"
	"github.com/stdotwork/pluxy/internal/link"
	"github.com/stdotwork/pluxy/internal/usage"
	"github.com/stdotwork/pluxy/management"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

const laptopID = "dddddddddddddddddddddddddddddddd"

func startCoreIn(t *testing.T, dir string, state map[string]string, records ...cred.Record) *Core {
	t.Helper()
	cfgPath := filepath.Join(dir, "config.json")
	if err := os.WriteFile(cfgPath, []byte(managementTestConfig), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "state"), 0o700); err != nil {
		t.Fatal(err)
	}
	for name, body := range state {
		if err := os.WriteFile(filepath.Join(dir, "state", name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	seedLeaseStore(t, dir, records...)
	c, err := Start(Options{ConfigPath: cfgPath, SafeMode: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Stop)
	return c
}

func publicIDs(t *testing.T, c *Core) map[string]string {
	t.Helper()
	rec := manageCall(t, c.Management(), http.MethodGet, "/accounts", "")
	var reply management.AccountsReply
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &reply) != nil {
		t.Fatalf("GET /accounts = %d (%s)", rec.Code, rec.Body)
	}
	out := map[string]string{}
	for _, a := range reply.Accounts {
		out[a.ID] = a.PublicID
	}
	return out
}

func TestALentAccountKeepsItsHomesPublicIDOnTheDevice(t *testing.T) {
	const home = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	exp := time.Now().Add(time.Hour).Unix()
	c := startCoreIn(t, t.TempDir(), map[string]string{homeLinkFile: linkJSONFor(home)},
		cred.Record{ID: "local", Extension: "test/ext", State: cred.StateActive, Credential: protocol.Credential{Kind: protocol.CredentialOAuth, AccessToken: "local-tok", ExpiresAt: exp}})

	lent, err := json.Marshal(lentAccount{ID: "work", PublicID: "acc_12345678", Extension: "test/ext",
		Credential: protocol.Credential{Kind: protocol.CredentialOAuth, AccessToken: "lent-tok", ExpiresAt: exp}})
	if err != nil {
		t.Fatal(err)
	}
	c.borrow(home, []json.RawMessage{lent}, nil)
	ids := publicIDs(t, c)
	if ids["work"] != "acc_12345678" {
		t.Fatalf("the lent account's public ID on the device is %q, want the home's acc_12345678", ids["work"])
	}
	if own := ids["local"]; own == "" || own == "acc_12345678" || own != c.state.PublicID("local") {
		t.Fatalf("the device's own account has public ID %q, want its own", own)
	}

	if pending := linkOf(t, c).UsagePending; pending == nil || *pending != 0 {
		t.Fatal("GET /link did not report an empty usage queue")
	}
	event := usage.Event{LinkGeneration: c.node.LinkGeneration(), Timestamp: time.Now().UTC(), Model: "m", Account: "work", PublicID: ids["work"], AccountName: "Work", KeyID: "k1", Label: "laptop tools",
		ClientIP: "192.168.1.7", ChainStep: 2, ChainModel: "reserve", Failed: true, PinnedAccount: ids["work"],
		Tokens: usage.Tokens{Input: new(int64(280)), Output: new(int64(64))}}
	event.Priced(usage.Price{Source: usage.SourceConfig, Rates: usage.Rates{Input: 3, Output: 15}}, true)
	c.usage.Add(event)
	if pending := linkOf(t, c).UsagePending; pending == nil || *pending != 1 {
		t.Fatal("GET /link did not count the record waiting for the offline home")
	}
	f, err := os.Open(filepath.Join(StateDir(c.opts.ConfigPath), link.HomeUsageRecords))
	if err != nil {
		t.Fatalf("the device kept no usage record for its home: %v", err)
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	if !sc.Scan() {
		t.Fatal("the device's usage outbox is empty")
	}
	var line struct {
		Seq    uint64          `json:"seq"`
		Record json.RawMessage `json:"record"`
	}
	if err := json.Unmarshal(sc.Bytes(), &line); err != nil {
		t.Fatal(err)
	}
	var fields map[string]any
	if err := json.Unmarshal(line.Record, &fields); err != nil {
		t.Fatal(err)
	}
	if line.Seq != 1 || fields["pinned_account"] != "acc_12345678" || fields["chain_model"] != "reserve" || fields["account"] != "acc_12345678" || fields["account_name"] != "Work" || fields["label"] != "laptop tools" {
		t.Fatalf("the record for the home is %+v, want seq 1 with the home's public ID, the account's name and the key's label", fields)
	}
	if _, has := fields["price"]; has || fields["cost_source"] != nil || fields["cost_estimated"] != true || fields["cost_usd"] != 0.0018 {
		t.Errorf("expected an estimated cost without device rates, got %+v", fields)
	}
	if _, has := fields["client_ip"]; has {
		t.Errorf("the record for the home carries the client's address: %+v", fields)
	}
	receiver := startCoreIn(t, t.TempDir(), nil)
	if n, err := receiver.takeDeviceUsage(laptopID, "laptop", []json.RawMessage{line.Record}); err != nil || n != 1 {
		t.Fatalf("takeDeviceUsage = %d, %v", n, err)
	}
	events := receiver.usage.Events(usage.Filter{}, 0, 1).Events
	if len(events) != 1 {
		t.Fatalf("home received %d events", len(events))
	}
	got := usageRecord(events[0])
	if got.CostSource != "" || !got.CostEstimated || got.Price != nil || got.CostUSD == nil || *got.CostUSD != 0.0018 {
		t.Errorf("home usage record: %+v", got)
	}
}

func waitUntilLent(t *testing.T, c *Core, public, id string) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for c.lender.lentPublicIDs()[public] != id {
		if time.Now().After(deadline) {
			t.Fatalf("the home never lent account %s to its devices: %+v", id, c.lender.accounts())
		}
		time.Sleep(time.Millisecond)
	}
}

func TestSharedUsageBoundsTheStepModel(t *testing.T) {
	now := time.Now()
	s := sharedUsage{Timestamp: now, Model: "daily", ChainStep: 2, ChainModel: "res\n" + strings.Repeat("界", sharedTextMost)}
	e, err := s.event(now)
	if err != nil || e.ChainModel != "res"+strings.Repeat("界", sharedTextMost-3) {
		t.Fatalf("chain model %q, error %v", e.ChainModel, err)
	}
}

func sharedRecord(t *testing.T, s sharedUsage) json.RawMessage {
	t.Helper()
	b, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestAHomeStoresADevicesUsageUnderOnlyTheAccountsItLends(t *testing.T) {
	devices := `{"devices":[{"id":"` + laptopID + `","name":"laptop","token_sha256":"00","match":"amber-otter-maple","linked_at":"2026-12-09T00:00:00Z"}]}`
	c := startEchoCoreAfter(t, nil, func(configPath string) {
		stateDir := StateDir(configPath)
		if err := os.MkdirAll(stateDir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(stateDir, devicesFile), []byte(devices), 0o600); err != nil {
			t.Fatal(err)
		}
		seedLeaseStore(t, filepath.Dir(configPath),
			cred.Record{ID: "work", Extension: echoFakeID, State: cred.StateActive, Credential: protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: "k"}},
			cred.Record{ID: "home-only", Extension: "test/ext", State: cred.StateActive, Credential: protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: "k2"}})
	}).core
	waitUntilLent(t, c, c.state.PublicID("work"), "work")
	if lent := c.lender.lentPublicIDs(); len(lent) != 1 {
		t.Fatalf("the home lends %v, want only work", lent)
	}
	h := c.Management()
	now := time.Now().UTC()
	homeOnly := c.state.PublicID("home-only")
	n, err := c.takeDeviceUsage(laptopID, "laptop", []json.RawMessage{
		sharedRecord(t, sharedUsage{Timestamp: now, Model: "m", Account: c.state.PublicID("work"), AccountName: "Work", LatencyMS: 5}),
		sharedRecord(t, sharedUsage{Timestamp: now, Model: "m", Account: homeOnly, AccountName: "home's"}),
		sharedRecord(t, sharedUsage{Timestamp: now, Model: "m", Account: "acc_0badbeef", AccountName: "laptop's own"}),
		sharedRecord(t, sharedUsage{Timestamp: now, Model: "m", LatencyMS: -1}),
		json.RawMessage(`[1]`),
	})
	if err != nil || n != 5 {
		t.Fatalf("takeDeviceUsage = %d, %v; want all five records handled", n, err)
	}
	c.usage.Add(usage.Event{Timestamp: now, Model: "m"})

	var events management.UsageEventsReply
	r := manageCall(t, h, http.MethodGet, "/usage/events?device=laptop", "")
	if r.Code != http.StatusOK || json.Unmarshal(r.Body.Bytes(), &events) != nil {
		t.Fatalf("GET /usage/events?device=laptop = %d (%s)", r.Code, r.Body)
	}
	got := map[string]bool{}
	for _, e := range events.Events {
		if e.Device != laptopID || e.DeviceName != "laptop" {
			t.Fatalf("event %+v is not tagged with the device", e)
		}
		got[e.Account] = true
	}
	if len(events.Events) != 3 || !got["work"] || !got[homeOnly] || !got["acc_0badbeef"] {
		t.Fatalf("the device's accounts: %v (%d events), want work, the public ID of home-only as the device sent it, and acc_0badbeef", got, len(events.Events))
	}

	var own management.UsageEventsReply
	r = manageCall(t, h, http.MethodGet, "/usage/events?device="+c.coreID, "")
	if json.Unmarshal(r.Body.Bytes(), &own) != nil || len(own.Events) != 1 || own.Events[0].Device != "" {
		t.Fatalf("this pluxy's own events: %s, want only the one it served", r.Body)
	}

	var sum management.UsageReply
	r = manageCall(t, h, http.MethodGet, "/usage?by=device", "")
	if r.Code != http.StatusOK || json.Unmarshal(r.Body.Bytes(), &sum) != nil {
		t.Fatalf("GET /usage?by=device = %d (%s)", r.Code, r.Body)
	}
	if sum.Requests != 4 || len(sum.Breakdown) != 1 || sum.Breakdown[0].Name != laptopID || sum.Breakdown[0].Label != "laptop" || sum.Breakdown[0].Requests != 3 {
		t.Fatalf("usage by device: %d requests, breakdown %+v; want 4, with laptop's 3", sum.Requests, sum.Breakdown)
	}

	var l management.DevicesReply
	r = manageCall(t, h, http.MethodGet, "/devices", "")
	if r.Code != http.StatusOK || json.Unmarshal(r.Body.Bytes(), &l) != nil || len(l.Devices) != 1 {
		t.Fatalf("GET /devices = %d (%s)", r.Code, r.Body)
	}
	if got := l.Devices[0].Requests; got == nil || got.LastHour != 3 || got.Today != 3 {
		t.Fatalf("the device's requests in GET /devices: %+v, want 3 in the last hour and today", got)
	}
}

func TestADeviceRecordCannotBreakTheHomesUsage(t *testing.T) {
	devices := `{"devices":[{"id":"` + laptopID + `","name":"laptop","token_sha256":"00","match":"amber-otter-maple","linked_at":"2026-12-09T00:00:00Z"}]}`
	c := startCoreIn(t, t.TempDir(), map[string]string{devicesFile: devices})
	h := c.Management()
	now := time.Now().UTC()
	huge, cheap := 1e300, 5.0
	tokens := int64(9e18)
	n, err := c.takeDeviceUsage(laptopID, "laptop", []json.RawMessage{
		sharedRecord(t, sharedUsage{Timestamp: now, Model: "m", CostUSD: &huge}),
		sharedRecord(t, sharedUsage{Timestamp: now, Model: "m", Tokens: usage.Tokens{Input: &tokens}}),
		sharedRecord(t, sharedUsage{Timestamp: now, Model: "m", LatencyMS: 1 << 50}),
		sharedRecord(t, sharedUsage{Timestamp: now, Model: "m", CostUSD: &cheap}),
	})
	if err != nil || n != 4 {
		t.Fatalf("takeDeviceUsage = %d, %v; want all four records handled", n, err)
	}

	var sum management.UsageReply
	r := manageCall(t, h, http.MethodGet, "/usage?by=device", "")
	if r.Code != http.StatusOK || json.Unmarshal(r.Body.Bytes(), &sum) != nil {
		t.Fatalf("GET /usage?by=device after the impossible records = %d (%s)", r.Code, r.Body)
	}
	if sum.Requests != 1 {
		t.Fatalf("the usage has %d requests, want only the one valid record", sum.Requests)
	}
	r = manageCall(t, h, http.MethodGet, "/usage", "")
	if r.Code != http.StatusOK || json.Unmarshal(r.Body.Bytes(), &sum) != nil {
		t.Fatalf("GET /usage after the impossible records = %d (%s)", r.Code, r.Body)
	}
}

func TestTheUsageAPITellsTwoDevicesOnceNamedTheSameApart(t *testing.T) {
	const otherID = "eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee"
	devices := `{"devices":[` +
		`{"id":"` + laptopID + `","name":"laptop","token_sha256":"00","match":"amber-otter-maple","linked_at":"2026-12-09T00:00:00Z"},` +
		`{"id":"` + otherID + `","name":"Laptop","token_sha256":"01","match":"amber-otter-pine","linked_at":"2026-12-09T00:00:00Z"}]}`
	c := startCoreIn(t, t.TempDir(), map[string]string{devicesFile: devices})
	for device, model := range map[string]string{laptopID: "first", otherID: "second"} {
		sent := sharedUsage{Timestamp: time.Now().UTC(), Model: model}
		if _, err := c.takeDeviceUsage(device, "laptop", []json.RawMessage{sharedRecord(t, sent)}); err != nil {
			t.Fatal(err)
		}
	}
	for v, model := range map[string]string{"LAPTOP": "first", "laptop-2": "second", laptopID: "first", otherID: "second"} {
		var events management.UsageEventsReply
		r := manageCall(t, c.Management(), http.MethodGet, "/usage/events?device="+v, "")
		if r.Code != http.StatusOK || json.Unmarshal(r.Body.Bytes(), &events) != nil || len(events.Events) != 1 || events.Events[0].Model != model {
			t.Errorf("device=%s = %d (%s), want only the request of model %s", v, r.Code, r.Body, model)
		}
	}
}

func TestTheUsageNamesTheToolsOfALinkedComputer(t *testing.T) {
	devices := `{"devices":[{"id":"` + laptopID + `","name":"laptop","token_sha256":"00","match":"amber-otter-maple","linked_at":"2026-12-09T00:00:00Z"}]}`
	c := startCoreIn(t, t.TempDir(), map[string]string{devicesFile: devices})
	if _, err := c.takeDeviceUsage(laptopID, "laptop", []json.RawMessage{
		sharedRecord(t, sharedUsage{Timestamp: time.Now().UTC(), Model: "m", KeyID: "made-on-laptop", Label: "Claude Code"}),
	}); err != nil {
		t.Fatal(err)
	}
	var sum management.UsageReply
	r := manageCall(t, c.Management(), http.MethodGet, "/usage?by=key", "")
	if r.Code != http.StatusOK || json.Unmarshal(r.Body.Bytes(), &sum) != nil {
		t.Fatalf("GET /usage?by=key = %d (%s)", r.Code, r.Body)
	}
	if len(sum.Breakdown) != 1 || sum.Breakdown[0].Label != "Claude Code" {
		t.Fatalf("the usage by key is %+v, want the laptop's key named Claude Code", sum.Breakdown)
	}
}

func TestADevicesFailureDetailReachesItsHomeCleaned(t *testing.T) {
	devices := `{"devices":[{"id":"` + laptopID + `","name":"laptop","token_sha256":"00","match":"amber-otter-maple","linked_at":"2026-12-09T00:00:00Z"}]}`
	c := startCoreIn(t, t.TempDir(), map[string]string{devicesFile: devices})
	sub := c.Events().Subscribe([]string{management.EventDevicesChanged}, "")
	defer sub.Close()
	now := time.Now().UTC().Truncate(time.Second)
	retry := now.Add(time.Hour)
	sent := sharedUsage{Timestamp: now, Model: "m", Failed: true, Status: 429, ErrorCode: "rate_limit", PinnedAccount: "acc_12345678",
		Error: "slow down\n" + strings.Repeat("x", 400), RetryAt: &retry}
	if n, err := c.takeDeviceUsage(laptopID, "laptop", []json.RawMessage{sharedRecord(t, sent)}); err != nil || n != 1 {
		t.Fatalf("takeDeviceUsage = %d, %v", n, err)
	}
	change, _ := awaitEvent[map[string]any](t, sub, management.EventDevicesChanged)
	if len(change) != 1 || change["usage"] != true {
		t.Fatalf("devices.changed = %v, want only the usage flag", change)
	}
	var events management.UsageEventsReply
	r := manageCall(t, c.Management(), http.MethodGet, "/usage/events?device="+laptopID, "")
	if r.Code != http.StatusOK || json.Unmarshal(r.Body.Bytes(), &events) != nil || len(events.Events) != 1 {
		t.Fatalf("GET /usage/events = %d (%s)", r.Code, r.Body)
	}
	e := events.Events[0]
	if e.PinnedAccount != sent.PinnedAccount || e.Account != "" || e.Attempts != 0 {
		t.Errorf("home's pinned request: %+v", e)
	}
	if !strings.HasPrefix(e.Error, "slow down x") || strings.Contains(e.Error, "\n") || utf8.RuneCountInString(e.Error) != usage.MaxErrorRunes || e.RetryAt == nil || !e.RetryAt.Equal(retry) {
		t.Errorf("home's event: error %q, retry_at %v", e.Error, e.RetryAt)
	}
}

func TestSharedUsageKeepsOnlyKnownReplyNotes(t *testing.T) {
	now := time.Now()
	for _, tc := range []struct{ note, want string }{
		{"empty", "empty"},
		{"reasoning_only", "reasoning_only"},
		{"private text", ""},
	} {
		s := sharedUsage{Timestamp: now, Model: "chat", Endpoint: "/v1/chat/completions", Status: 200, ReplyNote: tc.note}
		e, err := s.event(now)
		if err != nil || e.ReplyNote != tc.want {
			t.Errorf("reply_note %q became %q, want %q, error %v", tc.note, e.ReplyNote, tc.want, err)
		}
	}
}
