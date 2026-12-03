package core

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/next/internal/usage"
	"github.com/stdotwork/pluxy/next/management"
)

func usageMgmtRequest(t testing.TB, c *Core, method, path string, body []byte) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, management.Prefix+path, bytes.NewReader(body))
	req.RemoteAddr = "127.0.0.1:12345"
	req.Header.Set("Authorization", "Bearer fake-management-key")
	rec := httptest.NewRecorder()
	c.Management().ServeHTTP(rec, req)
	return rec
}

func transferRouteRecord(ts time.Time, model string, ttft int64, cost float64) usage.Event {
	in, out := int64(100), int64(50)
	return usage.Event{Timestamp: ts, Endpoint: "/v1/chat/completions", Model: model, Provider: "p/a", Account: "acct-1",
		AccountKind: "oauth", TTFTMS: &ttft, CostUSD: &cost, LatencyMS: 10,
		Tokens: usage.Tokens{Input: &in, Output: &out}}
}

func importBody(t testing.TB, events []usage.Event) []byte {
	t.Helper()
	b, err := json.Marshal(management.UsageImport{Events: events})
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestUsageImportRouteThenExportRouteKeepsCostAndTimeToFirstToken(t *testing.T) {
	now := time.Now().UTC()
	yesterday := now.AddDate(0, 0, -1).Truncate(time.Second)
	older := now.AddDate(0, 0, -2).Truncate(time.Second)
	c := startTestCoreWithUsage(t, nil)
	events := []usage.Event{transferRouteRecord(yesterday, "m-b", 250, 0.75), transferRouteRecord(older, "m-a", 125, 1.5)}

	rec := usageMgmtRequest(t, c, http.MethodPost, "/usage/import", importBody(t, events))
	if rec.Code != http.StatusOK {
		t.Fatalf("import status %d: %s", rec.Code, rec.Body)
	}
	var res management.UsageImported
	if err := json.Unmarshal(rec.Body.Bytes(), &res); err != nil || res != (usage.ImportResult{Imported: 2}) {
		t.Fatalf("import reply %s (%v), want 2 imported", rec.Body, err)
	}

	exp := usageMgmtRequest(t, c, http.MethodGet, "/usage/export", nil)
	if exp.Code != http.StatusOK || exp.Header().Get("Content-Type") != "application/x-ndjson" {
		t.Fatalf("export status %d, content type %q", exp.Code, exp.Header().Get("Content-Type"))
	}
	lines := strings.Split(strings.TrimSuffix(exp.Body.String(), "\n"), "\n")
	if len(lines) != 2 {
		t.Fatalf("export has %d lines: %s", len(lines), exp.Body)
	}
	var first, second usage.Event
	if json.Unmarshal([]byte(lines[0]), &first) != nil || json.Unmarshal([]byte(lines[1]), &second) != nil {
		t.Fatalf("export lines are not records: %s", exp.Body)
	}
	if first.Model != "m-a" || second.Model != "m-b" {
		t.Errorf("export order %q then %q, want oldest first", first.Model, second.Model)
	}
	if first.TTFTMS == nil || *first.TTFTMS != 125 || first.CostUSD == nil || *first.CostUSD != 1.5 ||
		second.TTFTMS == nil || *second.TTFTMS != 250 || second.CostUSD == nil || *second.CostUSD != 0.75 {
		t.Errorf("export lost cost or time to first token: %+v %+v", first, second)
	}

	again := usageMgmtRequest(t, c, http.MethodPost, "/usage/import", importBody(t, events))
	var dup management.UsageImported
	if err := json.Unmarshal(again.Body.Bytes(), &dup); again.Code != http.StatusOK || err != nil || dup != (usage.ImportResult{Duplicates: 2}) {
		t.Errorf("second import %d %s, want 2 duplicates", again.Code, again.Body)
	}
}

func TestUsageExportRouteAppliesTheFilterAndRejectsABadOne(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	c := startTestCoreWithUsage(t, nil)
	events := []usage.Event{transferRouteRecord(now.AddDate(0, 0, -1), "m-a", 1, 1), transferRouteRecord(now.AddDate(0, 0, -2), "m-b", 2, 2)}
	if rec := usageMgmtRequest(t, c, http.MethodPost, "/usage/import", importBody(t, events)); rec.Code != http.StatusOK {
		t.Fatalf("import: %d %s", rec.Code, rec.Body)
	}
	rec := usageMgmtRequest(t, c, http.MethodGet, "/usage/export?model=m-b", nil)
	if rec.Code != http.StatusOK || strings.Count(rec.Body.String(), "\n") != 1 || !strings.Contains(rec.Body.String(), `"model":"m-b"`) {
		t.Errorf("filtered export %d %q", rec.Code, rec.Body)
	}
	rec = usageMgmtRequest(t, c, http.MethodGet, "/usage/export?since=not-a-time", nil)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "invalid_request") {
		t.Errorf("bad filter %d %q, want 400 invalid_request", rec.Code, rec.Body)
	}
}

func TestUsageImportRouteCountsRecordsOlderThanKeepDays(t *testing.T) {
	c := startTestCoreWithUsage(t, nil)
	old := transferRouteRecord(time.Now().UTC().AddDate(0, 0, -400), "m-old", 1, 1)
	rec := usageMgmtRequest(t, c, http.MethodPost, "/usage/import", importBody(t, []usage.Event{old}))
	var res management.UsageImported
	if err := json.Unmarshal(rec.Body.Bytes(), &res); rec.Code != http.StatusOK || err != nil || res != (usage.ImportResult{TooOld: 1}) {
		t.Errorf("import of a record older than keep_days: %d %s", rec.Code, rec.Body)
	}
}

func TestUsageImportRouteRefusesAnInvalidRecordWith400AndWritesNothing(t *testing.T) {
	now := time.Now().UTC()
	c := startTestCoreWithUsage(t, nil)
	good := transferRouteRecord(now.AddDate(0, 0, -1), "m-a", 1, 1)
	for name, bad := range map[string]usage.Event{
		"no timestamp":      {Model: "m"},
		"in the future":     {Timestamp: now.Add(48 * time.Hour), Model: "m"},
		"no model or route": {Timestamp: now.AddDate(0, 0, -1)},
	} {
		rec := usageMgmtRequest(t, c, http.MethodPost, "/usage/import", importBody(t, []usage.Event{good, bad}))
		if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), `"invalid_request"`) {
			t.Errorf("%s: %d %s, want 400 invalid_request", name, rec.Code, rec.Body)
		}
	}
	if exp := usageMgmtRequest(t, c, http.MethodGet, "/usage/export", nil); exp.Body.Len() != 0 {
		t.Errorf("a refused import wrote records: %s", exp.Body)
	}
}

func TestUsageImportRouteRefusesBodiesThatAreNotARecordList(t *testing.T) {
	c := startTestCoreWithUsage(t, nil)
	for name, body := range map[string]string{"not JSON": "nope", "a bare list": `[{"model":"m"}]`} {
		rec := usageMgmtRequest(t, c, http.MethodPost, "/usage/import", []byte(body))
		if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), `"invalid_request"`) {
			t.Errorf("%s: %d %s, want 400 invalid_request", name, rec.Code, rec.Body)
		}
	}
}

func TestUsageImportRouteTakesAThousandRecordsAndRefusesMore(t *testing.T) {
	ts := time.Now().UTC().AddDate(0, 0, -1).Truncate(time.Second)
	c := startTestCoreWithUsage(t, nil)
	batch := func(n int) []byte {
		events := make([]usage.Event, n)
		for i := range events {
			events[i] = transferRouteRecord(ts.Add(time.Duration(i)*time.Millisecond), "m", int64(i), 1)
			events[i].LatencyMS = int64(i)
		}
		return importBody(t, events)
	}
	if rec := usageMgmtRequest(t, c, http.MethodPost, "/usage/import", batch(1001)); rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "1000") {
		t.Errorf("1001 records: %d %s, want 400 naming the limit", rec.Code, rec.Body)
	}
	if exp := usageMgmtRequest(t, c, http.MethodGet, "/usage/export", nil); exp.Body.Len() != 0 {
		t.Errorf("the refused batch wrote records")
	}
	rec := usageMgmtRequest(t, c, http.MethodPost, "/usage/import", batch(1000))
	var res management.UsageImported
	if err := json.Unmarshal(rec.Body.Bytes(), &res); rec.Code != http.StatusOK || err != nil || res.Imported != 1000 {
		t.Errorf("1000 records: %d %s, want 1000 imported", rec.Code, rec.Body)
	}
}

func TestUsageImportRouteRefusesABodyOver16MiB(t *testing.T) {
	c := startTestCoreWithUsage(t, nil)
	rec := usageMgmtRequest(t, c, http.MethodPost, "/usage/import", bytes.Repeat([]byte(" "), 16<<20+1))
	if rec.Code != http.StatusRequestEntityTooLarge || !strings.Contains(rec.Body.String(), "invalid_request") {
		t.Errorf("oversized body: %d %.200s, want 413", rec.Code, rec.Body)
	}
}

func TestUsageImportRouteAnswers409WhenUsageIsKeptInMemoryOnly(t *testing.T) {
	c := startTestCoreWithUsage(t, nil)
	_ = c.usage.Close()
	memory, err := usage.Open(usage.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { memory.Close() })
	c.usage = memory
	event := transferRouteRecord(time.Now().UTC().AddDate(0, 0, -1), "m", 1, 1)
	rec := usageMgmtRequest(t, c, http.MethodPost, "/usage/import", importBody(t, []usage.Event{event}))
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), `"unsupported"`) {
		t.Errorf("memory-only import: %d %s, want 409 unsupported", rec.Code, rec.Body)
	}
	memory.Add(event)
	if exp := usageMgmtRequest(t, c, http.MethodGet, "/usage/export", nil); exp.Code != http.StatusOK || strings.Count(exp.Body.String(), "\n") != 1 {
		t.Errorf("memory-only export: %d %q", exp.Code, exp.Body)
	}
}

func TestUsageExportJSONFormatAndErrorCodeFilter(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	c := startTestCoreWithUsage(t, nil)
	okEvent := transferRouteRecord(now.AddDate(0, 0, -2), "m-ok", 100, 1.0)
	authEvent := transferRouteRecord(now.AddDate(0, 0, -1), "m-auth", 200, 0.5)
	authEvent.Failed = true
	authEvent.ErrorCode = "auth"
	permEvent := transferRouteRecord(now.AddDate(0, 0, -1).Add(time.Minute), "m-perm", 300, 0.25)
	permEvent.Failed = true
	permEvent.ErrorCode = "permission"
	rateEvent := transferRouteRecord(now.AddDate(0, 0, -1).Add(2*time.Minute), "m-rate", 400, 0.1)
	rateEvent.Failed = true
	rateEvent.ErrorCode = "rate_limit"

	if rec := usageMgmtRequest(t, c, http.MethodPost, "/usage/import", importBody(t, []usage.Event{okEvent, authEvent, permEvent, rateEvent})); rec.Code != http.StatusOK {
		t.Fatalf("import: %d %s", rec.Code, rec.Body)
	}

	parseJSONL := func(body string) []usage.Event {
		t.Helper()
		var out []usage.Event
		for line := range strings.SplitSeq(strings.TrimSuffix(body, "\n"), "\n") {
			if line == "" {
				continue
			}
			var e usage.Event
			if err := json.Unmarshal([]byte(line), &e); err != nil {
				t.Fatalf("unmarshal jsonl %q: %v", line, err)
			}
			out = append(out, e)
		}
		return out
	}

	expDefault := usageMgmtRequest(t, c, http.MethodGet, "/usage/export", nil)
	expJSONL := usageMgmtRequest(t, c, http.MethodGet, "/usage/export?format=jsonl", nil)
	expJSON := usageMgmtRequest(t, c, http.MethodGet, "/usage/export?format=json", nil)
	if expDefault.Code != http.StatusOK || expDefault.Header().Get("Content-Type") != "application/x-ndjson" {
		t.Fatalf("default export: status %d ct %q", expDefault.Code, expDefault.Header().Get("Content-Type"))
	}
	if expJSONL.Code != http.StatusOK || expJSONL.Header().Get("Content-Type") != "application/x-ndjson" {
		t.Fatalf("jsonl export: status %d ct %q", expJSONL.Code, expJSONL.Header().Get("Content-Type"))
	}
	if expJSON.Code != http.StatusOK || expJSON.Header().Get("Content-Type") != "application/json" {
		t.Fatalf("json export: status %d ct %q body=%s", expJSON.Code, expJSON.Header().Get("Content-Type"), expJSON.Body)
	}
	if expDefault.Body.String() != expJSONL.Body.String() {
		t.Fatalf("format=jsonl differed from default export")
	}

	wantEvents := parseJSONL(expDefault.Body.String())
	var gotJSON management.UsageImport
	if err := json.Unmarshal(expJSON.Body.Bytes(), &gotJSON); err != nil {
		t.Fatalf("unmarshal json export %s: %v", expJSON.Body, err)
	}
	if !reflect.DeepEqual(gotJSON.Events, wantEvents) {
		t.Fatalf("format=json events differ from jsonl:\ngot:  %+v\nwant: %+v", gotJSON.Events, wantEvents)
	}

	filteredJSONL := usageMgmtRequest(t, c, http.MethodGet, "/usage/export?error_code=,auth,,permission,", nil)
	filteredJSON := usageMgmtRequest(t, c, http.MethodGet, "/usage/export?format=json&error_code=auth,permission", nil)
	if filteredJSONL.Code != http.StatusOK || filteredJSON.Code != http.StatusOK {
		t.Fatalf("filtered export: jsonl=%d json=%d", filteredJSONL.Code, filteredJSON.Code)
	}
	filteredWant := parseJSONL(filteredJSONL.Body.String())
	var filteredGot management.UsageImport
	if err := json.Unmarshal(filteredJSON.Body.Bytes(), &filteredGot); err != nil {
		t.Fatalf("unmarshal filtered json %s: %v", filteredJSON.Body, err)
	}
	if len(filteredWant) != 2 || filteredWant[0].Model != "m-auth" || filteredWant[1].Model != "m-perm" || !reflect.DeepEqual(filteredGot.Events, filteredWant) {
		t.Fatalf("filtered export mismatch: jsonl=%+v json=%+v", filteredWant, filteredGot.Events)
	}

	emptyJSON := usageMgmtRequest(t, c, http.MethodGet, "/usage/export?format=json&error_code=quota", nil)
	if emptyJSON.Code != http.StatusOK || emptyJSON.Header().Get("Content-Type") != "application/json" {
		t.Fatalf("empty json export: status %d ct %q body=%s", emptyJSON.Code, emptyJSON.Header().Get("Content-Type"), emptyJSON.Body)
	}
	var emptyParsed management.UsageImport
	if err := json.Unmarshal(emptyJSON.Body.Bytes(), &emptyParsed); err != nil || emptyParsed.Events == nil || len(emptyParsed.Events) != 0 {
		t.Fatalf("empty json export %q (%v), want empty non-nil events slice", emptyJSON.Body, err)
	}

	reimport := usageMgmtRequest(t, c, http.MethodPost, "/usage/import", expJSON.Body.Bytes())
	var dup management.UsageImported
	if err := json.Unmarshal(reimport.Body.Bytes(), &dup); reimport.Code != http.StatusOK || err != nil || dup != (usage.ImportResult{Duplicates: 4}) {
		t.Fatalf("re-import of format=json body: status %d body=%s err=%v", reimport.Code, reimport.Body, err)
	}

	bad := usageMgmtRequest(t, c, http.MethodGet, "/usage/export?format=csv", nil)
	if bad.Code != http.StatusBadRequest || !strings.Contains(bad.Body.String(), `"invalid_request"`) ||
		!strings.Contains(bad.Body.String(), "jsonl") || !strings.Contains(bad.Body.String(), "json") {
		t.Fatalf("bad format: status %d body=%s, want 400 invalid_request naming jsonl and json", bad.Code, bad.Body)
	}
}
