package main

import (
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestUsageEventsShowTheTraceIDAndWhyARequestFailed(t *testing.T) {
	const trace = "20261120010203-9f2c0a5b7d4e1830"
	retry := time.Date(2026, 11, 20, 3, 0, 0, 0, time.UTC)
	body := `{"enabled":true,"events":[` +
		`{"seq":2,"id":"` + trace + `","timestamp":"2026-11-20T01:02:03Z","model":"m","failed":true,"status":429,"error_code":"quota","error":"All credentials for model m are cooling down","retry_at":"2026-11-20T03:00:00Z","latency_ms":42,"tokens":{}},` +
		`{"seq":1,"id":"20261120010100-aaaaaaaaaaaaaaaa","timestamp":"2026-11-20T01:01:00Z","model":"m","failed":false,"status":200,"latency_ms":7,"tokens":{"total_tokens":3}}` +
		`],"next":2,"more":false,"lost":false}` + "\n"
	var queries []url.Values
	srv := usageServer(map[string]string{"": body}, &queries)
	defer srv.Close()

	out, errOut, code := runLogs(srv, false, "usage", "events")
	if code != 0 || errOut != "" {
		t.Fatalf("code=%d err=%q", code, errOut)
	}
	lines := strings.Split(strings.TrimSuffix(out, "\n"), "\n")
	head := strings.Fields(lines[0])
	if len(lines) != 3 || head[1] != "TRACE" || strings.Join(head[len(head)-4:], " ") != "COST RETRY AT ERROR" {
		t.Fatalf("table:\n%s", out)
	}
	for _, want := range []string{trace, "429 (quota)", retry.Local().Format(time.DateTime), "All credentials for model m are cooling down"} {
		if !strings.Contains(lines[1], want) {
			t.Errorf("failed row %q lacks %q", lines[1], want)
		}
	}
	if f := strings.Fields(lines[2]); !strings.Contains(lines[2], "20261120010100-aaaaaaaaaaaaaaaa") || f[len(f)-1] != "-" || f[len(f)-2] != "-" {
		t.Errorf("successful row %q: want its trace ID and a dash in the RETRY AT and ERROR columns", lines[2])
	}

	for _, terminal := range []bool{false, true} {
		if got, errOut, code := runLogs(srv, terminal, "usage", "events", "--json"); code != 0 || errOut != "" || got != body {
			t.Errorf("--json (terminal=%v): code=%d err=%q\n got %q\nwant %q", terminal, code, errOut, got, body)
		}
	}
}

func TestUsageEventsKeepTheTableNarrowWhenNothingFailed(t *testing.T) {
	body := `{"enabled":true,"events":[{"seq":1,"id":"t1","timestamp":"2026-11-20T01:01:00Z","model":"m","failed":false,"status":200,"latency_ms":7,"tokens":{}}],"next":1,"more":false,"lost":false}` + "\n"
	var queries []url.Values
	srv := usageServer(map[string]string{"": body}, &queries)
	defer srv.Close()
	out, _, code := runLogs(srv, false, "usage", "events")
	if head := strings.Fields(strings.SplitN(out, "\n", 2)[0]); code != 0 || head[1] != "TRACE" || head[len(head)-1] != "COST" {
		t.Errorf("code=%d table:\n%s", code, out)
	}
}

func TestUsageEventsLastIsTheNewestFirstAndTakesTheFilters(t *testing.T) {
	var queries []url.Values
	srv := usageServer(map[string]string{"": `{"enabled":true,"events":[],"next":0,"more":false,"lost":false}` + "\n"}, &queries)
	defer srv.Close()

	if out, errOut, code := runLogs(srv, false, "usage", "events", "--failed", "true", "--last", "3", "--model", "m"); code != 0 || errOut != "" || out != "no matching events\n" {
		t.Fatalf("code=%d out=%q err=%q", code, out, errOut)
	}
	if len(queries) != 1 {
		t.Fatalf("%d calls, want 1", len(queries))
	}
	q := queries[0]
	if q.Get("before") != "0" || q.Get("limit") != "3" || q.Get("failed") != "true" || q.Get("model") != "m" || q.Has("after") {
		t.Errorf("query %v, want before=0, limit=3, failed=true, model=m", q)
	}

	queries = nil
	for _, args := range [][]string{
		{"--last", "-1"},
		{"--last", "0"},
		{"--last=0"},
		{"--last", "2", "--limit", "5"},
		{"--last", "2", "--before", "9"},
		{"--last", "2", "--before"},
		{"--last", "2", "--after", "9"},
	} {
		out, errOut, code := runLogs(srv, false, append([]string{"usage", "events"}, args...)...)
		if code != exitUsage || out != "" || !strings.Contains(errOut, "--last") {
			t.Errorf("%v: code=%d out=%q err=%q, want exit 2 naming --last", args, code, out, errOut)
		}
	}
	if len(queries) != 0 {
		t.Errorf("core received %d calls for refused flags, want 0", len(queries))
	}
}

func TestUsageDistinguishesComputersThatReusedAName(t *testing.T) {
	const id1 = "aaaaaa12345678901234567890123456"
	const id2 = "aaaaaa22345678901234567890123456"
	for _, tc := range []struct {
		path string
		args []string
		body string
	}{
		{"/usage", []string{"usage", "--by", "device"}, `{"enabled":true,"by":"device","total_requests":2,"breakdown":[{"name":"` + id1 + `","label":"Lab","total_requests":1},{"name":"` + id2 + `","label":"Lab","total_requests":1}]}`},
		{"/usage/events", []string{"usage", "events"}, `{"enabled":true,"events":[{"seq":1,"device":"` + id1 + `","device_name":"Lab","label":"Claude Code","model":"gpt-demo-extended","account":"research"},{"seq":2,"device":"` + id2 + `","device_name":"Lab","label":"Claude Code","model":"gpt-demo-extended","account":"research"},{"seq":3,"device":"cc","device_name":"Office"},{"seq":4,"device":"cc","device_name":"Office"}]}`},
	} {
		srv, calls := fakeConfigCore(t, map[string]string{"GET " + tc.path: tc.body, "GET /client-keys": `{"keys":[]}`})
		for _, width := range []int{0, 60, 80, 120} {
			onTerminal(t, width)
			out, errOut, code := runLogs(srv, width > 0, tc.args...)
			if code != 0 || !strings.Contains(out, "aaaaaa1") || !strings.Contains(out, "aaaaaa2") || strings.Count(out, "Lab") != 2 || strings.Contains(out, "Office (") || strings.Contains(out, "cc · Office") {
				t.Errorf("%s width=%d exit=%d, err=%s\n%s", tc.path, width, code, errOut, out)
			}
		}
		if out, errOut, code := runLogs(srv, false, append(tc.args, "--json")...); code != 0 || out != tc.body+"\n" {
			t.Errorf("%s --json exit=%d, err=%s\n%s", tc.path, code, errOut, out)
		}
		for _, c := range calls() {
			if c.path != tc.path && c.path != "/client-keys" {
				t.Errorf("unexpected call %s", c.path)
			}
		}
	}
}
