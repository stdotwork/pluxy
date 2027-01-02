package core

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/internal/cred"
	"github.com/stdotwork/pluxy/internal/route"
	"github.com/stdotwork/pluxy/management"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

func readGlanceReply(t *testing.T, c *Core) management.GlanceReply {
	t.Helper()
	rec := manageCall(t, c.Management(), http.MethodGet, "/glance", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /glance: %d %s", rec.Code, rec.Body)
	}
	var reply management.GlanceReply
	if err := json.Unmarshal(rec.Body.Bytes(), &reply); err != nil {
		t.Fatal(err)
	}
	return reply
}

func TestGlanceEmptyCore(t *testing.T) {
	c := startEventsCore(t)
	rec := manageCall(t, c.Management(), http.MethodGet, "/glance", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /glance: %d %s", rec.Code, rec.Body)
	}
	if got := strings.TrimSpace(rec.Body.String()); got != `{"needs_you":0,"pools":[]}` {
		t.Fatalf("GET /glance = %s, want {\"needs_you\":0,\"pools\":[]}", got)
	}
}

func TestGlanceNeedsYou(t *testing.T) {
	installed := map[string]bool{"acme/a": true}
	cases := []struct {
		name string
		acct management.Account
		want bool
	}{
		{"ok", management.Account{ID: "ok", Extension: "acme/a", State: cred.StateActive, Health: route.Health{State: management.HealthOK}}, false},
		{"cooling", management.Account{ID: "cool", Extension: "acme/a", State: cred.StateActive, Health: route.Health{State: management.HealthCooling}}, false},
		{"exhausted", management.Account{ID: "exh", Extension: "acme/a", State: cred.StateActive, Health: route.Health{State: management.HealthExhausted}}, false},
		{"no extension", management.Account{ID: "plain", State: cred.StateActive, Health: route.Health{State: management.HealthOK}}, false},
		{"needs_login", management.Account{ID: "nl", Extension: "acme/a", State: cred.StateActive, Health: route.Health{State: management.HealthNeedsLogin}}, true},
		{"banned", management.Account{ID: "ban", Extension: "acme/a", State: cred.StateActive, Health: route.Health{State: management.HealthBanned}}, true},
		{"broken", management.Account{ID: "brk", Health: route.Health{State: management.HealthBroken}}, true},
		{"reauth_required", management.Account{ID: "reauth", Extension: "acme/a", State: cred.StateReauth, Health: route.Health{State: management.HealthOK}}, true},
		{"missing extension", management.Account{ID: "miss", Extension: "acme/missing", State: cred.StateActive, Health: route.Health{State: management.HealthOK}}, true},
		{"quota_only needs login", management.Account{ID: "qnl", Extension: "acme/a", QuotaOnly: true, State: cred.StateActive, Health: route.Health{State: management.HealthNeedsLogin}}, true},
		{"quota_only missing extension", management.Account{ID: "qmiss", Extension: "acme/missing", QuotaOnly: true, State: cred.StateActive, Health: route.Health{State: management.HealthOK}}, true},
		{"disabled needs_login", management.Account{ID: "dnl", Extension: "acme/a", Disabled: true, State: cred.StateActive, Health: route.Health{State: management.HealthNeedsLogin}}, false},
		{"disabled banned", management.Account{ID: "dban", Extension: "acme/a", Disabled: true, State: cred.StateActive, Health: route.Health{State: management.HealthBanned}}, false},
		{"disabled broken", management.Account{ID: "dbrk", Disabled: true, Health: route.Health{State: management.HealthBroken}}, false},
		{"disabled reauth", management.Account{ID: "dreauth", Extension: "acme/a", Disabled: true, State: cred.StateReauth, Health: route.Health{State: management.HealthOK}}, false},
		{"disabled missing extension", management.Account{ID: "dmiss", Extension: "acme/missing", Disabled: true, State: cred.StateActive, Health: route.Health{State: management.HealthOK}}, false},
	}

	var views []management.Account
	wantTotal := 0
	for _, tc := range cases {
		if got := accountNeedsYou(tc.acct, installed); got != tc.want {
			t.Errorf("%s: accountNeedsYou = %v, want %v", tc.name, got, tc.want)
		}
		views = append(views, tc.acct)
		if tc.want {
			wantTotal++
		}
	}

	got := buildGlance(views, installed, func(ext string) string { return ext }, time.Now())
	if got.NeedsYou != wantTotal {
		t.Errorf("buildGlance.NeedsYou = %d, want %d", got.NeedsYou, wantTotal)
	}
	if got.Pools == nil || len(got.Pools) != 0 {
		t.Errorf("buildGlance.Pools = %#v, want empty non-nil slice", got.Pools)
	}
}

func TestGlanceNeedsYouHTTP(t *testing.T) {
	dir := t.TempDir()
	credDir := filepath.Join(dir, "credentials")
	if err := os.MkdirAll(credDir, 0o700); err != nil {
		t.Fatal(err)
	}
	writeRec := func(r cred.Record) {
		t.Helper()
		b, err := json.Marshal(r)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(credDir, r.ID+".json"), b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	now := time.Now().UTC()
	writeRec(cred.Record{Format: cred.RecordFormat, ID: "reauth", Extension: "acme/a", State: cred.StateReauth, Credential: protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: "sk-fake-1"}, CreatedAt: now, UpdatedAt: now})
	writeRec(cred.Record{Format: cred.RecordFormat, ID: "missing-ext", Extension: "acme/b", State: cred.StateActive, Credential: protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: "sk-fake-2"}, CreatedAt: now, UpdatedAt: now})
	writeRec(cred.Record{Format: cred.RecordFormat, ID: "quota-only-reauth", Extension: "acme/a", State: cred.StateReauth, Account: route.Account{QuotaOnly: true}, Credential: protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: "sk-fake-3"}, CreatedAt: now, UpdatedAt: now})
	writeRec(cred.Record{Format: cred.RecordFormat, ID: "held", Extension: "acme/a", State: cred.StateHeld, Credential: protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: "sk-fake-5"}, CreatedAt: now, UpdatedAt: now})
	writeRec(cred.Record{Format: cred.RecordFormat, ID: "disabled-reauth", Extension: "acme/a", State: cred.StateReauth, Disabled: true, Credential: protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: "sk-fake-4"}, CreatedAt: now, UpdatedAt: now})
	if err := os.WriteFile(filepath.Join(credDir, "broken.json"), []byte("{not-json"), 0o600); err != nil {
		t.Fatal(err)
	}

	cfgPath := filepath.Join(dir, "config.json")
	cfg, _ := json.Marshal(map[string]any{
		"listen":         "127.0.0.1:0",
		"client_keys":    []string{"fake-client-key-1"},
		"management_key": "mgmt-key",
		"packages":       map[string]any{"dir": filepath.Join(dir, "packages")},
	})
	if err := os.WriteFile(cfgPath, cfg, 0o600); err != nil {
		t.Fatal(err)
	}
	c, err := Start(Options{ConfigPath: cfgPath})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Stop)

	got := readGlanceReply(t, c)
	if got.NeedsYou != 5 {
		t.Errorf("GET /glance needs_you = %d, want 5 (reauth, held, missing-ext, quota-only-reauth, broken)", got.NeedsYou)
	}
	if got.Pools == nil || len(got.Pools) != 0 {
		t.Errorf("GET /glance pools = %#v, want empty non-nil slice", got.Pools)
	}
}

func TestGlancePools(t *testing.T) {
	now := time.Unix(1770000000, 0).UTC()
	soon := now.Add(time.Hour).Unix()
	later := now.Add(3 * time.Hour).Unix()
	past := now.Add(-time.Hour).Unix()
	num := func(v float64) *float64 { return &v }
	quota := func(limits ...protocol.QuotaLimit) *management.QuotaReply {
		return &management.QuotaReply{FetchedAt: now, Source: "check", Quota: &protocol.Quota{Limits: limits}}
	}

	installed := map[string]bool{
		"acme/alpha":    true,
		"acme/beta":     true,
		"acme/onlymod":  true,
		"acme/same-a":   true,
		"acme/same-b":   true,
		"acme/disabled": true,
	}
	titles := map[string]string{
		"acme/alpha":   "Zeta",
		"acme/beta":    "Alpha",
		"acme/onlymod": "Models only",
		"acme/same-a":  "Same",
		"acme/same-b":  "Same",
	}
	titleOf := func(ext string) string {
		if s := titles[ext]; s != "" {
			return s
		}
		return ext
	}

	views := []management.Account{
		{
			ID: "a1", Extension: "acme/alpha", State: cred.StateActive, Health: route.Health{State: management.HealthOK},
			Quota: quota(
				protocol.QuotaLimit{ID: "five_hour", Label: "5 hours", UsedPercent: num(30), ResetsAt: later},
				protocol.QuotaLimit{ID: "weekly", Label: "Weekly", Used: num(25), Limit: num(100), Unit: "credits", ResetsAt: past},
				protocol.QuotaLimit{ID: "opus", Label: "Opus", UsedPercent: num(99), Models: []string{"claude-opus"}},
				protocol.QuotaLimit{ID: "review", Label: "Code review", UsedPercent: num(90), Feature: true},
				protocol.QuotaLimit{ID: "", Label: "Nameless", UsedPercent: num(50)},
				protocol.QuotaLimit{ID: "unlim", Unlimited: true},
			),
		},
		{
			ID: "a2", Extension: "acme/alpha", State: cred.StateActive, Health: route.Health{State: management.HealthOK},
			Quota: quota(
				protocol.QuotaLimit{ID: "five_hour", Label: "5 hours", UsedPercent: num(50), ResetsAt: soon},
				protocol.QuotaLimit{ID: "daily", UsedPercent: num(0), ResetsAt: soon},
			),
		},
		{
			ID: "a-quota-only", Extension: "acme/alpha", QuotaOnly: true, State: cred.StateActive, Health: route.Health{State: management.HealthOK},
			Quota: quota(protocol.QuotaLimit{ID: "five_hour", Label: "5 hours", UsedPercent: num(100), ResetsAt: soon}),
		},
		{
			ID: "a-disabled", Extension: "acme/alpha", Disabled: true, State: cred.StateActive, Health: route.Health{State: management.HealthOK},
			Quota: quota(protocol.QuotaLimit{ID: "five_hour", Label: "5 hours", UsedPercent: num(100), ResetsAt: soon}),
		},
		{
			ID: "a-banned", Extension: "acme/alpha", State: cred.StateActive, Health: route.Health{State: management.HealthBanned},
			Quota: quota(protocol.QuotaLimit{ID: "five_hour", Label: "5 hours", UsedPercent: num(100), ResetsAt: soon}),
		},
		{
			ID: "a-no-quota", Extension: "acme/alpha", State: cred.StateActive, Health: route.Health{State: management.HealthOK},
		},
		{
			ID: "b1", Extension: "acme/beta", State: cred.StateActive, Health: route.Health{State: management.HealthOK},
			Quota: quota(
				protocol.QuotaLimit{ID: "z_lim", Label: "Z", UsedPercent: num(20)},
				protocol.QuotaLimit{ID: "a_lim", Label: "A", UsedPercent: num(20)},
				protocol.QuotaLimit{ID: "tight", Label: "Tight", UsedPercent: num(85), ResetsAt: soon},
				protocol.QuotaLimit{ID: "extra_usage", Label: "Extra usage", UsedPercent: num(95), Paid: true},
			),
		},
		{
			ID: "m1", Extension: "acme/onlymod", State: cred.StateActive, Health: route.Health{State: management.HealthOK},
			Quota: quota(protocol.QuotaLimit{ID: "opus", Label: "Opus", UsedPercent: num(80), Models: []string{"claude-opus"}}),
		},
		{
			ID: "sb1", Extension: "acme/same-b", State: cred.StateActive, Health: route.Health{State: management.HealthOK},
			Quota: quota(protocol.QuotaLimit{ID: "five_hour", Label: "5 hours", UsedPercent: num(10)}),
		},
		{
			ID: "sa1", Extension: "acme/same-a", State: cred.StateActive, Health: route.Health{State: management.HealthOK},
			Quota: quota(protocol.QuotaLimit{ID: "five_hour", Label: "5 hours", UsedPercent: num(40)}),
		},
		{
			ID: "uninstalled", Extension: "acme/gone", State: cred.StateActive, Health: route.Health{State: management.HealthOK},
			Quota: quota(protocol.QuotaLimit{ID: "five_hour", Label: "5 hours", UsedPercent: num(10)}),
		},
	}

	got := buildGlance(views, installed, titleOf, now)
	want := management.GlanceReply{
		NeedsYou: 2,
		Pools: []management.GlancePool{
			{
				Extension: "acme/beta",
				Title:     "Alpha",
				Accounts:  1,
				Limits: []management.GlanceLimit{
					{ID: "tight", Label: "Tight", LeftPercent: 15, ResetsAt: soon, ReportingAccounts: 1},
					{ID: "a_lim", Label: "A", LeftPercent: 80, ReportingAccounts: 1},
					{ID: "z_lim", Label: "Z", LeftPercent: 80, ReportingAccounts: 1},
				},
			},
			{
				Extension: "acme/same-a",
				Title:     "Same",
				Accounts:  1,
				Limits: []management.GlanceLimit{
					{ID: "five_hour", Label: "5 hours", LeftPercent: 60, ReportingAccounts: 1},
				},
			},
			{
				Extension: "acme/same-b",
				Title:     "Same",
				Accounts:  1,
				Limits: []management.GlanceLimit{
					{ID: "five_hour", Label: "5 hours", LeftPercent: 90, ReportingAccounts: 1},
				},
			},
			{
				Extension: "acme/alpha",
				Title:     "Zeta",
				Accounts:  2,
				Limits: []management.GlanceLimit{
					{ID: "five_hour", Label: "5 hours", LeftPercent: 60, ResetsAt: soon, ReportingAccounts: 2},
					{ID: "weekly", Label: "Weekly", LeftPercent: 75, ReportingAccounts: 1},
					{ID: "daily", Label: "daily", LeftPercent: 100, ReportingAccounts: 1},
				},
			},
		},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("buildGlance =\n%s\nwant\n%s", mustJSON(t, got), mustJSON(t, want))
	}
}

func TestGlanceKeepsTheLastFractionOfPooledQuota(t *testing.T) {
	now := time.Now()
	reset := now.Add(time.Hour).Unix()
	account := func(id string, used float64) management.Account {
		return management.Account{
			ID: id, Extension: "acme/alpha", State: cred.StateActive, Health: route.Health{State: management.HealthOK},
			Quota: &management.QuotaReply{FetchedAt: now, Source: "check", Quota: &protocol.Quota{
				Limits: []protocol.QuotaLimit{{ID: "daily", UsedPercent: &used, ResetsAt: reset}},
			}},
		}
	}
	for _, tc := range []struct {
		used float64
		want int
	}{{100, 0}, {99, 1}, {98, 1}, {90, 3}} {
		views := []management.Account{account("a", 100), account("b", 100), account("c", tc.used)}
		glance := buildGlance(views, map[string]bool{"acme/alpha": true}, func(ext string) string { return ext }, now)
		limit := glance.Pools[0].Limits[0]
		if limit.LeftPercent != tc.want || limit.ResetsAt != reset {
			t.Errorf("last account used %v%%: %+v, want %d%% left, reset %d", tc.used, limit, tc.want, reset)
		}
	}
}

func TestGlancePoolsWithEchoCore(t *testing.T) {
	r := startEchoCore(t, func(doc map[string]any) {
		ext := doc["extension"].(map[string]any)
		ext["accounts"] = append(ext["accounts"].([]any),
			map[string]any{"id": "b", "models": []string{"m"}, "credential": map[string]any{"kind": "api_key", "api_key": "sk-fake-b123456789"}},
			map[string]any{"id": "q", "quota_only": true, "models": []string{"m"}, "credential": map[string]any{"kind": "api_key", "api_key": "sk-fake-q123456789"}},
		)
	})
	num := func(v float64) *float64 { return &v }
	soon := time.Now().Add(time.Hour).Unix()
	later := time.Now().Add(3 * time.Hour).Unix()
	r.core.state.NoteQuota("a", &protocol.Quota{Limits: []protocol.QuotaLimit{
		{ID: "five_hour", Label: "5 hours", UsedPercent: num(30), ResetsAt: later},
		{ID: "model_only", Label: "M", UsedPercent: num(95), Models: []string{"m"}},
	}}, time.Now(), time.Now())
	r.core.state.NoteQuota("b", &protocol.Quota{Limits: []protocol.QuotaLimit{
		{ID: "five_hour", Label: "5 hours", UsedPercent: num(50), ResetsAt: soon},
	}}, time.Now(), time.Now())
	r.core.state.NoteQuota("q", &protocol.Quota{Limits: []protocol.QuotaLimit{
		{ID: "five_hour", Label: "5 hours", UsedPercent: num(100), ResetsAt: soon},
	}}, time.Now(), time.Now())

	got := readGlanceReply(t, r.core)
	want := management.GlanceReply{
		NeedsYou: 0,
		Pools: []management.GlancePool{
			{
				Extension: echoFakeID,
				Title:     "Echo",
				Accounts:  2,
				Limits: []management.GlanceLimit{
					{ID: "five_hour", Label: "5 hours", LeftPercent: 60, ResetsAt: soon, ReportingAccounts: 2},
				},
			},
		},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("GET /glance =\n%s\nwant\n%s", mustJSON(t, got), mustJSON(t, want))
	}
}

func TestPiecesTraySlotReturns200(t *testing.T) {
	c := startEventsCore(t)
	reply := readPiecesReply(t, c, "slot=tray")
	if reply.Slot != "tray" || reply.Pieces == nil || len(reply.Pieces) != 0 {
		t.Fatalf("GET /pieces?slot=tray = %+v, want empty pieces for slot tray", reply)
	}
	if rec := manageCall(t, c.Management(), http.MethodGet, "/pieces?slot=tray&account=a", ""); rec.Code != http.StatusBadRequest || errorCodeOf(t, rec) != "invalid_request" {
		t.Fatalf("GET /pieces?slot=tray&account=a = %d %s, want 400 invalid_request", rec.Code, rec.Body)
	}

	trayManifest := `{"manifest_version": 2, "id": "acme/trayguard", "version": "1.0.0", "title": "Tray guard", "summary": "Counts keys in the tray.",
	"contributes": {"rules": [{"id": "mask", "phase": "request", "match": "sk-planted-[0-9]{10}", "replace": "[removed]", "on_error": "pass"}],
	"pieces": [{"slot": "tray", "id": "removed-today", "title": "Removed", "shape": "stat", "source": "counter", "counter": "rule_matches", "label": "today"}]}}`
	installFolder(t, c, packageFolder(t, trayManifest), false)

	reply = readPiecesReply(t, c, "slot=tray")
	if len(reply.Pieces) != 1 || reply.Pieces[0].ID != "removed-today" || reply.Pieces[0].Shape != protocol.ShapeStat {
		t.Fatalf("GET /pieces?slot=tray after install = %+v, want one stat piece", reply)
	}
}

func TestGlanceModelGroupsPoolByWindow(t *testing.T) {
	now := time.Unix(1770000000, 0).UTC()
	soon := now.Add(time.Hour).Unix()
	num := func(v float64) *float64 { return &v }
	account := func(id string, limits ...protocol.QuotaLimit) management.Account {
		return management.Account{
			ID: id, Extension: "acme/groups", State: cred.StateActive, Health: route.Health{State: management.HealthOK},
			Quota: &management.QuotaReply{FetchedAt: now, Source: "check", Quota: &protocol.Quota{Limits: limits}},
		}
	}
	gemini, claude := []string{"Gemini 3 Pro"}, []string{"Claude Sonnet 4.6"}
	views := []management.Account{
		account("g1",
			protocol.QuotaLimit{ID: "gemini_models_five_hour", Label: "Gemini models 5-hour limit", UsedPercent: num(60), WindowSeconds: 18000, ResetsAt: soon, Models: gemini},
			protocol.QuotaLimit{ID: "gemini_models_weekly", Label: "Gemini models weekly limit", UsedPercent: num(25), WindowSeconds: 604800, Models: gemini},
			protocol.QuotaLimit{ID: "claude_and_gpt_models_five_hour", Label: "Claude and GPT models 5-hour limit", UsedPercent: num(10), WindowSeconds: 18000, Models: claude},
			protocol.QuotaLimit{ID: "claude_and_gpt_models_weekly", Label: "Claude and GPT models weekly limit", UsedPercent: num(70), WindowSeconds: 604800, Models: claude},
			protocol.QuotaLimit{ID: "no_window", Label: "No window", UsedPercent: num(99), Models: claude},
		),
	}
	got := buildGlance(views, map[string]bool{"acme/groups": true}, func(ext string) string { return "Groups" }, now)
	want := []management.GlanceLimit{
		{ID: "window_604800", Label: "Weekly limit", LeftPercent: 30, ReportingAccounts: 1, ModelGroupAccounts: 1},
		{ID: "window_18000", Label: "5-hour limit", LeftPercent: 40, ResetsAt: soon, ReportingAccounts: 1, ModelGroupAccounts: 1},
	}
	if len(got.Pools) != 1 || !reflect.DeepEqual(got.Pools[0].Limits, want) {
		t.Fatalf("glance of an account whose limits all name models = %s, want the tightest group of each window: %s", mustJSON(t, got), mustJSON(t, want))
	}

	views = append(views, account("direct",
		protocol.QuotaLimit{ID: "window_18000", Label: "5-hour limit", UsedPercent: num(20)},
		protocol.QuotaLimit{ID: "window_86400", Label: "Daily limit", UsedPercent: num(10)},
	))
	got = buildGlance(views, map[string]bool{"acme/groups": true}, func(ext string) string { return "Groups" }, now)
	want = []management.GlanceLimit{
		{ID: "window_604800", Label: "Weekly limit", LeftPercent: 30, ReportingAccounts: 1, ModelGroupAccounts: 1},
		{ID: "window_18000", Label: "5-hour limit", LeftPercent: 60, ResetsAt: soon, ReportingAccounts: 2, ModelGroupAccounts: 1},
		{ID: "window_86400", Label: "Daily limit", LeftPercent: 90, ReportingAccounts: 1},
	}
	if len(got.Pools) != 1 || !reflect.DeepEqual(got.Pools[0].Limits, want) {
		t.Fatalf("glance with direct and grouped limits = %s, want %s", mustJSON(t, got), mustJSON(t, want))
	}
}

func TestGlanceExcludesKeptAsideAndEmptyQuota(t *testing.T) {
	now := time.Unix(1770000000, 0).UTC()
	num := func(v float64) *float64 { return &v }
	quota := func(limits ...protocol.QuotaLimit) *management.QuotaReply {
		return &management.QuotaReply{FetchedAt: now, Source: "check", Quota: &protocol.Quota{Limits: limits}}
	}
	installed := map[string]bool{
		"demo/claude": true,
		"demo/xai":    true,
	}
	views := []management.Account{
		{
			ID: "sub-1", Extension: "demo/claude", Kind: protocol.CredentialOAuth, Priority: 10,
			State: cred.StateActive, Health: route.Health{State: management.HealthOK},
			Quota: quota(protocol.QuotaLimit{ID: "five_hour", Label: "5-hour limit", UsedPercent: num(38)}),
		},
		{
			ID: "sub-2", Extension: "demo/claude", Kind: protocol.CredentialOAuth, Priority: 10,
			State: cred.StateActive, Health: route.Health{State: management.HealthOK},
			Quota: quota(protocol.QuotaLimit{ID: "five_hour", Label: "5-hour limit", UsedPercent: num(99.7)}),
		},
		{
			ID: "sub-empty", Extension: "demo/claude", Kind: protocol.CredentialOAuth, Priority: 10,
			State: cred.StateActive, Health: route.Health{State: management.HealthOK},
			Quota: quota(),
		},
		{
			ID: "claude-key", Extension: "demo/claude", Kind: protocol.CredentialAPIKey, Priority: 0,
			State: cred.StateActive, Health: route.Health{State: management.HealthOK},
			Quota: quota(protocol.QuotaLimit{ID: "five_hour", Label: "5-hour limit", UsedPercent: num(0)}),
		},
		{
			ID: "xai-sub-off", Extension: "demo/xai", Kind: protocol.CredentialOAuth, Priority: 10, Disabled: true,
			State: cred.StateActive, Health: route.Health{State: management.HealthDisabled},
		},
		{
			ID: "xai-key", Extension: "demo/xai", Kind: protocol.CredentialAPIKey, Priority: 0,
			State: cred.StateActive, Health: route.Health{State: management.HealthOK},
			Quota: quota(protocol.QuotaLimit{ID: "weekly", Label: "Weekly limit", UsedPercent: num(10)}),
		},
	}
	got := buildGlance(views, installed, providerDisplayName, now)
	want := management.GlanceReply{
		NeedsYou: 0,
		Pools: []management.GlancePool{
			{
				Extension: "demo/claude",
				Title:     "Claude",
				Accounts:  2,
				Limits: []management.GlanceLimit{
					{ID: "five_hour", Label: "5-hour limit", LeftPercent: 32, ReportingAccounts: 2},
				},
			},
		},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("buildGlance =\n%s\nwant\n%s", mustJSON(t, got), mustJSON(t, want))
	}
}

func TestProviderDisplayName(t *testing.T) {
	cases := map[string]string{
		"pluxy/claude":            "Claude",
		"demo/claude":             "Claude",
		"pluxy/xai":               "xAI",
		"pluxy/meta":              "Muse (Meta)",
		"pluxy/openai-compatible": "OpenAI Compatible",
		"pluxy/antigravity":       "Antigravity",
		"test/echo":               "Echo",
		"acme/custom-provider":    "Custom provider",
	}
	for ext, want := range cases {
		if got := providerDisplayName(ext); got != want {
			t.Errorf("providerDisplayName(%q) = %q, want %q", ext, got, want)
		}
	}
}
