package main

import (
	"context"
	"net/http"
	"os"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
	"github.com/stdotwork/pluxy/next/sdk"
)

func TestDailyResetIsMidnightPacific(t *testing.T) {
	for _, tc := range []struct{ now, want string }{
		{"2026-12-11T10:00:00Z", "2026-12-12T08:00:00Z"},
		{"2026-12-11T07:59:59Z", "2026-12-11T08:00:00Z"},
		{"2026-07-01T06:30:00Z", "2026-07-01T07:00:00Z"},
		{"2026-03-08T09:30:00Z", "2026-03-09T07:00:00Z"},
		{"2026-11-01T06:30:00Z", "2026-11-01T07:00:00Z"},
		{"2026-11-01T07:30:00Z", "2026-11-02T08:00:00Z"},
	} {
		now, _ := time.Parse(time.RFC3339, tc.now)
		if got := dailyReset(now).UTC().Format(time.RFC3339); got != tc.want {
			t.Errorf("dailyReset(%s) = %s, want %s", tc.now, got, tc.want)
		}
	}
}

func TestDailyQuota429CoolsUntilReset(t *testing.T) {
	recorded, err := os.ReadFile("testdata/per-day-429.json")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name string
		body []byte
	}{
		{"generateContent per-day quotaId with a 34s retryDelay", recorded},
		{"Interactions quota_exceeded", []byte(`{"error":{"code":"quota_exceeded","message":"You have exceeded your daily quota."}}`)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			id := "daily-" + tc.name
			ctx := withAccountID(context.Background(), id)
			before := time.Now()
			e := statusError(ctx, http.StatusTooManyRequests, http.Header{}, tc.body, "gemini-2.5-pro", "")
			reset := dailyReset(before)
			if e.Code != llm.CodeQuota || e.QuotaWindowMinutes != 24*60 {
				t.Fatalf("code %q window %d, want quota over 1440 minutes", e.Code, e.QuotaWindowMinutes)
			}
			if until := before.Add(time.Duration(e.RetryAfterMS) * time.Millisecond); until.Before(reset.Add(-2*time.Second)) || until.After(reset.Add(2*time.Second)) {
				t.Errorf("retry after %dms ends %s, want the daily reset %s", e.RetryAfterMS, until, reset)
			}
			q, err := quota(context.Background(), sdk.QuotaCall{ID: "q", Account: protocol.Account{ID: id, Settings: []byte(`{}`)}})
			if err != nil {
				t.Fatal(err)
			}
			if len(q.Limits) != 1 {
				t.Fatalf("limits = %+v, want one", q.Limits)
			}
			l := q.Limits[0]
			if l.WindowSeconds != 86400 || l.ResetsAt != reset.Unix() || l.Remaining == nil || *l.Remaining != 0 {
				t.Errorf("limit %+v, want a used-up day window resetting at %d", l, reset.Unix())
			}
		})
	}
}

func TestPerMinute429KeepsGoogleDelay(t *testing.T) {
	body := []byte(`{"error":{"code":429,"status":"RESOURCE_EXHAUSTED","details":[{"@type":"type.googleapis.com/google.rpc.QuotaFailure","violations":[{"quotaId":"GenerateRequestsPerMinutePerProjectPerModel-FreeTier"}]},{"@type":"type.googleapis.com/google.rpc.RetryInfo","retryDelay":"12s"}]}}`)
	e := statusError(context.Background(), http.StatusTooManyRequests, http.Header{}, body, "gemini-2.5-pro", "")
	if e.RetryAfterMS != 12000 || e.QuotaWindowMinutes != 0 {
		t.Errorf("retry after %dms window %d, want 12000ms and no window", e.RetryAfterMS, e.QuotaWindowMinutes)
	}
}
