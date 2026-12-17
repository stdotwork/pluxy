package e2e

import (
	"net/http"
	"testing"

	"github.com/stdotwork/pluxy/next/extensions/claude/claudetest"
	mgmt "github.com/stdotwork/pluxy/next/management"
)

const claudeGrants = `{"eligible": true, "at_limit": false, "grants": [
  {"id": "weekend", "label": "Weekend reset", "type": "weekly", "resets_left": 2, "clears": ["five_hour", "seven_day"], "usable_now": true},
  {"id": "held", "type": "full", "resets_left": 1, "clears": ["seven_day"], "usable_now": true, "use_requires_limit": true}
]}`

func TestClaudeUseResetThroughCore(t *testing.T) {
	t.Parallel()
	srv := claudetest.New(t)
	srv.SetCedarEmber(claudeGrants)
	base := startClaudeCore(t)
	subscriptionLogin(t, base, srv, "max")

	var quota mgmt.QuotaReply
	if code := manage(t, base, "GET", "/accounts/max/quota", nil, &quota); code != http.StatusOK || len(quota.Quota.Resets) != 2 {
		t.Fatalf("quota: status %d, %+v, want two resets", code, quota.Quota)
	}
	if r := quota.Quota.Resets[1]; r.Usable || r.Reason != "only once a limit is reached" {
		t.Errorf("held reset = %+v, want unusable until a limit is reached", r)
	}

	if code, body := postClaudeCode(t, base); code != http.StatusOK {
		t.Fatalf("Claude Code request: status %d: %s", code, body)
	}
	if n := len(srv.Claims()); n != 0 {
		t.Fatalf("claims = %d before anyone asked, want 0: routing and quota reads never spend a reset", n)
	}

	var used mgmt.UseResetReply
	if code := manage(t, base, "POST", "/accounts/max/resets/use", map[string]any{"reset": "weekend"}, &used); code != http.StatusOK {
		t.Fatalf("use: status %d, %+v", code, used)
	}
	if used.Outcome != "used" || used.Message != "resets left: 1" || len(used.RequestID) < 8 || used.Quota == nil ||
		len(used.Quota.Quota.Resets) != 2 || used.Quota.Quota.Resets[0].Left != 1 {
		t.Errorf("reply = %+v, want used with a request id and a quota showing one use fewer", used)
	}
	if n := len(srv.Claims()); n != 1 {
		t.Errorf("claims = %d, want exactly 1", n)
	}

	var again mgmt.UseResetReply
	manage(t, base, "POST", "/accounts/max/resets/use", map[string]any{"reset": "weekend", "request_id": used.RequestID}, &again)
	if again.Outcome != "already_used" || again.Quota.Quota.Resets[0].Left != 1 {
		t.Errorf("same request id again = %+v, want already_used and nothing more spent", again)
	}
}
