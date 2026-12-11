package main

import (
	"context"
	"testing"

	"github.com/stdotwork/pluxy/next/extensions/claude/claudetest"
)

func TestReplyCarriesThePlanLimitHeaders(t *testing.T) {
	ext, reportingEvents := startReportingExtension(t)
	srv := claudetest.New(t)
	for _, c := range []struct {
		name   string
		status int
	}{{"success", 200}, {"refusal", 429}} {
		t.Run(c.name, func(t *testing.T) {
			replying(srv, c.status, map[string]string{
				hUnifiedStatus: "allowed_warning", hUnifiedReset: "1794646800", hRepresentative: "seven_day",
				h7dOIStatus: "allowed", h7dOIUtilization: "0.12", hOverageStatus: "rejected", hOverageReason: "org_level_disabled",
				"Anthropic-Ratelimit-Unified-Upgrade-Paths": "[\"max\"]",
			})
			var got map[string]string
			for _, ev := range reportingEvents(t, ext.Generate(context.Background(), subscriptionAccount(srv), chat(true))) {
				switch {
				case ev.Response != nil && len(ev.Response.Headers) > 0:
					got = ev.Response.Headers
				case ev.Error != nil && len(ev.Error.Headers) > 0:
					got = ev.Error.Headers
				}
			}
			want := map[string]string{
				"anthropic-ratelimit-unified-status": "allowed_warning", "anthropic-ratelimit-unified-reset": "1794646800",
				"anthropic-ratelimit-unified-representative-claim": "seven_day", "anthropic-ratelimit-unified-7d_oi-status": "allowed",
				"anthropic-ratelimit-unified-7d_oi-utilization": "0.12", "anthropic-ratelimit-unified-overage-status": "rejected",
				"anthropic-ratelimit-unified-overage-disabled-reason": "org_level_disabled",
			}
			if len(got) != len(want) {
				t.Fatalf("headers = %v, want %v", got, want)
			}
			for k, v := range want {
				if got[k] != v {
					t.Errorf("%s = %q, want %q (headers %v)", k, got[k], v, got)
				}
			}
		})
	}
}
