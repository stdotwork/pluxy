package uipiece

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/protocol"
)

func intp(n int) *int { return &n }

func decl(edit func(*Decl)) Decl {
	d := Decl{Slot: SlotHomeCard, ID: "today", Title: "Today", Shape: protocol.ShapeStat}
	if edit != nil {
		edit(&d)
	}
	return d
}

var everything = Package{Runs: true, HasRules: true, HasHooks: true}

func TestCheckTakesEachSource(t *testing.T) {
	decls := []Decl{
		decl(nil),
		decl(func(d *Decl) {
			d.ID, d.Source, d.Counter, d.Label = "matches", SourceCounter, CounterRuleMatches, "keys removed"
		}),
		decl(func(d *Decl) {
			d.ID, d.Slot, d.Shape, d.Source, d.Counter = "timeouts", SlotExtensionDetail, protocol.ShapeChart, SourceCounter, CounterHookTimeouts
		}),
		decl(func(d *Decl) {
			d.ID, d.Slot, d.Shape, d.Source = "quota", SlotAccountDetail, protocol.ShapeMeters, SourceQuotaAccount
		}),
		decl(func(d *Decl) {
			d.ID, d.Slot, d.Shape, d.Source = "pool", SlotUsageChart, protocol.ShapeMeters, SourceQuotaPool
		}),
		decl(func(d *Decl) {
			d.ID, d.Slot, d.Shape, d.Source = "history", SlotAccountDetail, protocol.ShapeChart, SourceQuotaHistory
		}),
		decl(func(d *Decl) { d.ID, d.RefreshSeconds = "slow", intp(MaxRefreshSeconds) }),
		decl(func(d *Decl) { d.ID, d.Slot = "tray-stat", SlotTray }),
	}
	if err := Check(decls, intp(Version), everything); err != nil {
		t.Fatal(err)
	}
}

func TestCheckRefusals(t *testing.T) {
	for name, tc := range map[string]struct {
		decl Decl
		pkg  Package
		want string
	}{
		"bad id":               {decl(func(d *Decl) { d.ID = "Today" }), everything, "id must be 1 to 64"},
		"no title":             {decl(func(d *Decl) { d.Title = "" }), everything, "title must be set"},
		"title too long":       {decl(func(d *Decl) { d.Title = strings.Repeat("t", 81) }), everything, "title is longer than 80"},
		"summary on two lines": {decl(func(d *Decl) { d.Summary = "a\nb" }), everything, "summary must be one line"},
		"refresh too often":    {decl(func(d *Decl) { d.RefreshSeconds = intp(MinRefreshSeconds - 1) }), everything, "refresh_seconds must be from 5 to 86400"},
		"counter on a program": {decl(func(d *Decl) { d.Counter = CounterRuleMatches }), everything, "counter is only read with source \"counter\""},
		"label on a program":   {decl(func(d *Decl) { d.Label = "keys" }), everything, "label is only read with source \"counter\""},
		"label too long": {decl(func(d *Decl) {
			d.Source, d.Counter, d.Label = SourceCounter, CounterRuleMatches, strings.Repeat("l", 81)
		}), everything, "label is longer than 80"},
		"counter as a list":       {decl(func(d *Decl) { d.Source, d.Counter, d.Shape = SourceCounter, CounterRuleMatches, protocol.ShapeList }), everything, "gives a stat (today) or a chart"},
		"unknown counter":         {decl(func(d *Decl) { d.Source, d.Counter = SourceCounter, "requests" }), everything, "counter must be one of"},
		"hook counter, no hooks":  {decl(func(d *Decl) { d.Source, d.Counter = SourceCounter, CounterHookRefusals }), Package{Runs: true}, "counts the package's hooks, and it has none"},
		"quota.pool as a stat":    {decl(func(d *Decl) { d.Source = SourceQuotaPool }), everything, "source \"quota.pool\" gives meters"},
		"quota.account as a stat": {decl(func(d *Decl) { d.Slot, d.Source = SlotAccountDetail, SourceQuotaAccount }), everything, "gives meters in the account.detail slot"},
		"quota.history as meters": {decl(func(d *Decl) { d.Slot, d.Shape, d.Source = SlotAccountDetail, protocol.ShapeMeters, SourceQuotaHistory }), everything, "source \"quota.history\" gives a chart in the account.detail slot"},
		"quota.history elsewhere": {decl(func(d *Decl) { d.Slot, d.Shape, d.Source = SlotHomeCard, protocol.ShapeChart, SourceQuotaHistory }), everything, "source \"quota.history\" gives a chart in the account.detail slot"},
		"tray as meters":          {decl(func(d *Decl) { d.Slot, d.Shape = SlotTray, protocol.ShapeMeters }), everything, "slot \"tray\" only takes \"stat\" pieces"},
		"unknown source":          {decl(func(d *Decl) { d.Source = "usage" }), everything, "source \"usage\" is not a piece source"},
	} {
		t.Run(name, func(t *testing.T) {
			err := Check([]Decl{tc.decl}, nil, tc.pkg)
			if err == nil || !strings.Contains(err.Error(), tc.want) || !strings.Contains(err.Error(), "contributes.pieces[0]") {
				t.Fatalf("Check = %v, want an error about contributes.pieces[0] containing %q", err, tc.want)
			}
		})
	}
}

func TestPiecesVersionWithoutPiecesIsRefused(t *testing.T) {
	if err := Check(nil, intp(Version), everything); err == nil || !strings.Contains(err.Error(), "it has none") {
		t.Fatalf("Check = %v", err)
	}
}

func TestDeclDefaults(t *testing.T) {
	d := decl(nil)
	if d.From() != SourceProgram || d.Refresh() != DefaultRefreshSeconds || d.CounterLabel() != "today" || d.Params() != nil {
		t.Fatalf("defaults: source %q, refresh %d, label %q, params %v", d.From(), d.Refresh(), d.CounterLabel(), d.Params())
	}
	if p := SlotParams(SlotAccountDetail); !slices.Equal(p, []string{"account"}) {
		t.Errorf("account.detail params %v", p)
	}
	if p := SlotParams(SlotRequestDetail); !slices.Equal(p, []string{"request"}) {
		t.Errorf("request.detail params %v", p)
	}
}

func TestDeclRefusesUnknownFields(t *testing.T) {
	var d Decl
	err := json.Unmarshal([]byte(`{"slot":"home.card","id":"a","title":"A","shape":"stat","colour":"red"}`), &d)
	if err == nil || !strings.Contains(err.Error(), "colour") {
		t.Fatalf("Unmarshal = %v, want the unknown field named", err)
	}
}
