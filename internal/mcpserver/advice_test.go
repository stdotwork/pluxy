package mcpserver

import (
	"strings"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/management"
	"github.com/stdotwork/pluxy/sdk/llm"
)

func TestModelAdvice(t *testing.T) {
	srv := fakeCore(t)
	got := exchange(t, "k", srv, callLine(1, "recommend_model", "{}"), callLine(2, "recommend_model", `{"model":"nope"}`), callLine(3, "recommend_model", `{"minutes":-1}`))
	for i, want := range []string{`"account":"work"`, "No available route", "minutes must be"} {
		if text := resultOf(t, got[i]).Content[0].Text; !strings.Contains(text, want) {
			t.Errorf("%s missing %s", text, want)
		}
	}
}

func TestForecast(t *testing.T) {
	now := time.Date(2026, 12, 26, 10, 0, 0, 0, time.UTC)
	reading := func(age time.Duration, pct float64, reset time.Duration) management.QuotaReply {
		return management.QuotaReply{FetchedAt: now.Add(-age), Quota: &llm.Quota{Limits: []llm.QuotaLimit{{ID: "week", UsedPercent: &pct, ResetsAt: now.Add(reset).Unix()}}}}
	}
	for _, tc := range []struct {
		name      string
		old, last management.QuotaReply
		want      string
	}{
		{"enough", reading(time.Hour, 40, 2*time.Hour), reading(0, 50, 2*time.Hour), "low"},
		{"soon", reading(time.Hour, 40, 2*time.Hour), reading(0, 80, 2*time.Hour), "high"},
		{"stale", reading(time.Hour, 40, 2*time.Hour), reading(time.Hour/2, 80, 2*time.Hour), "unknown"},
		{"flat", reading(time.Hour, 40, 2*time.Hour), reading(0, 40, 2*time.Hour), "unknown"},
		{"reset", reading(time.Hour, 40, time.Minute), reading(0, 80, time.Minute), "unknown"},
		{"different window", reading(time.Hour, 40, time.Hour), reading(0, 80, 2*time.Hour), "unknown"},
	} {
		got := forecast([]management.QuotaReply{tc.old, tc.last}, "m", now, time.Hour)
		if got.Risk != tc.want {
			t.Errorf("%s: %+v", tc.name, got)
		}
	}
}
