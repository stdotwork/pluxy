package mcpserver

import (
	"fmt"
	"net/http"
	"net/http/httptest"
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

func TestModelAdviceRanksOnlyRecentQuota(t *testing.T) {
	now := time.Date(2026, 12, 26, 10, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name          string
		readAt, reset time.Time
		want          string
	}{
		{"future", now.Add(time.Second), now.Add(time.Hour), "current"},
		{"stale", now.Add(-16 * time.Minute), now.Add(time.Hour), "current"},
		{"reset", now, now, "current"},
		{"recent", now.Add(-15 * time.Minute), now.Add(time.Hour), "higher"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == management.Prefix+"/models" {
					w.Write([]byte(`{"models":[{"id":"higher","chat":true},{"id":"current","chat":true}]}`))
					return
				}
				model := r.URL.Query().Get("model")
				left, read, reset := 90, tc.readAt, tc.reset
				if model == "current" {
					left, read, reset = 30, now, now.Add(time.Hour)
				}
				fmt.Fprintf(w, `{"order":[{"id":%q,"quota":{"left_percent":%d,"read_at":%q,"resets_at":%q}}]}`, model, left, read.Format(time.RFC3339), reset.Format(time.RFC3339))
			}))
			defer srv.Close()
			s := serverFor(srv, "k")
			s.Now = func() time.Time { return now }
			got := exchangeWith(t, s, callLine(1, "recommend_model", "{}"))
			if text := resultOf(t, got[0]).Content[0].Text; !strings.Contains(text, `"model":"`+tc.want+`"`) {
				t.Errorf("want %s, got %s", tc.want, text)
			}
		})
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
		{"future", reading(time.Hour, 40, 2*time.Hour), reading(-time.Minute, 80, 2*time.Hour), "unknown"},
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

func TestFailureScope(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v0/management/usage/events" || r.URL.RawQuery != "account=main&before=0&failed=true&limit=1&model=one%2Btwo&provider=demo%2Fcodex&since=5m" {
			t.Errorf("wrong scope: %s", r.URL)
		}
		w.Write([]byte(`{"enabled":true,"events":[{"id":"first","model":"one+two","status":429,"client_ip":"private"}]}`))
	}))
	defer srv.Close()
	got := exchange(t, "k", srv, callLine(1, "last_failure", `{"account":"main","model":"one+two","provider":"demo/codex","since":"5m"}`), callLine(2, "last_failure", `{"model":42}`), callLine(3, "recent_requests", `{"failed":"yes"}`), callLine(4, "pause_account", `{"account":"main","minutes":30}`))
	text := resultOf(t, got[0]).Content[0].Text
	if !strings.Contains(text, "first") || strings.Contains(text, "private") {
		t.Error(text)
	}
	for _, r := range got[1:] {
		if !resultOf(t, r).IsError {
			t.Errorf("accepted invalid arguments: %v", r)
		}
	}
}
