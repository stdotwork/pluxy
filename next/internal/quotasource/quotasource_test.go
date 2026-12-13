package quotasource

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/management"
)

var now = time.Date(2026, 12, 13, 10, 0, 0, 0, time.UTC)

func pct(v float64) *float64 { return &v }

func reading(plan string, limits ...llm.QuotaLimit) *management.QuotaReply {
	return &management.QuotaReply{FetchedAt: now, Quota: &llm.Quota{Plan: plan, Limits: limits}}
}

func titles(ext string) string {
	return map[string]string{"pluxy/claude": "Claude", "pluxy/codex": "Codex"}[ext]
}

func TestBuild(t *testing.T) {
	soon := now.Add(3 * time.Hour).Unix()
	views := []management.Account{
		{ID: "acc-codex", PublicID: "acc_c0dex", Extension: "pluxy/codex", Name: "work@example.com", Quota: reading("Plus",
			llm.QuotaLimit{ID: "primary", Label: "5 hours", UsedPercent: pct(41.26), WindowSeconds: 5 * 3600, ResetsAt: soon},
			llm.QuotaLimit{ID: "secondary", Label: "Week", UsedPercent: pct(12), WindowSeconds: 7 * 86400, ResetsAt: soon},
		)},
		{ID: "acc-claude", PublicID: "acc_c1aude", Extension: "pluxy/claude", Name: "me@example.com", Label: "Home Max", Quota: reading("",
			llm.QuotaLimit{ID: "month", Used: pct(30), Limit: pct(120), WindowSeconds: 30 * 86400},
			llm.QuotaLimit{ID: "spent", Label: "Spent window", UsedPercent: pct(100), ResetsAt: now.Add(-time.Minute).Unix()},
			llm.QuotaLimit{ID: "over", UsedPercent: pct(130)},
			llm.QuotaLimit{ID: "left", Remaining: pct(25), Limit: pct(100)},
			llm.QuotaLimit{ID: "free", Unlimited: true},
			llm.QuotaLimit{ID: "unknown", Unit: "credits"},
			llm.QuotaLimit{ID: "month", UsedPercent: pct(99)},
			llm.QuotaLimit{ID: "", UsedPercent: pct(1)},
		)},
		{ID: "acc-off", Extension: "pluxy/codex", Name: "off", Disabled: true, Quota: reading("", llm.QuotaLimit{ID: "x", UsedPercent: pct(1)})},
		{ID: "acc-unread", Extension: "pluxy/codex", Name: "never read"},
		{ID: "acc-nothing", Extension: "pluxy/codex", Name: "no shares", Quota: reading("", llm.QuotaLimit{ID: "x", Unit: "usd"})},
	}
	got := Build(views, titles, now)
	want := Reply{Version: 1, Accounts: []Account{
		{ID: "acc_c1aude", Label: "Claude · Home Max", Windows: []Window{
			{ID: "month", Kind: KindMonthly, Label: "month", UsedPercent: 25},
			{ID: "spent", Kind: KindOther, Label: "Spent window", UsedPercent: 0},
			{ID: "over", Kind: KindOther, Label: "over", UsedPercent: 100},
			{ID: "left", Kind: KindOther, Label: "left", UsedPercent: 75},
		}},
		{ID: "acc_c0dex", Label: "Codex · work@example.com (Plus)", Windows: []Window{
			{ID: "primary", Kind: KindSession, Label: "5 hours", UsedPercent: 41.3, ResetsAt: "2026-12-13T13:00:00Z"},
			{ID: "secondary", Kind: KindWeekly, Label: "Week", UsedPercent: 12, ResetsAt: "2026-12-13T13:00:00Z"},
		}},
	}}
	if !equalReplies(got, want) {
		a, _ := json.MarshalIndent(got, "", "  ")
		b, _ := json.MarshalIndent(want, "", "  ")
		t.Errorf("Build =\n%s\nwant\n%s", a, b)
	}
}

func equalReplies(a, b Reply) bool {
	x, _ := json.Marshal(a)
	y, _ := json.Marshal(b)
	return bytes.Equal(x, y)
}

func TestKind(t *testing.T) {
	for _, tc := range []struct {
		secs int64
		want string
	}{
		{0, KindOther}, {-1, KindOther}, {3600, KindSession}, {5 * 3600, KindSession}, {86400, KindSession},
		{2 * 86400, KindOther}, {7 * 86400, KindWeekly}, {30 * 86400, KindMonthly}, {31 * 86400, KindMonthly},
		{90 * 86400, KindOther},
	} {
		if got := Kind(tc.secs); got != tc.want {
			t.Errorf("Kind(%d) = %q, want %q", tc.secs, got, tc.want)
		}
	}
}

func TestEmptyIsAList(t *testing.T) {
	b, _ := json.Marshal(Build(nil, nil, now))
	if string(b) != `{"version":1,"accounts":[]}` {
		t.Errorf("empty reply = %s", b)
	}
}

func TestBuildCleansText(t *testing.T) {
	long := strings.Repeat("é", 500)
	views := []management.Account{{ID: "  ", PublicID: "acc_\x00x", Extension: "acme/odd", Name: "\tname\nwith lines ", Quota: reading(long,
		llm.QuotaLimit{ID: "   ", UsedPercent: pct(5)},
		llm.QuotaLimit{ID: "w\x07", Label: "  ", UsedPercent: pct(math.NaN())},
		llm.QuotaLimit{ID: "w2", Label: "\x1b[31mred", UsedPercent: pct(math.Inf(1))},
		llm.QuotaLimit{ID: "w3", Label: "\x1b[31mred", UsedPercent: pct(7)},
	)}}
	got := Build(views, func(string) string { return "" }, now)
	if err := checkT3CodeHTTPQuotaResponse(mustJSON(t, got)); err != nil {
		t.Fatal(err)
	}
	if len(got.Accounts) != 1 || got.Accounts[0].ID != "acc_ x" || len(got.Accounts[0].Windows) != 1 {
		t.Fatalf("got %+v", got)
	}
	if l := got.Accounts[0].Label; !strings.HasPrefix(l, "acme/odd · name with lines (") || len([]rune(l)) > maxText {
		t.Errorf("label = %q", l)
	}
}

func TestBuildStaysUnderT3CodeLimit(t *testing.T) {
	var views []management.Account
	label := strings.Repeat("x", 300)
	for i := range 2000 {
		var limits []llm.QuotaLimit
		for j := range 40 {
			limits = append(limits, llm.QuotaLimit{ID: fmt.Sprintf("w%d-%s", j, label), Label: label, UsedPercent: pct(1), WindowSeconds: 3600, ResetsAt: now.Add(time.Hour).Unix()})
		}
		views = append(views, management.Account{ID: fmt.Sprintf("a%04d", i), Extension: "x/y", Name: label, Quota: reading(label, limits...)})
	}
	got := Build(views, nil, now)
	b := mustJSON(t, got)
	if len(b) > MaxBytes {
		t.Errorf("reply is %d bytes, over %d", len(b), MaxBytes)
	}
	if len(got.Accounts) == 0 || len(got.Accounts[0].Windows) != maxWindows {
		t.Errorf("accounts %d, windows %d", len(got.Accounts), len(got.Accounts[0].Windows))
	}
	if err := checkT3CodeHTTPQuotaResponse(b); err != nil {
		t.Fatal(err)
	}
}

func TestReplyMatchesT3CodeContract(t *testing.T) {
	views := []management.Account{
		{ID: "a", PublicID: "acc_1", Extension: "pluxy/codex", Name: "n", Quota: reading("Pro",
			llm.QuotaLimit{ID: "primary", UsedPercent: pct(0), WindowSeconds: 18000, ResetsAt: now.Add(time.Hour).Unix()},
			llm.QuotaLimit{ID: "weekly", UsedPercent: pct(100), WindowSeconds: 604800},
		)},
	}
	for _, r := range []Reply{Empty(), Build(views, titles, now)} {
		if err := checkT3CodeHTTPQuotaResponse(mustJSON(t, r)); err != nil {
			t.Errorf("%+v: %v", r, err)
		}
	}
	for name, doc := range map[string]string{
		"version 2":       `{"version":2,"accounts":[]}`,
		"no accounts":     `{"version":1}`,
		"blank id":        `{"version":1,"accounts":[{"id":" ","label":"l","windows":[]}]}`,
		"no label":        `{"version":1,"accounts":[{"id":"a","windows":[]}]}`,
		"unknown kind":    `{"version":1,"accounts":[{"id":"a","label":"l","windows":[{"id":"w","kind":"daily","label":"l","usedPercent":1}]}]}`,
		"over 100":        `{"version":1,"accounts":[{"id":"a","label":"l","windows":[{"id":"w","kind":"other","label":"l","usedPercent":100.5}]}]}`,
		"null resetsAt":   `{"version":1,"accounts":[{"id":"a","label":"l","windows":[{"id":"w","kind":"other","label":"l","usedPercent":1,"resetsAt":null}]}]}`,
		"percent as text": `{"version":1,"accounts":[{"id":"a","label":"l","windows":[{"id":"w","kind":"other","label":"l","usedPercent":"1"}]}]}`,
	} {
		if checkT3CodeHTTPQuotaResponse([]byte(doc)) == nil {
			t.Errorf("%s: the check passed %s", name, doc)
		}
	}
}

func mustJSON(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// T3 Code's HttpQuotaResponse: https://github.com/pingdotgg/t3code/blob/main/packages/contracts/src/providerUsageLimits.ts
func checkT3CodeHTTPQuotaResponse(b []byte) error {
	if len(b) > MaxBytes {
		return fmt.Errorf("%d bytes, over T3 Code's 1 MiB", len(b))
	}
	var doc map[string]json.RawMessage
	if err := json.Unmarshal(b, &doc); err != nil {
		return err
	}
	var version json.Number
	if err := strictNumber(doc["version"], &version); err != nil || version.String() != "1" {
		return fmt.Errorf("version %s is not 1", doc["version"])
	}
	var accounts []map[string]json.RawMessage
	if err := json.Unmarshal(doc["accounts"], &accounts); err != nil || doc["accounts"] == nil || string(doc["accounts"]) == "null" {
		return fmt.Errorf("accounts %s is not an array", doc["accounts"])
	}
	for i, a := range accounts {
		for _, f := range []string{"id", "label"} {
			if err := nonBlank(a[f]); err != nil {
				return fmt.Errorf("accounts[%d].%s: %v", i, f, err)
			}
		}
		if raw, ok := a["providerInstanceId"]; ok {
			if err := nonBlank(raw); err != nil {
				return fmt.Errorf("accounts[%d].providerInstanceId: %v", i, err)
			}
		}
		var windows []map[string]json.RawMessage
		if err := json.Unmarshal(a["windows"], &windows); err != nil || a["windows"] == nil || string(a["windows"]) == "null" {
			return fmt.Errorf("accounts[%d].windows %s is not an array", i, a["windows"])
		}
		for j, w := range windows {
			for _, f := range []string{"id", "label"} {
				if err := nonBlank(w[f]); err != nil {
					return fmt.Errorf("accounts[%d].windows[%d].%s: %v", i, j, f, err)
				}
			}
			var kind string
			if err := json.Unmarshal(w["kind"], &kind); err != nil || !slices.Contains([]string{KindSession, KindWeekly, KindMonthly, KindOther}, kind) {
				return fmt.Errorf("accounts[%d].windows[%d].kind %s", i, j, w["kind"])
			}
			var used json.Number
			if err := strictNumber(w["usedPercent"], &used); err != nil {
				return fmt.Errorf("accounts[%d].windows[%d].usedPercent %s: %v", i, j, w["usedPercent"], err)
			}
			if v, err := used.Float64(); err != nil || v < 0 || v > 100 {
				return fmt.Errorf("accounts[%d].windows[%d].usedPercent %s is not from 0 to 100", i, j, used)
			}
			if raw, ok := w["resetsAt"]; ok {
				var s string
				if err := json.Unmarshal(raw, &s); err != nil || string(raw) == "null" {
					return fmt.Errorf("accounts[%d].windows[%d].resetsAt %s is not a string", i, j, raw)
				}
				if _, err := time.Parse(time.RFC3339, s); err != nil {
					return fmt.Errorf("accounts[%d].windows[%d].resetsAt %q: %v", i, j, s, err)
				}
			}
		}
	}
	return nil
}

func strictNumber(raw json.RawMessage, n *json.Number) error {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return err
	}
	num, ok := v.(json.Number)
	if !ok {
		return fmt.Errorf("%s is not a number", raw)
	}
	*n = num
	return nil
}

func nonBlank(raw json.RawMessage) error {
	var s string
	if raw == nil || string(raw) == "null" || json.Unmarshal(raw, &s) != nil {
		return fmt.Errorf("%s is not a string", raw)
	}
	if strings.TrimSpace(s) == "" {
		return fmt.Errorf("%q is blank", s)
	}
	return nil
}
