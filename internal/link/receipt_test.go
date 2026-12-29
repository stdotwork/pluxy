package link

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket/wsjson"
)

func TestTheHomeWaitsForEachRoutingChange(t *testing.T) {
	t.Parallel()
	p := newPair(t)
	fastStatus(p.node)
	var received atomic.Uint64
	var config string
	p.node.OnSettings(func(s HomeSettings, rev RoutingRevision) bool {
		if config == string(s.Config) {
			return false
		}
		config = string(s.Config)
		received.Store(uint64(rev))
		return !s.Empty()
	})
	next := func(after RoutingRevision) RoutingRevision {
		t.Helper()
		eventually(t, "routing delivered", func() bool { return received.Load() > uint64(after) })
		return RoutingRevision(received.Load())
	}
	check := func(state string) {
		t.Helper()
		eventually(t, "the home sees the latest routing "+state, func() bool {
			s := list(t, p.home).Devices[0].Status
			return s != nil && s.Current != nil && *s.Current && s.RoutingCurrent != nil && *s.RoutingCurrent && s.RoutingState == state
		})
	}
	first := HomeSettings{Config: json.RawMessage(`{"routing":{"strategy":"fill-first"}}`)}
	second := HomeSettings{Config: json.RawMessage(`{"routing":{"strategy":"round-robin"}}`)}
	p.home.ShareSettings(first)
	p.approve(t, p.link(t).Match)
	rev := next(0)
	p.node.RoutingResult(rev, true)
	check("applied")
	p.home.ShareSettings(first)
	if s := list(t, p.home).Devices[0].Status; s.RoutingCurrent == nil || !*s.RoutingCurrent {
		t.Fatal("publishing identical settings invalidated the result")
	}

	p.home.ShareSettings(second)
	rev = next(rev)
	p.node.RoutingResult(rev, true)
	check("applied")
	at := p.node.Status().RoutingSync.LastAppliedAt
	second.Packages = []HomePackage{{ID: "pluxy/codex", Enabled: true}}
	p.home.ShareSettings(second)
	check("applied")
	if len(p.node.HomeSettings().Packages) != 1 || !p.node.Status().RoutingSync.LastAppliedAt.Equal(*at) {
		t.Fatal("the package change needs a fresh report without another routing application")
	}

	p.home.ShareSettings(first)
	old := next(rev)
	p.home.ShareSettings(second)
	rev = next(old)
	p.node.RoutingResult(old, true)
	check("applying")
	p.node.RoutingResult(rev, false)
	check("failed")
	p.node.RoutingResult(rev, true)
	check("applied")

	p.home.ShareSettings(HomeSettings{Config: json.RawMessage(`[]`)})
	check("rejected")
	p.home.ShareSettings(second)
	check("applied")
	b, err := os.ReadFile(filepath.Join(p.nodeDir, HomeSettingsFile))
	if err != nil || strings.Contains(string(b), "routing_receipt") {
		t.Fatalf("device's saved settings: %s, %v", b, err)
	}
}

func TestRoutingReceiptsBelongToOneDeliveryOnOneConnection(t *testing.T) {
	t.Parallel()
	p := newPair(t)
	token := approvedToken(t, p)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	p.home.ShareSettings(HomeSettings{Config: json.RawMessage(`{"routing":{}}`)})
	ws := connectWith(t, ctx, p, token, "routing_receipt")
	readHelloAck(t, ctx, ws)
	settings := func() string {
		t.Helper()
		var m settingsMessage
		if err := wsjson.Read(ctx, ws, &m); err != nil || m.Type != msgSettings {
			t.Fatalf("want settings, got %+v, %v", m, err)
		}
		return m.RoutingReceipt
	}
	report := func(receipt, state string) {
		t.Helper()
		body, _ := json.Marshal(statusMessage{Type: msgStatus, RoutingState: state, RoutingReceipt: receipt})
		if err := p.home.fromDevice(p.home.connOf(nodeID), nodeID)[msgStatus](ctx, body); err != nil {
			t.Fatal(err)
		}
	}
	check := func(confirmed bool, state string) {
		t.Helper()
		s := list(t, p.home).Devices[0].Status
		if s == nil || s.Current == nil || !*s.Current || s.RoutingCurrent == nil || *s.RoutingCurrent != confirmed || s.RoutingState != state {
			t.Fatalf("status %+v, want routing_current=%t, routing_state=%q", s, confirmed, state)
		}
	}
	report("", "applied")
	check(false, "")
	first := settings()
	report(first, "failed: private detail")
	check(false, "")
	report(first, "applied")
	check(true, "applied")
	if b, err := json.Marshal(list(t, p.home)); err != nil || strings.Contains(string(b), first) {
		t.Fatalf("management returned a routing receipt: %s, %v", b, err)
	}
	p.home.ShareSettings(HomeSettings{Config: json.RawMessage(`{"routing":{"max_attempts":2}}`)})
	check(false, "")
	second := settings()
	report(first, "applied")
	check(false, "")
	report(second, "failed")
	check(true, "failed")
	report(first, "applied")
	check(true, "failed")

	if _, err := p.home.Limit(nodeID, &[]string{"work"}); err != nil {
		t.Fatal(err)
	}
	check(false, "")
	filtered := settings()
	report(filtered, "applied")
	check(true, "applied")
	ws = connectWith(t, ctx, p, token, "routing_receipt")
	readHelloAck(t, ctx, ws)
	report(filtered, "applied")
	check(false, "")
	report(settings(), "incompatible")
	check(true, "incompatible")

	ws = connectWith(t, ctx, p, token)
	readHelloAck(t, ctx, ws)
	if settings() != "" {
		t.Fatal("sent a receipt to an older device")
	}
	report("", "applied")
	if s := list(t, p.home).Devices[0].Status; s.RoutingCurrent != nil || s.RoutingState != "applied" {
		t.Fatalf("older device's unconfirmed report: %+v", s)
	}
}
