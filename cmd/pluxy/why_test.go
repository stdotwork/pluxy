package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/internal/usage"
	"github.com/stdotwork/pluxy/management"
	"github.com/stdotwork/pluxy/sdk/llm"
)

func whyText(o *overview, e usage.Event, models ...string) string {
	var b strings.Builder
	for _, l := range o.whyLines(e, models, 90) {
		b.WriteString(strings.TrimRight(l.plain(), " ") + "\n")
	}
	return b.String()
}

func TestWhyTellsTheStoryOfARequest(t *testing.T) {
	now := time.Date(2026, 12, 25, 10, 0, 0, 0, time.Local)
	soon := now.Add(time.Hour)
	o := &overview{at: now, accounts: []management.Account{
		person("work", "Work", "claude", func(a *management.Account) { a.PublicID = "acc_1" }),
		person("home", "Home", "claude", func(a *management.Account) { a.PublicID = "acc_2" }),
		person("old", "Old laptop", "claude", in(management.HealthNeedsLogin, management.ActionSignIn), func(a *management.Account) { a.PublicID = "acc_3" }),
	}}
	o.handles = namedAccounts(o.accounts)
	for _, c := range []struct {
		name  string
		e     usage.Event
		wants []string
		never string
	}{
		{"computed cost", usage.Event{Model: "m", CostUSD: new(0.0018),
			Tokens: usage.Tokens{Input: new(int64(280)), Output: new(int64(64)), Total: new(int64(344))},
			Price:  &usage.AppliedPrice{Source: usage.SourceModelsDev, Rates: usage.Rates{Input: 3, Output: 15}}},
			[]string{"estimated cost $0.0018"}, "spent"},
		{"estimate from another computer", usage.Event{Model: "m", DeviceName: "Studio", CostUSD: new(0.0018), CostEstimated: true},
			[]string{"estimated cost $0.0018"}, "reported"},
		{"older cost", usage.Event{Model: "m", DeviceName: "Studio", CostUSD: new(0.0018)},
			[]string{"$0.0018 (source unknown)"}, "provider reported"},
		{"reported cost", usage.Event{Model: "m", CostUSD: new(0.02), CostSource: usage.SourceUpstream},
			[]string{"provider reported $0.02"}, "estimated"},
		{"included usage", usage.Event{Model: "m", CostUSD: new(0.02), AccountKind: "oauth"},
			[]string{"subscription", "$0.02 at API prices"}, "spent"},
		{"a successful empty response", usage.Event{Model: "m", Account: "home", ReplyNote: usage.ReplyEmpty,
			Tried: []llm.Tried{{Account: "home", Result: "ok"}}},
			[]string{"✓ m completed", "The assistant reply was empty."}, "answered"},
		{"reasoning without an answer", usage.Event{Model: "m", Account: "home", ReplyNote: usage.ReplyReasoningOnly},
			[]string{"✓ m completed", "no final answer"}, "was answered"},
		{"a second account answered", usage.Event{Seq: 7, Model: "m", Timestamp: now, Account: "home", AccountName: "Home", Why: "round-robin",
			Tried: []llm.Tried{{Account: "acc_1", Provider: "pluxy/claude", Result: "rate_limit", TookMS: 500}, {Account: "home", Provider: "pluxy/claude", Result: "ok"}}},
			[]string{"✓ m was answered", "number 7", "Work", "rate limited", "Why Home", "take turns"}, "What to do"},
		{"only the pinned account ran out", usage.Event{Model: "m", Timestamp: now, Failed: true, Status: 429, ErrorCode: "quota", RetryAt: &soon,
			PinnedAccount: "acc_1", LeftOut: []llm.LeftOut{{Account: "acc_1", State: "exhausted", Until: &soon}}},
			[]string{"pinned to Work", "No other account", "limit used up, back 11:00", "pluxy route m --account acc_1", "change the pin"}, "No account could take it"},
		{"nobody could take it", usage.Event{Model: "m", Timestamp: now, Failed: true, Status: 429, ErrorCode: "quota", RetryAt: &soon,
			LeftOut: []llm.LeftOut{{Account: "acc_1", State: "exhausted", Until: &soon}, {Account: "acc_3", State: "needs_login"}}},
			[]string{"✗ m failed", "No account could take it.", "limit used up, back 11:00", "needs sign-in", "→ pluxy account login old-laptop", "in 1h"}, "Why "},
		{"the pin excludes the model", usage.Event{Model: "claude-sonnet", Timestamp: now, Failed: true, Status: 404, ErrorCode: "not_found", PinnedAccount: "acc_1"},
			[]string{"pinned to Work", "change the pin", "pluxy route claude-sonnet --account acc_1"}, "pluxy models"},
		{"nothing serves the model", usage.Event{Model: "claude-sonet", Timestamp: now, Failed: true, Status: 404, ErrorCode: "not_found"},
			[]string{"No account here serves claude-sonet.", "Did the tool mean claude-sonnet?", "→ pluxy models"}, "pluxy log request"},
		{"the model is listed now", usage.Event{Model: "claude-sonnet", Timestamp: now, Failed: true, Status: 404, ErrorCode: "not_found"},
			[]string{"No account here served claude-sonnet then.", "This model is listed now", "→ pluxy models"}, "Did the tool mean"},
		{"the provider's size limit", usage.Event{Model: "m", Timestamp: now, Failed: true, Status: 413, ErrorCode: "invalid_request", Attempts: 1, Account: "work",
			Tried: []llm.Tried{{Account: "acc_1", Provider: "pluxy/claude", Result: "invalid_request"}}},
			[]string{"too large for this provider or its extension", "fewer attachments"}, "Send it again"},
		{"too large on another computer", usage.Event{Model: "m", Timestamp: now, DeviceName: "Studio", Failed: true, Status: 413, ErrorCode: "invalid_request", Attempts: 1},
			[]string{"from Studio", "fewer attachments"}, "pluxy device"},
		{"too large before an attempt", usage.Event{Model: "m", Timestamp: now, Failed: true, Status: 413, ErrorCode: "invalid_request", Account: "work"},
			[]string{"The request was too large.", "fewer attachments"}, "provider"},
		{"a wrong key", usage.Event{Model: "m", Timestamp: now, Failed: true, Status: 401, ErrorCode: "auth"},
			[]string{"refused the key", "→ pluxy keys", "→ pluxy connect"}, "provider failed"},
	} {
		got := whyText(o, c.e, "claude-sonnet", "gpt")
		for _, want := range c.wants {
			if !strings.Contains(got, want) {
				t.Errorf("%s: no %q in\n%s", c.name, want, got)
			}
		}
		if strings.Contains(got, c.never) {
			t.Errorf("%s: %q in\n%s", c.name, c.never, got)
		}
	}
}

func TestWhyExplainsTheRecordedRoute(t *testing.T) {
	o := &overview{at: time.Now(), accounts: []management.Account{
		person("main", "Renamed", "codex", func(a *management.Account) { a.PublicID = "acc_1" }),
	}}
	e := usage.Event{Timestamp: o.at, Model: "daily", Account: "main", AccountName: "Main", Provider: "demo/codex",
		Attempts: 1, ChainStep: 2, Why: "only", UpstreamModel: "fast", ServedModel: "fast-2026"}
	for _, width := range []int{60, 80, 120} {
		lines := o.whyLines(e, nil, width)
		got := strings.Join(strings.Fields(plainLines(lines)), " ")
		mustContain(t, "compact record", got, "daily was answered", "Main", "demo/codex", "fast", "fast-2026", "step 2")
		for _, lie := range []string{"did not record", "serves daily", "Renamed", "could not answer"} {
			if strings.Contains(got, lie) {
				t.Errorf("%q in %s", lie, got)
			}
		}
	}
	e.ChainStep = 1
	mustContain(t, "same model at a later step", whyText(o, e), "only account for step 1")
	e.ChainStep = 2
	e.Attempts = 2
	e.Tried = []llm.Tried{
		{Account: "acc_1", Provider: "demo/codex", Result: "auth", Model: "fast"},
		{Account: "acc_1", Provider: "demo/codex", Result: "ok", Model: "fast"},
	}
	if got := whyText(o, e); strings.Contains(got, "Renamed") {
		t.Errorf("the same account had two names after renewal: %s", got)
	}
	e.Attempts = 1
	e.Failed, e.Status, e.ErrorCode = true, 500, "upstream"
	e.ServedModel = ""
	e.ChainModel = "reserve"
	e.Tried = []llm.Tried{{Account: "acc_1", Provider: "demo/codex", Result: "upstream", Model: "fast"}}
	got := whyText(o, e)
	mustContain(t, "failed fallback", got, "daily failed", "Main", "demo/codex", "fast", "step 2", "reserve")
	if strings.Contains(got, "Renamed") || strings.Contains(got, "serves daily") || strings.Contains(got, "sent as") {
		t.Error(got)
	}
}

func TestWhyForLinkedComputer(t *testing.T) {
	const device = "8cb32365279d7295f39ec8a43f90a87f"
	const trace = "20261229142512-152983f24cf1b1ce"
	o := &overview{at: time.Now()}
	e := usage.Event{Timestamp: o.at, Seq: 2, ID: trace, Model: "gpt-6-luna", Device: device, DeviceName: "Studio Book", Failed: true, Status: 404, ErrorCode: "not_found"}
	got := whyText(o, e, "gpt-6-luna")
	mustContain(t, "why", got, "from Studio Book", "No account on the linked computer", "On your home", "pluxy device show "+device, "On the linked computer", "pluxy models", "pluxy history --trace "+trace)
	if strings.Contains(got, "Did the tool mean") || strings.Contains(got, "No account here") || strings.Index(got, "pluxy models") < strings.Index(got, "On the linked computer") {
		t.Errorf("uses the home's models:\n%s", got)
	}

	e.DeviceName, e.Status, e.ErrorCode, e.Account, e.Attempts = "", 401, "auth", "work", 1
	got = whyText(o, e)
	mustContain(t, "why", got, "from "+device, "1 attempt", "pluxy device show "+device, "pluxy history --trace "+trace)
	if strings.Contains(got, "refused the key") || strings.Contains(got, "pluxy connect") {
		t.Errorf("mistook a provider refusal for a local tool problem:\n%s", got)
	}

	e.Device = "old device"
	e.Tried = []llm.Tried{{Account: "work", Provider: "pluxy/codex", Result: "auth"}}
	got = whyText(o, e)
	mustContain(t, "why", got, "pluxy device list", "pluxy history --trace "+trace)
	if strings.Contains(got, "pluxy log") || strings.Contains(got, "pluxy route") || strings.Contains(got, "pluxy device show") {
		t.Errorf("sent to a local log, route or unverified computer:\n%s", got)
	}

	e = usage.Event{Timestamp: o.at, ID: "old-trace", DeviceName: "Studio Book", Model: "gpt-6-luna", Failed: true, Status: 429, ErrorCode: "rate_limit"}
	got = whyText(o, e)
	mustContain(t, "why", got, "from Studio Book", "pluxy device list", "pluxy link status")
	for _, bad := range []string{"pluxy device show", "pluxy route", "pluxy log", "--trace old-trace"} {
		if strings.Contains(got, bad) {
			t.Errorf("unexpected %q in\n%s", bad, got)
		}
	}
}

func TestEmptyModelsAndWhyUseCurrentAccountsAndLink(t *testing.T) {
	for _, tc := range []struct {
		name, accounts, link, want, avoid string
	}{
		{"shared accounts removed", `[]`, `{"state":"linked","connection":"online","core_id":"8cb32365279d7295f39ec8a43f90a87f"}`, "pluxy device show 8cb32365279d7295f39ec8a43f90a87f", "pluxy setup"},
		{"home offline", `[]`, `{"state":"linked","connection":"offline"}`, "pluxy link status", "pluxy setup"},
		{"waiting for approval", `[]`, `{"state":"waiting"}`, "pluxy link status", "pluxy setup"},
		{"home removed this computer", `[]`, `{"state":"none","ended":{"why":"unlinked_by_home"}}`, "pluxy link status", "Set the tool's model"},
		{"left deliberately", `[]`, `{"state":"none","ended":{"why":"unlinked"}}`, "pluxy setup", "pluxy link"},
		{"new install", `[]`, `{"state":"none"}`, "pluxy setup", "pluxy link"},
		{"account turned off", `[{"id":"work","disabled":true}]`, "", "pluxy accounts", "pluxy setup"},
		{"account check failed", "", "", "pluxy accounts", "pluxy setup"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			replies := map[string]string{
				"GET /usage/events": `{"enabled":true,"events":[{"model":"gpt-6-luna","failed":true,"status":404,"error_code":"not_found","error":"recorded failure"}]}`,
				"GET /models":       `{"models":[]}`,
				"GET /link":         tc.link,
			}
			if tc.accounts != "" {
				replies["GET /accounts"] = `{"accounts":` + tc.accounts + `}`
			}
			srv, calls := fakeConfigCore(t, replies)
			f := &peopleCore{srv: srv}
			out, advice, code := f.run("models")
			if code != exitOK || len(strings.Split(strings.TrimSpace(out), "\n")) != 1 || !strings.HasPrefix(out, "MODEL ") {
				t.Fatalf("piped table changed: exit %d, %q", code, out)
			}
			why, errors, code := f.run("why")
			if code != exitOK || !strings.Contains(why, "recorded failure") || strings.Contains(why, "→ pluxy models") {
				t.Errorf("why: exit %d, %s%s", code, why, errors)
			}
			onTerminal(t, 60)
			terminal, _, code := f.run("models")
			if code != exitOK {
				t.Fatalf("models: exit %d, %q", code, terminal)
			}
			for _, call := range calls() {
				if call.method != http.MethodGet || call.path == "/link" && tc.link == "" {
					t.Errorf("unexpected %s %s", call.method, call.path)
				}
			}
			for _, got := range []string{advice, why, terminal} {
				if !strings.Contains(got, tc.want) || strings.Contains(got, tc.avoid) {
					t.Errorf("want %q without %q in %q", tc.want, tc.avoid, got)
				}
			}
		})
	}
}

func TestWhyWrapsTheFullAccountName(t *testing.T) {
	now := time.Now()
	o := &overview{at: now}
	e := usage.Event{Model: "gemini-3-pro", Timestamp: now, AccountName: "Melbourne engineering team shared subscription for Infrastructure and Development Projects", Why: "round-robin"}
	lines := o.whyLines(e, nil, 60)
	for _, l := range lines {
		if l.width() > 60 {
			t.Errorf("line %q is %d columns wide", l.plain(), l.width())
		}
	}
	mustContain(t, "why", strings.Join(strings.Fields(plainLines(lines)), " "), "Why "+e.AccountName)
}

func TestWhyFindsARequestByNumberTraceOrModel(t *testing.T) {
	events := []usage.Event{{Seq: 1, ID: "20261225-aaaaaaaa", Model: "a"}, {Seq: 2, ID: "20261225-bbbbbbbb", Model: "b", Failed: true}, {Seq: 3, ID: "20261225-cccccccc", Model: "a"}}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		out := management.UsageEventsReply{Enabled: true}
		if !strings.HasSuffix(r.URL.Path, "/usage/events") {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		for i := len(events) - 1; i >= 0; i-- {
			e := events[i]
			switch {
			case q.Get("model") != "" && q.Get("model") != e.Model, q.Get("failed") == "true" && !e.Failed, q.Get("before") == "3" && e.Seq >= 3, q.Get("before") == "2" && e.Seq >= 2, q.Get("limit") == "1" && len(out.Events) == 1:
				continue
			}
			out.Events = append(out.Events, e)
		}
		_ = json.NewEncoder(w).Encode(out)
	}))
	defer srv.Close()
	f := &peopleCore{srv: srv}
	for said, want := range map[string]string{"": "20261225-bbbbbbbb", "2": "20261225-bbbbbbbb", "20261225-aaaaaaaa": "20261225-aaaaaaaa", "bbbbbbbb": "20261225-bbbbbbbb", "a": "20261225-cccccccc"} {
		out, errOut, code := f.run(append([]string{"why", "--json"}, strings.Fields(said)...)...)
		if code != exitOK || !strings.Contains(out, want) {
			t.Errorf("why %q: exit %d, %s%s, want %s", said, code, out, errOut, want)
		}
	}
	if _, errOut, code := f.run("why", "9"); code != exitNotFound || !strings.Contains(errOut, "pluxy history") {
		t.Errorf("why 9: exit %d, %q", code, errOut)
	}
}

func TestDoctorAndLogsWorkWithoutPluxy(t *testing.T) {
	home := t.TempDir()
	env := func(k string) string { return map[string]string{"PLUXY_HOME": home, "HOME": home}[k] }
	run := func(args ...string) (string, int) {
		var out strings.Builder
		code := runCLIWithInput(args, strings.NewReader(""), &out, &out, env, false)
		return out.String(), code
	}
	if out, code := run("doctor"); code != exitFailed || !strings.Contains(out, "pluxy setup") {
		t.Errorf("no config: exit %d\n%s", code, out)
	}
	write := func(name, text string) {
		p := filepath.Join(home, name)
		_ = os.MkdirAll(filepath.Dir(p), 0o700)
		if err := os.WriteFile(p, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("config.json", `{"listen": "127.0`)
	if out, code := run("doctor"); code != exitFailed || !strings.Contains(out, "cannot read its settings") || !strings.Contains(out, "pluxy repair") {
		t.Errorf("a damaged config: exit %d\n%s", code, out)
	}
	write("config.json", `{"listen": "127.0.0.1:1"}`)
	write("logs/main.log", "[2026-12-25 10:00:00.000] [info ] all well\n[2026-12-25 10:00:01.000] [error] error: the disk is full\n")
	out, code := run("logs", "--problems")
	if code != exitOK || !strings.Contains(out, "not running") || !strings.Contains(out, "disk is full") || strings.Contains(out, "all well") {
		t.Errorf("logs: exit %d\n%s", code, out)
	}
	var found struct{ Findings []finding }
	out, code = run("doctor", "--json")
	if err := json.Unmarshal([]byte(out), &found); err != nil || code != exitFailed || len(found.Findings) == 0 {
		t.Errorf("doctor --json: exit %d, %v\n%s", code, err, out)
	}
}

func TestUsageTraceWithOlderCore(t *testing.T) {
	const trace = "20261225004607-4feb0e71520395da"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"enabled":true,"events":[{"seq":2,"model":"unrelated"},{"seq":1,"id":"` + trace + `"}]}`))
	}))
	defer srv.Close()
	f := &peopleCore{srv: srv}
	for _, extra := range [][]string{nil, {"--json"}} {
		out, stderr, code := f.run(append([]string{"usage", "events", "--trace", trace}, extra...)...)
		if code == exitOK || out != "" || !strings.Contains(stderr, "update") {
			t.Errorf("usage events --trace: exit %d stdout %q stderr %q, want an update message", code, out, stderr)
		}
	}
	out, stderr, code := f.run("why", trace, "--json")
	if code != exitOK || !strings.Contains(out, trace) || strings.Contains(out, "unrelated") {
		t.Errorf("why: exit %d %s%s, want the matching request", code, out, stderr)
	}
}
