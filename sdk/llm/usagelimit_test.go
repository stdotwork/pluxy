package llm

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestUsageLimitReply(t *testing.T) {
	at := time.Unix(1_800_000_000, 0)
	u := &UsageLimit{Model: "gpt-5", Provider: "codex", ResetsAt: at.Add(2*time.Hour - 300*time.Millisecond), WindowMinutes: 300,
		LastError: "usage_limit_reached: The usage limit has been reached", At: at}
	b, _ := json.Marshal(u.ErrorObject())
	want := `{"code":"model_cooldown","last_upstream_error":"usage_limit_reached: The usage limit has been reached","limit_window_minutes":300,` +
		`"message":"Every codex account for gpt-5 has reached its 5-hour limit. It resets in 2h, at ` + u.ResetsAt.Local().Format("15:04 MST") + `",` +
		`"model":"gpt-5","provider":"codex","reset_seconds":7200,"reset_time":"2h0m0s","resets_at":1800007199,"retryable":false,"type":"usage_limit_reached"}`
	if string(b) != want {
		t.Errorf("body =\n%s\nwant\n%s", b, want)
	}
	if h := u.Headers(); !slices.Equal(h, [][2]string{{"X-Should-Retry", "false"}, {"X-Codex-Primary-Used-Percent", "100"},
		{"X-Codex-Primary-Window-Minutes", "300"}, {"X-Codex-Primary-Reset-At", "1800007199"}}) {
		t.Errorf("headers = %v", h)
	}
	u.WindowMinutes = 7 * 24 * 60
	if h := u.Headers(); len(h) != 4 || h[1][0] != "X-Codex-Secondary-Used-Percent" {
		t.Errorf("a weekly window's headers = %v, want the secondary slot", h)
	}

	bare := &UsageLimit{ResetsAt: at.Add(400 * time.Millisecond), At: at}
	o := bare.ErrorObject()
	for _, k := range []string{"provider", "limit_window_minutes", "last_upstream_error"} {
		if _, ok := o[k]; ok {
			t.Errorf("%s is set without a value: %v", k, o)
		}
	}
	if o["message"] != "Every account has reached its usage limit. It resets in 1s, at "+bare.ResetsAt.Local().Format("15:04 MST") || o["reset_time"] != "1s" || o["reset_seconds"] != int64(1) {
		t.Errorf("bare reply = %v", o)
	}
	if h := bare.Headers(); len(h) != 1 {
		t.Errorf("headers without a window = %v, want only X-Should-Retry", h)
	}
	if d := bare.ResetAfter(); d != time.Second {
		t.Errorf("ResetAfter = %v, want at least a second", d)
	}
}

func TestUsageLimitCountdownRoundsUp(t *testing.T) {
	at := time.Unix(1_800_000_000, 0)
	u := &UsageLimit{ResetsAt: at.Add(1200 * time.Millisecond), At: at}
	o := u.ErrorObject()
	if o["reset_time"] != "2s" || o["reset_seconds"] != int64(2) || u.ResetAfter() != 2*time.Second {
		t.Errorf("1.2s left: reset_time %v, reset_seconds %v, ResetAfter %v; want 2s, 2 and 2s", o["reset_time"], o["reset_seconds"], u.ResetAfter())
	}
}

func TestUsageLimitDistantReset(t *testing.T) {
	u := &UsageLimit{ResetsAt: time.Date(9999, 12, 31, 23, 59, 59, 0, time.UTC), At: time.Unix(1_800_000_000, 0)}
	if got := u.ErrorObject()["reset_seconds"]; got != int64(9_223_372_036) {
		t.Errorf("reset_seconds = %v, want 9223372036", got)
	}
}

func TestUsageLimitAnthropicHeaders(t *testing.T) {
	at := time.Unix(1_800_000_000, 0)
	refused := [][2]string{{"Anthropic-Ratelimit-Unified-Status", "rejected"}, {"Anthropic-Ratelimit-Unified-Reset", "1800007200"},
		{"Anthropic-Ratelimit-Unified-Overage-Status", "rejected"}}
	for _, tc := range []struct {
		window        int64
		claim, prefix string
	}{{0, "", ""}, {5 * 60, "five_hour", "Anthropic-Ratelimit-Unified-5h-"}, {7 * 24 * 60, "seven_day", "Anthropic-Ratelimit-Unified-7d-"}} {
		u := &UsageLimit{ResetsAt: at.Add(2 * time.Hour), WindowMinutes: tc.window, At: at}
		want := slices.Clone(refused)
		if tc.claim != "" {
			want = append(want, [2]string{"Anthropic-Ratelimit-Unified-Representative-Claim", tc.claim},
				[2]string{tc.prefix + "Status", "rejected"}, [2]string{tc.prefix + "Reset", "1800007200"})
		}
		if h := u.AnthropicHeaders(); !slices.Equal(h, want) {
			t.Errorf("window %d: headers = %v, want %v", tc.window, h, want)
		}
	}
}

func TestUsageLimitMessageSaysWhichLimitAndWhen(t *testing.T) {
	at := time.Unix(1_800_000_000, 0)
	for _, c := range []struct {
		window int64
		in     time.Duration
		last   string
		want   string
	}{
		{300, 2*time.Hour + 36*time.Minute, "rate_limit_error: later", "Every claude account for m has reached its 5-hour limit. It resets in 2h36m, at "},
		{7 * 24 * 60, 76 * time.Hour, "", "Every claude account for m has reached its weekly limit. It resets in 3d4h, at "},
		{0, 40 * time.Minute, "402: no credit", "Every claude account for m has reached its usage limit. It resets in 40m, at "},
	} {
		u := &UsageLimit{Model: "m", Provider: "claude", ResetsAt: at.Add(c.in), WindowMinutes: c.window, LastError: c.last, At: at}
		got := u.Message()
		if !strings.HasPrefix(got, c.want) || strings.Contains(got, "402: no credit") != (c.window == 0) || strings.Contains(got, "later") {
			t.Errorf("Message() = %q, want %q and when it resets", got, c.want)
		}
	}
}
