package e2e

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/next/extensions/claude/claudetest"
	"github.com/stdotwork/pluxy/next/extensions/codex/codextest"
	"github.com/stdotwork/pluxy/next/extensions/xai/xaitest"
	mgmt "github.com/stdotwork/pluxy/next/management"
)

func waitPaidHold(t *testing.T, base, id string) mgmt.Account {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for {
		var a mgmt.AccountReply
		manage(t, base, "GET", "/accounts/"+id, nil, &a)
		if a.Account.Health.Action == mgmt.ActionAllowPaid {
			if h := a.Account.Health; h.State != "exhausted" || h.Until == nil || !strings.Contains(h.Why, "spend_paid_usage") {
				t.Fatalf("health = %+v, want exhausted until the plan resets, naming spend_paid_usage", h)
			}
			return a.Account
		}
		if time.Now().After(deadline) {
			t.Fatalf("account %s never held back for paid usage: health %+v", id, a.Account.Health)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func allowPaidUsage(t *testing.T, base, id string) {
	t.Helper()
	if code := manage(t, base, "PATCH", "/accounts/"+id, map[string]any{"spend_paid_usage": true}, nil); code != http.StatusOK {
		t.Fatalf("turning on spend_paid_usage: status %d", code)
	}
}

func readAll(t *testing.T, resp *http.Response) string {
	t.Helper()
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return string(b)
}

func TestCodexCreditsAreNotSpentWhenThePlanRunsOut(t *testing.T) {
	t.Parallel()
	srv := codextest.New(t)
	reset := time.Now().Add(2 * time.Hour).Unix()
	srv.ReplyHeaders = http.Header{
		"X-Codex-Primary-Used-Percent":   {"100"},
		"X-Codex-Primary-Window-Minutes": {"300"},
		"X-Codex-Primary-Reset-At":       {strconv.FormatInt(reset, 10)},
		"X-Codex-Credits-Has-Credits":    {"true"},
		"X-Codex-Credits-Balance":        {"50"},
	}
	base := codexResetCore(t, srv)
	upstream := func() int {
		n := 0
		for _, r := range srv.Requests() {
			if strings.HasSuffix(r.Path, "/responses") {
				n++
			}
		}
		return n
	}
	ask := func() (*http.Response, string) {
		resp := postPath(t, context.Background(), base, "/v1/responses", clientKey, `{"model":"gpt-6.1-sol","input":"hi"}`)
		return resp, readAll(t, resp)
	}

	if resp, body := ask(); resp.StatusCode != http.StatusOK {
		t.Fatalf("first request: status %d: %s", resp.StatusCode, body)
	}
	waitPaidHold(t, base, "chatgpt")
	resp, body := ask()
	if resp.StatusCode != http.StatusTooManyRequests || resp.Header.Get("X-Should-Retry") != "false" || !strings.Contains(body, "usage_limit_reached") {
		t.Fatalf("request after the plan ran out: status %d, X-Should-Retry %q: %s; want the usage-limit reply", resp.StatusCode, resp.Header.Get("X-Should-Retry"), body)
	}
	if n := upstream(); n != 1 {
		t.Fatalf("upstream requests = %d, want 1: the held request must not reach Codex and spend credits", n)
	}

	allowPaidUsage(t, base, "chatgpt")
	if resp, body := ask(); resp.StatusCode != http.StatusOK {
		t.Fatalf("with spend_paid_usage on: status %d: %s", resp.StatusCode, body)
	}
	if n := upstream(); n != 2 {
		t.Errorf("upstream requests = %d, want 2 once spending is allowed", n)
	}
}

func TestXAIPaidBalanceIsNotSpentWhenThePlanRunsOut(t *testing.T) {
	t.Parallel()
	srv := xaitest.New(t)
	end := time.Now().Add(72 * time.Hour).UTC().Format(time.RFC3339)
	start := time.Now().Add(-96 * time.Hour).UTC().Format(time.RFC3339)
	srv.Billing = func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/v1/billing" && r.URL.Query().Get("format") == "credits":
			fmt.Fprintf(w, `{"config":{"currentPeriod":{"type":"BILLING_PERIOD_TYPE_WEEKLY","start":%q,"end":%q},"creditUsagePercent":100}}`, start, end)
		case r.URL.Path == "/v1/billing":
			fmt.Fprintf(w, `{"config":{"onDemandCap":{"val":"5000"},"onDemandUsed":{"val":"0"},"prepaidBalance":{"val":"2500"},"billingPeriodEnd":%q}}`, end)
		case r.URL.Path == "/v1/user":
			io.WriteString(w, xaitest.UserBody)
		default:
			io.WriteString(w, xaitest.SettingsBody)
		}
	}
	access, refresh := srv.Grant()
	base := runCore(t, map[string]any{
		"listen":         "127.0.0.1:0",
		"client_keys":    []string{clientKey},
		"management_key": managementKeyHash,
		"extension": map[string]any{
			"manifest": filepath.Join(binDir, "xai", "pluxy-extension.json"),
			"accounts": []any{map[string]any{
				"id": "grok", "models": []string{"grok-4.6"}, "settings": srv.Settings(),
				"credential": map[string]any{"kind": "oauth", "access_token": access, "refresh_token": refresh},
			}},
		},
	})
	upstream := func() int {
		n := 0
		for _, r := range srv.Requests() {
			if r.Path == "/v1/responses" {
				n++
			}
		}
		return n
	}
	ask := func() (*http.Response, string) {
		resp := postPath(t, context.Background(), base, "/v1/chat/completions", clientKey, `{"model":"grok-4.6","messages":[{"role":"user","content":"hi"}]}`)
		return resp, readAll(t, resp)
	}

	var quota mgmt.QuotaReply
	if code := manage(t, base, "GET", "/accounts/grok/quota", nil, &quota); code != http.StatusOK {
		t.Fatalf("quota: status %d", code)
	}
	waitPaidHold(t, base, "grok")
	resp, body := ask()
	if resp.StatusCode != http.StatusTooManyRequests || resp.Header.Get("X-Should-Retry") != "false" {
		t.Fatalf("request with the weekly limit used up: status %d, X-Should-Retry %q: %s; want the usage-limit reply", resp.StatusCode, resp.Header.Get("X-Should-Retry"), body)
	}
	if n := upstream(); n != 0 {
		t.Fatalf("upstream requests = %d, want 0: the held request must not reach xAI and spend the prepaid balance", n)
	}

	allowPaidUsage(t, base, "grok")
	if resp, body := ask(); resp.StatusCode != http.StatusOK {
		t.Fatalf("with spend_paid_usage on: status %d: %s", resp.StatusCode, body)
	}
	if n := upstream(); n != 1 {
		t.Errorf("upstream requests = %d, want 1 once spending is allowed", n)
	}
}

func TestClaudeExtraUsageIsNotSpentAfterAReplySaysThePlanRanOut(t *testing.T) {
	t.Parallel()
	srv := claudetest.New(t)
	reset := strconv.FormatInt(time.Now().Add(2*time.Hour).Unix(), 10)
	var hits atomic.Int32
	srv.Messages = func(w http.ResponseWriter, r *http.Request, req claudetest.Request) {
		hits.Add(1)
		for k, v := range map[string]string{
			"Anthropic-Ratelimit-Unified-Status": "rejected", "Anthropic-Ratelimit-Unified-Representative-Claim": "five_hour",
			"Anthropic-Ratelimit-Unified-5h-Status": "rejected", "Anthropic-Ratelimit-Unified-5h-Utilization": "1.0",
			"Anthropic-Ratelimit-Unified-5h-Reset": reset, "Anthropic-Ratelimit-Unified-Reset": reset,
			"Anthropic-Ratelimit-Unified-Overage-Status": "allowed", "Anthropic-Ratelimit-Unified-Overage-Utilization": "0.1",
		} {
			w.Header().Set(k, v)
		}
		if r.Header.Get("Accept") == "text/event-stream" || strings.Contains(string(req.Body), `"stream":true`) {
			claudetest.StreamText(w, "Hi")
			return
		}
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"id":"msg_1","type":"message","role":"assistant","model":"claude-test","content":[{"type":"text","text":"Hi"}],"stop_reason":"end_turn","stop_sequence":null,"usage":{"input_tokens":1,"output_tokens":1}}`)
	}
	base := startClaudeCore(t)
	subscriptionLogin(t, base, srv, "max")

	if code, body := postClaudeCode(t, base); code != http.StatusOK {
		t.Fatalf("first request, served on extra usage: status %d: %s", code, body)
	}
	waitPaidHold(t, base, "max")
	if code, body := postClaudeCode(t, base); code != http.StatusTooManyRequests || !strings.Contains(body, "rate_limit_error") {
		t.Fatalf("request after a reply said extra usage was in use: status %d: %s; want 429", code, body)
	}
	if n := hits.Load(); n != 1 {
		t.Fatalf("upstream requests = %d, want 1: the held request must not reach Anthropic and spend extra usage", n)
	}

	allowPaidUsage(t, base, "max")
	if code, body := postClaudeCode(t, base); code != http.StatusOK {
		t.Fatalf("with spend_paid_usage on: status %d: %s", code, body)
	}
	if n := hits.Load(); n != 2 {
		t.Errorf("upstream requests = %d, want 2 once spending is allowed", n)
	}
}
