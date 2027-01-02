package core

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/internal/usage"
	"github.com/stdotwork/pluxy/management"
	"github.com/stdotwork/pluxy/sdk/llm"
)

func writeRawUsageDay(t testing.TB, usageDir string, day time.Time, events []usage.Event) {
	t.Helper()
	if err := os.MkdirAll(usageDir, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(usageDir, day.UTC().Format("2006-01-02")+".jsonl")
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	type row struct {
		V int `json:"v"`
		usage.Event
	}
	for _, ev := range events {
		b, err := json.Marshal(row{V: 1, Event: ev})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.Write(append(b, '\n')); err != nil {
			t.Fatal(err)
		}
	}
}

func startTestCoreWithUsage(t testing.TB, setup func(usageDir string)) *Core {
	t.Helper()
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.json")
	if err := os.WriteFile(cfgPath, []byte(`{"listen":"127.0.0.1:0","client_keys":["fake-client-key-1"],"management_key":"fake-management-key"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if setup != nil {
		setup(UsageDir(cfgPath))
	}
	c, err := Start(Options{ConfigPath: cfgPath, SafeMode: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Stop)
	return c
}

func callUsageMgmt(t testing.TB, c *Core, path string, out any) (int, []byte) {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, management.Prefix+path, nil)
	req.RemoteAddr = "127.0.0.1:12345"
	req.Header.Set("Authorization", "Bearer fake-management-key")
	rec := httptest.NewRecorder()
	c.Management().ServeHTTP(rec, req)
	if out != nil && rec.Code == http.StatusOK {
		if err := json.Unmarshal(rec.Body.Bytes(), out); err != nil {
			t.Fatalf("%s: unmarshal %s: %v", path, rec.Body.String(), err)
		}
	}
	return rec.Code, rec.Body.Bytes()
}

func TestManageUsageRangesByKeyAndBefore(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Hour)
	fiveDaysAgo := now.Add(-5 * 24 * time.Hour)
	tenDaysAgo := now.Add(-10 * 24 * time.Hour)

	c := startTestCoreWithUsage(t, func(usageDir string) {
		in10 := int64(10)
		out5 := int64(5)
		tot15 := int64(15)
		writeRawUsageDay(t, usageDir, tenDaysAgo, []usage.Event{
			{
				Seq: 1, Timestamp: tenDaysAgo, Endpoint: "/v1/chat/completions", Model: "m-alpha",
				Provider: "p/a", Account: "acct-1", KeyID: "key-1", LatencyMS: 100,
				Tokens: usage.Tokens{Input: &in10, Output: &out5, Total: &tot15},
			},
		})
		writeRawUsageDay(t, usageDir, fiveDaysAgo, []usage.Event{
			{
				Seq: 2, Timestamp: fiveDaysAgo, Endpoint: "/v1/chat/completions", Model: "m-beta",
				Provider: "p/b", Account: "acct-2", KeyID: "key-2", Failed: true, LatencyMS: 200,
				Tokens: usage.TokensOf(&llm.Usage{InputTokens: &in10, OutputTokens: &out5}),
			},
		})
	})

	for i := range 3 {
		c.usage.Add(usage.Event{
			Timestamp: now.Add(time.Duration(i) * time.Minute),
			Model:     fmt.Sprintf("today-%d", i),
			Provider:  "p/a",
			Account:   "acct-1",
			KeyID:     "key-1",
		})
	}

	var reply map[string]any
	code, raw := callUsageMgmt(t, c, "/usage?since=30d&by=account", &reply)
	if code != http.StatusOK {
		t.Fatalf("GET /usage?since=30d&by=account: status %d: %s", code, raw)
	}
	if int(reply["total_requests"].(float64)) != 5 {
		t.Fatalf("total_requests = %v, want 5; body=%s", reply["total_requests"], raw)
	}
	if reply["by"] != "account" {
		t.Fatalf("by = %v, want account; body=%s", reply["by"], raw)
	}
	breakdown, _ := reply["breakdown"].([]any)
	if len(breakdown) != 2 {
		t.Fatalf("breakdown len = %d, want 2: %s", len(breakdown), raw)
	}
	if int(reply["bucket_seconds"].(float64)) != 86400 {
		t.Fatalf("bucket_seconds = %v, want 86400 for 30d range", reply["bucket_seconds"])
	}

	var keyFiltered management.UsageReply
	code, raw = callUsageMgmt(t, c, "/usage?since=30d&key=key-2", &keyFiltered)
	if code != http.StatusOK || keyFiltered.Requests != 1 || len(keyFiltered.Keys) != 1 || keyFiltered.Keys[0].Name != "key-2" {
		t.Fatalf("GET /usage?since=30d&key=key-2: code=%d body=%s", code, raw)
	}

	var twoDay management.UsageReply
	code, raw = callUsageMgmt(t, c, "/usage?since=2d", &twoDay)
	if code != http.StatusOK || twoDay.BucketSeconds != 3600 {
		t.Fatalf("GET /usage?since=2d: code=%d bucket_seconds=%d body=%s", code, twoDay.BucketSeconds, raw)
	}

	var detailed management.UsageReply
	code, raw = callUsageMgmt(t, c, "/usage?since=30d&split=key&flows=true", &detailed)
	if code != http.StatusOK || len(detailed.Split) != len(detailed.Keys) || len(detailed.Flows) == 0 {
		t.Fatalf("GET /usage?split=key&flows=true: code=%d body=%s", code, raw)
	}

	var local management.UsageReply
	code, raw = callUsageMgmt(t, c, "/usage?since=30d&bucket=24h&zone=Asia/Tokyo&clock=true", &local)
	if code != http.StatusOK || len(local.Clock) == 0 || local.Series[0].Start.Hour() != 15 {
		t.Fatalf("GET /usage?zone=Asia/Tokyo&clock=true: code=%d body=%s", code, raw)
	}

	for _, bad := range []string{"/usage?by=bogus", "/usage?split=bogus", "/usage?flows=maybe", "/usage?clock=maybe", "/usage?zone=Nowhere/Land", "/usage?zone=Local", "/usage?weekday=1", "/usage/events?weekday=7&hour=1", "/usage?since=0d", "/usage?key=a&key_id=b", "/usage/events?after=1&before=5", "/usage/events?before=bad"} {
		code, _ := callUsageMgmt(t, c, bad, nil)
		if code != http.StatusBadRequest {
			t.Errorf("%s: status %d, want 400", bad, code)
		}
	}

	var page1 management.UsageEventsReply
	code, raw = callUsageMgmt(t, c, "/usage/events?before=0&limit=2", &page1)
	if code != http.StatusOK || len(page1.Events) != 2 || !page1.More ||
		page1.Events[0].Model != "today-2" || page1.Events[1].Model != "today-1" || page1.Next != page1.Events[1].Seq {
		t.Fatalf("GET /usage/events?before=0&limit=2: code=%d page=%+v body=%s", code, page1, raw)
	}
	var page2 management.UsageEventsReply
	code, raw = callUsageMgmt(t, c, fmt.Sprintf("/usage/events?before=%d&limit=2", page1.Next), &page2)
	if code != http.StatusOK || len(page2.Events) != 2 || !page2.More || page2.Events[0].Model != "today-0" || page2.Events[1].Model != "m-beta" {
		t.Fatalf("GET /usage/events?before=%d&limit=2: code=%d page=%+v body=%s", page1.Next, code, page2, raw)
	}
}

func TestManageUsageWithoutGroups(t *testing.T) {
	today := time.Now().UTC().Truncate(24 * time.Hour)
	day := today.AddDate(0, 0, -2)
	e := usage.Event{
		Seq: 1, Timestamp: day.Add(18*time.Hour + 29*time.Minute), Model: "m", Provider: "p/a",
		Account: "a", KeyID: "k", Device: "d", DeviceName: "laptop",
	}
	c := startTestCoreWithUsage(t, func(dir string) {
		writeRawUsageDay(t, dir, day, []usage.Event{e})
	})
	e.Timestamp, e.Failed = today, true
	c.usage.Add(e)
	e.Device, e.DeviceName = "other", "desk"
	c.usage.Add(e)
	read := func(path string) management.UsageReply {
		t.Helper()
		var got management.UsageReply
		if code, raw := callUsageMgmt(t, c, path, &got); code != http.StatusOK {
			t.Fatalf("%s: %d %s", path, code, raw)
		}
		return got
	}
	since := day.Add(-5*time.Hour - 30*time.Minute).Format(time.RFC3339)
	for _, tc := range []struct {
		query    string
		requests int64
	}{
		{"since=" + since + "&bucket=24h&zone=Asia/Kolkata&day_basis=local", 2},
		{"since=" + today.Format(time.RFC3339) + "&bucket=5m&buckets=288", 1},
	} {
		path := "/usage?device=d&flows=true&clock=true&" + tc.query
		full := read(path)
		if full.Requests != tc.requests || full.Failure != 1 || len(full.Flows) != 1 || len(full.Clock) == 0 ||
			len(full.Devices) != 1 || full.Devices[0].Label != "laptop" {
			t.Fatalf("%s: requests %d, failed %d, devices %+v", path, full.Requests, full.Failure, full.Devices)
		}
		if got := read(path + "&groups=true"); !reflect.DeepEqual(got, full) {
			t.Fatal("explicit groups changed the default reply")
		}
		for _, group := range []*[]usage.Group{&full.Models, &full.Providers, &full.Accounts, &full.Keys, &full.Devices} {
			if len(*group) != 1 {
				t.Fatalf("%s: expected one entry per group, got %v", path, *group)
			}
			*group = []usage.Group{}
		}
		if got := read(path + "&groups=false"); !reflect.DeepEqual(got, full) {
			t.Errorf("%s: expected only groups to change, got %+v", path, got.Summary)
		}
	}
	for _, bad := range []string{"groups=maybe", "groups=false&by=model", "groups=false&split=device"} {
		if code, _ := callUsageMgmt(t, c, "/usage?"+bad, nil); code != http.StatusBadRequest {
			t.Errorf("%s: got %d, want 400", bad, code)
		}
	}
}

func TestUsageClockOpensTheRequestsCountedInAnHour(t *testing.T) {
	day := time.Now().UTC().Truncate(24*time.Hour).AddDate(0, 0, -5)
	c := startTestCoreWithUsage(t, func(dir string) {
		writeRawUsageDay(t, dir, day, []usage.Event{
			{Seq: 1, ID: "previous", Timestamp: day.Add(19*time.Hour - time.Minute)},
			{Seq: 2, ID: "start", Timestamp: day.Add(19 * time.Hour)},
			{Seq: 3, ID: "end", Timestamp: day.Add(20*time.Hour - time.Nanosecond)},
			{Seq: 4, ID: "next", Timestamp: day.Add(20 * time.Hour)},
		})
	})
	var summary management.UsageReply
	code, raw := callUsageMgmt(t, c, "/usage?clock=true&zone=Asia/Kathmandu&since=7d&bucket=24h", &summary)
	weekday := int(day.AddDate(0, 0, 1).Weekday())
	if code != http.StatusOK || summary.ClockBasis != "utc_hour" || !slices.Contains(summary.Clock, usage.ClockHour{Weekday: weekday, Hour: 0, Requests: 2}) {
		t.Fatalf("midnight in Kathmandu: %d %s", code, raw)
	}
	path := fmt.Sprintf("/usage/events?zone=Asia/Kathmandu&weekday=%d&hour=0&limit=1", weekday)
	for _, bad := range []string{"/usage/events?hour_basis=utc_hour", path + "&hour_basis=invalid"} {
		if code, _ := callUsageMgmt(t, c, bad, nil); code != http.StatusBadRequest {
			t.Errorf("%s: status %d, want 400", bad, code)
		}
	}
	for _, tc := range []struct {
		query string
		want  []string
	}{
		{"", []string{"start", "previous"}},
		{"&hour_basis=utc_hour", []string{"end", "start"}},
	} {
		var ids []string
		var before uint64
		for range len(tc.want) + 1 {
			var page management.UsageEventsReply
			code, raw = callUsageMgmt(t, c, fmt.Sprintf("%s%s&before=%d", path, tc.query, before), &page)
			if code != http.StatusOK || len(page.Events) != 1 {
				t.Fatalf("page before %d: %d %s", before, code, raw)
			}
			ids = append(ids, page.Events[0].ID)
			if !page.More {
				break
			}
			before = page.Next
		}
		if !slices.Equal(ids, tc.want) {
			t.Errorf("%s opened %v, want %v", path+tc.query, ids, tc.want)
		}
	}
}

func TestManageUsageErrorCodeFilter(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	c := startTestCoreWithUsage(t, nil)
	c.usage.Add(usage.Event{Timestamp: now, Model: "m-ok"})
	c.usage.Add(usage.Event{Timestamp: now.Add(time.Second), Model: "m-auth", Failed: true, ErrorCode: "auth"})
	c.usage.Add(usage.Event{Timestamp: now.Add(2 * time.Second), Model: "m-perm", Failed: true, ErrorCode: "permission"})
	c.usage.Add(usage.Event{Timestamp: now.Add(3 * time.Second), Model: "m-custom", Failed: true, ErrorCode: "pkg_custom"})

	modelsOf := func(path string) []string {
		t.Helper()
		var reply management.UsageEventsReply
		code, raw := callUsageMgmt(t, c, path, &reply)
		if code != http.StatusOK {
			t.Fatalf("GET %s: status %d: %s", path, code, raw)
		}
		var out []string
		for _, e := range reply.Events {
			out = append(out, e.Model)
		}
		return out
	}

	if got := fmt.Sprint(modelsOf("/usage/events?error_code=auth")); got != "[m-auth]" {
		t.Fatalf("single error_code: got %s, want [m-auth]", got)
	}
	if got := fmt.Sprint(modelsOf("/usage/events?error_code=auth,permission")); got != "[m-auth m-perm]" {
		t.Fatalf("multiple error_code: got %s, want [m-auth m-perm]", got)
	}
	if got := fmt.Sprint(modelsOf("/usage/events?error_code=,auth,,pkg_custom,")); got != "[m-auth m-custom]" {
		t.Fatalf("empty pieces: got %s, want [m-auth m-custom]", got)
	}
	if got := fmt.Sprint(modelsOf("/usage/events?error_code=,,,")); got != "[m-ok m-auth m-perm m-custom]" {
		t.Fatalf("only commas: got %s, want all events", got)
	}
	if got := modelsOf("/usage/events?error_code=AUTH"); len(got) != 0 {
		t.Fatalf("case mismatch: got %v, want empty", got)
	}
	if got := modelsOf("/usage/events?error_code=quota"); len(got) != 0 {
		t.Fatalf("no match: got %v, want empty", got)
	}

	code, raw := callUsageMgmt(t, c, "/usage?error_code=x", nil)
	if code != http.StatusBadRequest {
		t.Fatalf("GET /usage?error_code=x: status %d, want 400: %s", code, raw)
	}
	var errBody struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(raw, &errBody); err != nil {
		t.Fatalf("GET /usage?error_code=x: unmarshal %s: %v", raw, err)
	}
	wantMsg := "error_code filters the request list (usage/events and usage/export), not the totals"
	if errBody.Error.Code != "invalid_request" || errBody.Error.Message != wantMsg {
		t.Fatalf("GET /usage?error_code=x: got code=%q message=%q, want invalid_request / %q", errBody.Error.Code, errBody.Error.Message, wantMsg)
	}

	code, raw = callUsageMgmt(t, c, "/usage?error_code=,,", nil)
	if code != http.StatusOK || !strings.Contains(string(raw), `"total_requests":4`) {
		t.Fatalf("GET /usage?error_code=,,: status %d: %s", code, raw)
	}
}

func TestManageUsageMinWaitFiltersTheListOnly(t *testing.T) {
	c := startTestCoreWithUsage(t, nil)
	now := time.Now().UTC()
	c.usage.Add(usage.Event{Timestamp: now, Model: "quick", LatencyMS: 900})
	c.usage.Add(usage.Event{Timestamp: now, Model: "slow", LatencyMS: 21_000})
	var reply management.UsageEventsReply
	if code, raw := callUsageMgmt(t, c, "/usage/events?before=0&min_wait_ms=20000", &reply); code != http.StatusOK || len(reply.Events) != 1 || reply.Events[0].Model != "slow" {
		t.Fatalf("status %d: %s", code, raw)
	}
	for _, path := range []string{"/usage?min_wait_ms=20000", "/usage/events?min_wait_ms=soon", "/usage/events?min_wait_ms=0"} {
		if code, raw := callUsageMgmt(t, c, path, nil); code != http.StatusBadRequest {
			t.Errorf("GET %s: status %d, want 400: %s", path, code, raw)
		}
	}
}

func seedMonthUsage5kPerDay(t testing.TB) (*Core, string) {
	t.Helper()
	now := time.Now().UTC().Truncate(time.Hour)
	models := []string{"claude-sonnet", "gpt-5", "gemini-pro", "codex-mini", "haiku"}
	providers := []string{"p/claude", "p/openai", "p/gemini", "p/codex", "p/claude"}
	accounts := []string{"acct-1", "acct-2", "acct-3", "acct-4", "acct-5", "acct-6", "acct-7", "acct-8"}
	keys := []string{"k-1", "k-2", "k-3", "k-4"}
	inTok, outTok, reasTok, cachedTok, cwTok, totTok := int64(120), int64(45), int64(10), int64(30), int64(15), int64(165)

	var cfgPath string
	c := startTestCoreWithUsage(t, func(usageDir string) {
		cfgPath = filepath.Join(filepath.Dir(usageDir), "config.json")
		var seq uint64
		for d := 29; d >= 0; d-- {
			dayStart := now.Truncate(24*time.Hour).AddDate(0, 0, -d)
			evs := make([]usage.Event, 0, 5000)
			for i := range 5000 {
				seq++
				hr := i % 24
				ts := dayStart.Add(time.Duration(hr)*time.Hour + time.Duration(i%60)*time.Second)
				if d == 0 && ts.After(now) {
					ts = dayStart.Add(time.Duration(i%60) * time.Second)
				}
				mIdx := i % len(models)
				evs = append(evs, usage.Event{
					Seq:       seq,
					Timestamp: ts,
					Endpoint:  "/v1/chat/completions",
					Model:     models[mIdx],
					Provider:  providers[mIdx],
					Account:   accounts[i%len(accounts)],
					KeyID:     keys[i%len(keys)],
					Failed:    i%20 == 0,
					LatencyMS: int64(50 + (i % 100)),
					Tokens: usage.Tokens{
						Input:      &inTok,
						Output:     &outTok,
						Reasoning:  &reasTok,
						Cached:     &cachedTok,
						CacheWrite: &cwTok,
						Total:      &totTok,
					},
				})
			}
			writeRawUsageDay(t, usageDir, dayStart, evs)
		}
	})
	return c, cfgPath
}

func TestManageUsage30Days5kPerDayTiming(t *testing.T) {
	c, _ := seedMonthUsage5kPerDay(t)

	var warm management.UsageReply
	code, raw := callUsageMgmt(t, c, "/usage?since=30d&by=account", &warm)
	if code != http.StatusOK || warm.Requests != 150000 || len(warm.Breakdown) != 8 {
		t.Fatalf("warmup GET /usage?since=30d&by=account: code=%d reqs=%d body=%s", code, warm.Requests, raw)
	}

	start := time.Now()
	var reply management.UsageReply
	code, raw = callUsageMgmt(t, c, "/usage?since=30d&by=account", &reply)
	elapsed := time.Since(start)
	if code != http.StatusOK || reply.Requests != 150000 || reply.By != "account" || len(reply.Breakdown) != 8 {
		t.Fatalf("GET /usage?since=30d&by=account: code=%d body=%s", code, raw)
	}
	if elapsed >= time.Second {
		t.Fatalf("GET /usage?since=30d&by=account took %v, want well under 1s", elapsed)
	}
}

func BenchmarkManageUsage30DaysFirstQueryFromRawFiles(b *testing.B) {
	for i := 0; i < b.N; i++ {
		b.StopTimer()
		c, cfgPath := seedMonthUsage5kPerDay(b)
		summaries := filepath.Join(UsageDir(cfgPath), "summary")
		if entries, _ := os.ReadDir(summaries); len(entries) != 0 {
			b.Fatalf("the usage folder already holds %d summary files before the first query", len(entries))
		}
		req := httptest.NewRequest(http.MethodGet, management.Prefix+"/usage?since=30d&by=account", nil)
		req.RemoteAddr = "127.0.0.1:12345"
		req.Header.Set("Authorization", "Bearer fake-management-key")
		rec := httptest.NewRecorder()
		b.StartTimer()
		c.Management().ServeHTTP(rec, req)
		b.StopTimer()
		var reply management.UsageReply
		if err := json.Unmarshal(rec.Body.Bytes(), &reply); rec.Code != http.StatusOK || err != nil || reply.Requests != 150000 {
			b.Fatalf("status %d, requests %d, err %v: %s", rec.Code, reply.Requests, err, rec.Body.String())
		}
		if entries, _ := os.ReadDir(summaries); len(entries) == 0 {
			b.Fatal("the first query built no summary files, so it did not measure building them")
		}
	}
}

func BenchmarkManageUsage30Days5kPerDay(b *testing.B) {
	c, cfgPath := seedMonthUsage5kPerDay(b)

	var warm management.UsageReply
	code, _ := callUsageMgmt(b, c, "/usage?since=30d&by=account", &warm)
	if code != http.StatusOK || warm.Requests != 150000 {
		b.Fatalf("warmup failed: code=%d reqs=%d", code, warm.Requests)
	}

	b.Run("WarmMemorySummaries", func(b *testing.B) {
		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			req := httptest.NewRequest(http.MethodGet, management.Prefix+"/usage?since=30d&by=account", nil)
			req.RemoteAddr = "127.0.0.1:12345"
			req.Header.Set("Authorization", "Bearer fake-management-key")
			rec := httptest.NewRecorder()
			c.Management().ServeHTTP(rec, req)
			if rec.Code != http.StatusOK {
				b.Fatalf("status %d: %s", rec.Code, rec.Body.String())
			}
		}
	})

	b.StopTimer()
	c.Stop()

	b.Run("ColdDiskSummariesAfterRestart", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			b.StopTimer()
			c2, err := Start(Options{ConfigPath: cfgPath, SafeMode: true})
			if err != nil {
				b.Fatal(err)
			}
			req := httptest.NewRequest(http.MethodGet, management.Prefix+"/usage?since=30d&by=account", nil)
			req.RemoteAddr = "127.0.0.1:12345"
			req.Header.Set("Authorization", "Bearer fake-management-key")
			rec := httptest.NewRecorder()
			b.StartTimer()
			c2.Management().ServeHTTP(rec, req)
			b.StopTimer()
			c2.Stop()
			if rec.Code != http.StatusOK {
				b.Fatalf("status %d: %s", rec.Code, rec.Body.String())
			}
		}
	})
}

func TestUsageCalendarDays(t *testing.T) {
	day := time.Now().UTC().Truncate(24*time.Hour).AddDate(0, 0, -3)
	midnight := day.Add(18*time.Hour + 30*time.Minute)
	c := startTestCoreWithUsage(t, func(dir string) {
		writeRawUsageDay(t, dir, day, []usage.Event{
			{Seq: 1, Timestamp: midnight.Add(-time.Nanosecond), Model: "m"},
			{Seq: 2, Timestamp: midnight, Model: "m"},
			{Seq: 3, Timestamp: midnight.Add(15 * time.Minute), Model: "m"},
		})
	})
	start := midnight.AddDate(0, 0, -1).Format(time.RFC3339)
	q := "/usage?zone=Asia/Kolkata&bucket=24h&clock=true&split=model&since=" + start
	var legacy management.UsageReply
	if code, raw := callUsageMgmt(t, c, q, &legacy); code != http.StatusOK || len(legacy.Series) < 2 || legacy.Series[0].Requests != 3 || strings.Contains(string(raw), "day_basis") {
		t.Fatalf("legacy %d %s", code, raw)
	}
	var local management.UsageReply
	code, raw := callUsageMgmt(t, c, q+"&day_basis=local", &local)
	if code != http.StatusOK || local.DayBasis != "local" || local.Requests != 3 || len(local.Series) < 2 ||
		local.Series[0].Requests != 1 || local.Series[1].Requests != 2 || !local.Series[1].Start.Equal(midnight) ||
		len(local.Split) != 1 || !slices.Equal(local.Split[0].Series, local.Series[:2]) ||
		!slices.Equal(local.Clock, legacy.Clock) || local.ClockBasis != "utc_hour" {
		t.Errorf("calendar days %d %s", code, raw)
	}
	for _, bad := range []string{
		q + "&day_basis=unknown", q + "&day_basis=local&buckets=3", q + "&day_basis=local&until=" + start,
		"/usage?day_basis=local&zone=UTC&bucket=24h",
		"/usage?day_basis=local&zone=UTC&bucket=1h&since=7d",
		"/usage?day_basis=local&bucket=24h&since=7d",
		"/usage?day_basis=local&bucket=24h&zone=UTC&since=2000d",
	} {
		if code, _ := callUsageMgmt(t, c, bad, nil); code != http.StatusBadRequest {
			t.Errorf("%s returned %d", bad, code)
		}
	}
}

func TestUsageCalendarLimitWhenMidnightIsSkipped(t *testing.T) {
	c := startTestCoreWithUsage(t, nil)
	path := "/usage?day_basis=local&bucket=24h&zone=America/Santiago&since=2022-09-27T03:00:00Z&until=2026-09-06T04:00:00"
	var local management.UsageReply
	if code, _ := callUsageMgmt(t, c, path+"Z", &local); code != http.StatusOK || len(local.Series) != 1440 {
		t.Errorf("1,440 local dates returned status %d and %d days", code, len(local.Series))
	}
	if code, _ := callUsageMgmt(t, c, path+".000000001Z", nil); code != http.StatusBadRequest {
		t.Errorf("1,441 local dates returned status %d", code)
	}
}

func TestUsageEventsByTrace(t *testing.T) {
	const trace = "20261225004607-4feb0e71520395da"
	const other = "20261225004607-4feb0e71520395db"
	now := time.Now().UTC()
	day := now.AddDate(0, 0, -5)
	c := startTestCoreWithUsage(t, func(dir string) {
		writeRawUsageDay(t, dir, day, []usage.Event{
			{Seq: 1, ID: trace, Timestamp: day, Model: "one", Device: "laptop"},
			{Seq: 2, ID: other, Timestamp: day, Model: "two", Error: trace},
			{ID: trace, Timestamp: day, Model: "imported"},
		})
	})
	c.usage.Add(usage.Event{Timestamp: now, ID: trace, Model: "three", Failed: true})
	c.usage.Add(usage.Event{Timestamp: now, ID: other, Model: "four"})
	for _, tc := range []struct {
		query  string
		models string
		more   bool
	}{
		{"", "[three one]", false},
		{"&before=0&limit=1", "[three]", true},
		{"&before=3&limit=1", "[one]", false},
		{"&device=laptop", "[one]", false},
		{"&failed=true", "[three]", false},
		{"&model=two", "[]", false},
		{"&after=0", "[three]", false},
	} {
		var got struct {
			Trace string `json:"trace"`
			usage.Page
		}
		path := "/usage/events?trace=" + trace + tc.query
		code, body := callUsageMgmt(t, c, path, &got)
		var models []string
		for _, e := range got.Events {
			models = append(models, e.Model)
		}
		if code != http.StatusOK || got.Trace != trace || fmt.Sprint(models) != tc.models || got.More != tc.more || len(got.Events) > 0 && got.Next != got.Events[len(got.Events)-1].Seq {
			t.Errorf("%s: %d %s, want trace and %s, more=%t", path, code, body, tc.models, tc.more)
		}
	}
	for _, bad := range []string{"", "4feb0e71520395da", trace + "1", trace + "&trace=" + other} {
		if code, _ := callUsageMgmt(t, c, "/usage/events?trace="+bad, nil); code != http.StatusBadRequest {
			t.Errorf("trace=%q: %d, want 400", bad, code)
		}
	}
}
