package link

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/management"
)

func fastStatus(n *Node) {
	n.mu.Lock()
	n.statusEvery = 20 * time.Millisecond
	n.mu.Unlock()
}

func TestTheHomeShowsTheAccountsAndPackagesADeviceReports(t *testing.T) {
	t.Parallel()
	p := newPair(t)
	fastStatus(p.node)
	p.node.SetToolStatus([]management.SetupClient{
		{ID: "codex", Name: "Codex", State: "configured", Config: "private", KeyID: "private"},
		{ID: "claude-code", Name: "Claude Code", State: "not-configured"},
	})
	report := p.node.AccountReporter()
	report([]management.DeviceAccount{
		{ID: "b", Name: "Work\x07", Extension: "pluxy/codex", Source: "login", State: "cooling", Reason: "rate limited"},
		{ID: "a", Name: "Lent", Extension: "pluxy/claude", Source: "home", State: "ok"},
		{ID: "", Name: "no id", State: "ok"},
	})
	p.node.SetPackageStatus([]management.DevicePackage{
		{ID: "pluxy/codex", Version: "1.2.0", State: "running"},
		{ID: "not a package", Version: "1", State: "running"},
	})
	p.approve(t, p.link(t).Match)
	status := func() *management.DeviceStatus { return list(t, p.home).Devices[0].Status }
	eventually(t, "the home shows what the device reported, sorted, without the entries it cannot take", func() bool {
		s := status()
		return s != nil && len(s.Tools) == 1 && s.Tools[0] == (management.DeviceTool{ID: "codex", Name: "Codex", State: "configured"}) && len(s.Accounts) == 2 && s.Accounts[0].ID == "a" && s.Accounts[1].Name == "Work" &&
			s.Accounts[1].Reason == "rate limited" && len(s.Packages) == 1 && s.Packages[0].Version == "1.2.0"
	})
	if s := status(); s.ReportedAt.IsZero() || s.MoreAccounts != 0 || s.MorePackages != 0 {
		t.Errorf("status %+v, want a report time and nothing left out", s)
	}

	report = p.node.AccountReporter()
	report([]management.DeviceAccount{{ID: "a", Name: "Lent", Extension: "pluxy/claude", Source: "home", State: "broken"}})
	eventually(t, "the home shows the change", func() bool {
		s := status()
		return len(s.Accounts) == 1 && s.Accounts[0].State == "broken"
	})

	p.node.Stop()
	eventually(t, "the device is offline", func() bool { return !list(t, p.home).Devices[0].Online })
	if s := status(); s == nil || len(s.Accounts) != 1 {
		t.Errorf("an offline device's status %+v, want the last one it reported", s)
	}
	if _, err := p.home.Remove(nodeID); err != nil {
		t.Fatal(err)
	}
	p.home.mu.Lock()
	_, kept := p.home.statuses[nodeID]
	p.home.mu.Unlock()
	if kept {
		t.Error("the home keeps the status of a device it removed")
	}
}

func TestTheDeviceStatusFitsOneMessage(t *testing.T) {
	t.Parallel()
	var accounts []management.DeviceAccount
	for i := range 1000 {
		long := strings.Repeat("é", 500)
		accounts = append(accounts, management.DeviceAccount{ID: fmt.Sprintf("acct-%04d", 999-i), Name: long, Label: long, Extension: long, Source: "login", State: "ok", Reason: long})
	}
	m := boundStatus(accounts, []management.DevicePackage{{ID: "pluxy/codex", State: "running"}}, nil, "incompatible", "0123456789abcdef")
	b, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	if m.RoutingState != "incompatible" || m.RoutingReceipt != "0123456789abcdef" {
		t.Errorf("large report lost its routing result: %q, %q", m.RoutingState, m.RoutingReceipt)
	}
	if len(b) > maxStatusBytes {
		t.Errorf("the status is %d bytes, want at most %d", len(b), maxStatusBytes)
	}
	if len(m.Accounts) == 0 || len(m.Accounts)+m.MoreAccounts != 1000 || m.Accounts[0].ID != "acct-0000" || len(m.Packages) != 1 {
		t.Errorf("%d accounts from acct-0000 (first %q) and %d left out, %d packages; want them all counted, in order, with the package",
			len(m.Accounts), m.Accounts[0].ID, m.MoreAccounts, len(m.Packages))
	}
	if r := []rune(m.Accounts[0].Name); len(r) != maxStatusField {
		t.Errorf("a name of %d characters, want it cut to %d", len(r), maxStatusField)
	}
}

func TestTheHomeBoundsTheStatusADeviceSends(t *testing.T) {
	p := newPair(t)
	p.approve(t, p.link(t).Match)
	eventually(t, "the device's own first report is in", func() bool { return list(t, p.home).Devices[0].Status != nil })
	var accounts []management.DeviceAccount
	for i := range 500 {
		accounts = append(accounts, management.DeviceAccount{ID: fmt.Sprintf("acct-%03d", i), Name: "x", State: "ok"})
	}
	p.home.takeStatus(p.home.connOf(nodeID), nodeID, statusMessage{Accounts: accounts, MoreAccounts: -7, MorePackages: -1})
	s := list(t, p.home).Devices[0].Status
	if s == nil || len(s.Accounts) != maxStatusAccounts || s.MoreAccounts != 500-maxStatusAccounts || s.MorePackages != 0 {
		t.Fatalf("status %d accounts, %d more, %d more packages; want %d, %d, 0", len(s.Accounts), s.MoreAccounts, s.MorePackages, maxStatusAccounts, 500-maxStatusAccounts)
	}
	p.home.takeStatus(nil, "unknown-device", statusMessage{Accounts: accounts[:1]})
	p.home.mu.Lock()
	_, kept := p.home.statuses["unknown-device"]
	p.home.mu.Unlock()
	if kept {
		t.Error("the home keeps a status for a device it does not know")
	}
}

func TestTheHomeDistinguishesReportsOnASameSecondReconnect(t *testing.T) {
	t.Parallel()
	p := newPair(t)
	now := time.Now()
	p.home.now = func() time.Time { return now }
	ctx := t.Context()
	token := approvedToken(t, p)
	connect := func() *homeConn {
		t.Helper()
		readHelloAck(t, ctx, connectWith(t, ctx, p, token))
		return p.home.connOf(nodeID)
	}
	report := func(c *homeConn, fields string) {
		t.Helper()
		body := `{"type":"status","accounts":[{"id":"a","state":"ok"}]` + fields + `}`
		if err := p.home.fromDevice(c, nodeID)[msgStatus](ctx, json.RawMessage(body)); err != nil {
			t.Fatal(err)
		}
	}
	check := func(current bool, state string) {
		t.Helper()
		d := list(t, p.home).Devices[0]
		s := d.Status
		if s == nil || s.Current == nil || *s.Current != current || s.RoutingState != state || len(s.Accounts) != 1 {
			t.Fatalf("status %+v, want current=%t and routing %q with accounts retained", s, current, state)
		}
		if d.Online && !s.ReportedAt.Equal(*d.Since) {
			t.Fatal("the connection start and report must have the same timestamp")
		}
	}
	old := connect()
	report(old, `,"routing_state":"failed"`)
	check(true, "failed")
	c := connect()
	check(false, "")
	report(old, `,"routing_state":"applied"`)
	check(false, "")
	report(c, "")
	check(true, "")
	report(c, `,"routing_state":"applied"`)
	check(true, "applied")
	report(c, `,"routing_state":"failed: private detail"`)
	check(true, "")
	report(c, `,"routing_state":"rejected"`)
	p.home.disconnected(nodeID, c)
	check(false, "")
	c = connect()
	report(c, `,"routing_state":"applied"`)
	check(true, "applied")
	req, err := p.home.ask(askBody{CoreID: nodeID, Name: "again"}, "127.0.0.1")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.home.Approve(req.ID); err != nil {
		t.Fatal(err)
	}
	report(c, `,"routing_state":"failed"`)
	if s := list(t, p.home).Devices[0].Status; s != nil {
		t.Fatalf("a late report from the previous link reached the new one: %+v", s)
	}
}
