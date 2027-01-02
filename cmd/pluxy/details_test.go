package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/management"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

func plainLines(lines []line) string {
	var out []string
	for _, l := range lines {
		out = append(out, strings.TrimRight(l.plain(), " "))
	}
	return strings.Join(out, "\n")
}

func TestUndoTakesBackTheNewestChange(t *testing.T) {
	at := time.Now().Add(-time.Hour)
	entries := []management.ConfigHistoryEntry{
		{ID: 1000000002, Kind: "account", Account: "a1", At: at.Add(2 * time.Minute), By: "panel", Why: "changed disabled", Sections: []string{"disabled"}, Current: true},
		{ID: 1000000001, Kind: "account", Account: "a1", At: at.Add(2 * time.Minute), By: "core", Why: "as it was before the next change"},
		{ID: 3, Kind: "config", At: at.Add(time.Minute), By: "cli", Why: "changed routing.strategy", Sections: []string{"routing"}, Current: true},
		{ID: 2, Kind: "config", At: at, By: "start", Why: "start"},
	}
	now, before := `{"disabled":true,"priority":5}`, `{"priority":5}`
	restored := ""
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := strings.TrimPrefix(r.URL.Path, management.Prefix)
		switch {
		case path == "/config/history":
			_ = json.NewEncoder(w).Encode(management.ConfigHistory{Entries: entries})
		case path == "/accounts":
			_ = json.NewEncoder(w).Encode(management.AccountsReply{Accounts: []management.Account{{ID: "a1", Name: "Work", Extension: "pluxy/claude"}}})
		case r.Method == http.MethodPost:
			restored = path
			_ = json.NewEncoder(w).Encode(management.ConfigRestored{Kind: "account", Account: "a1", Changed: true})
		default:
			_ = json.NewEncoder(w).Encode(management.ConfigHistoryVersion{Content: before, Now: now})
		}
	}))
	defer srv.Close()
	f := &peopleCore{srv: srv}
	if _, errOut, code := f.run("undo"); code != exitUsage || restored != "" || !strings.Contains(errOut, "--yes") {
		t.Errorf("unasked: exit %d, restored %q, %q", code, restored, errOut)
	}
	_, errOut, code := f.run("undo", "--yes")
	if code != exitOK || restored != "/config/history/1000000001/restore" || !strings.Contains(errOut, "Work") || !strings.Contains(errOut, "on or off: off now, on before") || strings.Contains(errOut, "priority") {
		t.Errorf("exit %d, restored %q, %q", code, restored, errOut)
	}
	restored, now = "", before
	if _, errOut, code := f.run("undo", "--yes"); code == exitOK || restored != "" || !strings.Contains(errOut, "not one pluxy can take back") {
		t.Errorf("a change without a difference: exit %d, restored %q, %q", code, restored, errOut)
	}
	if change, before := newestChange(entries[2:]); change == nil || change.ID != 3 || before.ID != 2 {
		t.Errorf("newest of the settings: %v before %v", change, before)
	}
	if change, _ := newestChange(entries[3:]); change != nil {
		t.Errorf("the only revision counts as a change: %v", change)
	}
}

func TestDetailsFitTheTerminalAndUseNames(t *testing.T) {
	now := time.Now()
	o := &overview{at: now}
	o.keep([]management.Account{{ID: "acc_1", Name: "Work", Extension: "pluxy/claude", Health: management.Health{State: "ok"}}})
	device := management.Device{ID: "0123456789abcdef0123456789abcdef", Name: "laptop", Online: true, OS: "darwin", LimitedTo: &[]string{"acc_1"}, MissingProviders: []string{"pluxy/codex"},
		Status: &management.DeviceStatus{Accounts: []management.DeviceAccount{
			{ID: "acc_1", Name: "Work", Extension: "pluxy/claude", Source: "home", State: "needs_login", Reason: "the sign-in expired and the provider wants a new one", QuotaOnly: new(true)},
			{ID: "limits", State: "ok", QuotaOnly: new(true)},
			{ID: "older", State: "ok"},
		},
			Packages: []management.DevicePackage{{ID: "pluxy/grok", State: "failed", Error: "exit status 1"}}}}
	home := &management.LinkHome{Name: "tower", Address: "http://10.0.0.5:7589"}
	views := map[string]struct {
		draw func(width int) []line
		want []string
	}{
		"device": {func(w int) []line { return o.deviceDetail(device, w) }, []string{"laptop", "needs sign-in", "quota only", "health OK", "pluxy device providers laptop", "Grok", "macOS"}},
		"offline": {func(w int) []line {
			return o.linkLines(management.LinkStatus{State: management.LinkLinked, Home: home, Connection: management.ConnectionOffline, LastError: "connection refused"}, w)
		}, []string{"tower", "Connection refused", "pluxy link"}},
		"waiting": {func(w int) []line {
			return o.linkLines(management.LinkStatus{State: management.LinkWaiting, Home: home, Match: "a-b-c"}, w)
		}, []string{"a-b-c", "pluxy device approve a-b-c"}},
		"network": {func(w int) []line {
			return networkLines(management.NetworkStatus{Methods: []management.NetworkMethod{{ID: "local", Label: "Local network", State: management.LocalLoopback, Problem: &management.NetworkProblem{Message: "pluxy listens only on this computer", Fix: "run pluxy settings set listen=0.0.0.0:7589"}}}}, w)
		}, []string{"only this computer", "! pluxy listens only", "listen=0.0.0.0:7589"}},
		"outage": {func(w int) []line {
			return o.outageLines(management.OutagesReply{Outages: []management.Outage{{Provider: "pluxy/claude", Since: now, NextTry: now, FailedRequests: 3, StandIns: []management.StandIn{{Model: "gpt-x", CostsPerUse: true}}}}}, w)
		}, []string{"Claude has been failing", "pluxy outage stand-in pluxy/claude gpt-x", "costs money"}},
		"pins": {func(w int) []line {
			return o.pinLines([]management.SessionPin{{Session: "s1", ID: "acc_1", Expires: now}}, w)
		}, []string{"s1", "Work"}},
		"chain": {func(w int) []line {
			return o.chainLines([]management.Chain{{Name: "review", Steps: []management.ChainStep{
				{Model: "claude-sonnet", Provider: "pluxy/claude", Accounts: []string{"acc_1"}, Kind: "oauth"},
			}}}, w)
		}, []string{"from Claude", "with Work", "subscription only"}},
		"quota": {func(w int) []line {
			return o.quotaLines("acc_1", management.QuotaReply{Quota: &protocol.Quota{Plan: "Max", Resets: []protocol.QuotaReset{{ID: "r1", Label: "Weekly", Usable: true}}}}, w)
		}, []string{"Work", "reports no limits", "pluxy account use-reset work r1"}},
	}
	for name, v := range views {
		for _, width := range []int{40, 90} {
			got := v.draw(width)
			for _, l := range got {
				if l.width() > width {
					t.Errorf("%s at %d: %q is %d wide", name, width, l.plain(), l.width())
				}
			}
			said := strings.Join(strings.Fields(plainLines(got)), " ")
			for _, want := range v.want {
				if !strings.Contains(said, want) && !(width == 40 && strings.Contains(want, " ")) {
					t.Errorf("%s at %d misses %q:\n%s", name, width, want, plainLines(got))
				}
			}
			if name != "device" && strings.Contains(said, "acc_1") {
				t.Errorf("%s shows an ID:\n%s", name, plainLines(got))
			}
		}
	}
}
