package core

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/internal/usage"
	"github.com/stdotwork/pluxy/management"
)

func BenchmarkManageUsageBusyWeek(b *testing.B) {
	today := time.Now().UTC().Truncate(24 * time.Hour)
	const perDay = 3600
	c := startTestCoreWithUsage(b, func(dir string) {
		var seq uint64
		for d := 6; d >= 0; d-- {
			day := today.AddDate(0, 0, -d)
			span, n := 24*time.Hour, perDay
			if d == 0 {
				span, n = time.Since(today).Truncate(time.Hour), perDay/3
			}
			events := make([]usage.Event, n)
			for i := range events {
				seq++
				device := i % 8
				account := (i/8 + device*5) % 24
				input, output := int64(3000+i), int64(100+i%300)
				total := input + output
				cost := float64(i%15) / 1024
				events[i] = usage.Event{
					Seq: seq, Timestamp: day.Add(span * time.Duration(i) / time.Duration(n)),
					Endpoint: "/v1/responses", Model: fmt.Sprintf("gpt-demo-%d", i/11%3),
					Provider: fmt.Sprintf("test/provider-%d", account/12), Account: fmt.Sprintf("acct-%d", account),
					Device: fmt.Sprintf("device-%d", device), DeviceName: fmt.Sprintf("laptop-%d", device),
					KeyID: fmt.Sprintf("key-%d", device*2+i/31%2), Failed: i%37 == 0,
					LatencyMS: int64(100 + i%500), Tokens: usage.Tokens{Input: &input, Output: &output, Total: &total}, CostUSD: &cost,
				}
			}
			writeRawUsageDay(b, dir, day, events)
		}
	})
	c.usage.SetLimits(usage.DefaultMaxEvents, 7*24*time.Hour)
	server := httptest.NewServer(c.Management())
	defer server.Close()
	for _, tc := range []struct {
		name, query string
		days        int
	}{
		{"Usage", "bucket=24h&zone=UTC&split=key&flows=true&clock=true", 6},
		{"OverviewTrend", "bucket=1h&split=key", 1},
		{"OverviewFlows", "flows=true", 0},
	} {
		b.Run(tc.name, func(b *testing.B) {
			path := "/usage?since=" + today.AddDate(0, 0, -tc.days).Format(time.RFC3339) + "&" + tc.query
			req, err := http.NewRequest(http.MethodGet, server.URL+management.Prefix+path, nil)
			if err != nil {
				b.Fatal(err)
			}
			req.Header.Set("Authorization", "Bearer fake-management-key")
			var buf bytes.Buffer
			read := func() {
				resp, err := server.Client().Do(req)
				if err != nil {
					b.Fatal(err)
				}
				defer resp.Body.Close()
				buf.Reset()
				if _, err := io.Copy(&buf, resp.Body); err != nil || resp.StatusCode != http.StatusOK {
					b.Fatalf("%s: status %d, err %v", path, resp.StatusCode, err)
				}
			}
			read()
			var warm management.UsageReply
			if err := json.Unmarshal(buf.Bytes(), &warm); err != nil || warm.Requests != int64(tc.days*perDay+perDay/3) || len(warm.Accounts) != 24 || len(warm.Devices) != 8 {
				b.Fatalf("%s: requests %d, accounts %d, devices %d, err %v", path, warm.Requests, len(warm.Accounts), len(warm.Devices), err)
			}
			b.ReportAllocs()
			for b.Loop() {
				read()
			}
		})
	}
}
