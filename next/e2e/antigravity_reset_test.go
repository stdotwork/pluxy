package e2e

import (
	"context"
	"io"
	"net/http"
	"path/filepath"
	"testing"

	"github.com/stdotwork/pluxy/next/extensions/antigravity/agtest"
	mgmt "github.com/stdotwork/pluxy/next/management"
)

func antigravityResetCore(t *testing.T, srv *agtest.Server) string {
	t.Helper()
	access, refresh := srv.Grant()
	return runCore(t, map[string]any{
		"listen":         "127.0.0.1:0",
		"client_keys":    []string{clientKey},
		"management_key": managementKeyHash,
		"extension": map[string]any{
			"manifest": filepath.Join(binDir, "antigravity", "pluxy-extension.json"),
			"accounts": []any{map[string]any{
				"id": "ag", "models": []string{"gemini-3.8-flash-high"},
				"settings": srv.Settings(),
				"credential": map[string]any{"kind": "oauth", "access_token": access, "refresh_token": refresh,
					"data": map[string]any{"project_id": agtest.Project}},
			}},
		},
	})
}

func TestAntigravityUseResetThroughCore(t *testing.T) {
	t.Parallel()
	srv := agtest.New(t)
	srv.SetBankedResets(
		agtest.BankedReset{ID: "weekly", Label: "Weekly refill", Claimable: true, RemainingCount: 2, BucketIDs: []string{"gemini-weekly"}},
		agtest.BankedReset{ID: "early", Claimable: false, IneligibleReason: "USAGE_BELOW_THRESHOLD", RemainingCount: 1},
	)
	base := antigravityResetCore(t, srv)

	var quota mgmt.QuotaReply
	if code := manage(t, base, "GET", "/accounts/ag/quota", nil, &quota); code != http.StatusOK || len(quota.Quota.Resets) != 2 {
		t.Fatalf("quota: status %d, %+v, want two resets", code, quota.Quota)
	}
	if r := quota.Quota.Resets[0]; r.ID != "weekly" || r.Label != "Weekly refill" || r.Left != 2 || !r.Usable || len(r.Clears) != 1 || r.Clears[0] != "gemini_models_weekly" {
		t.Errorf("first reset = %+v, want the usable weekly refill clearing gemini_models_weekly", r)
	}
	if r := quota.Quota.Resets[1]; r.Usable || r.Reason != "only once more of the limit is used" {
		t.Errorf("second reset = %+v, want it not usable, with its reason", r)
	}

	resp := postPath(t, context.Background(), base, "/v1/chat/completions", clientKey, `{"model":"gemini-3.8-flash-high","messages":[{"role":"user","content":"Hi"}]}`)
	_, _ = io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("a chat request: status %d, want 200", resp.StatusCode)
	}
	if n := len(srv.Claims()); n != 0 {
		t.Fatalf("claims = %d before anyone asked, want 0: routing and quota reads never spend a reset", n)
	}

	var used mgmt.UseResetReply
	if code := manage(t, base, "POST", "/accounts/ag/resets/use", map[string]any{"reset": "weekly"}, &used); code != http.StatusOK {
		t.Fatalf("use: status %d, %+v", code, used)
	}
	if used.Outcome != "used" || len(used.RequestID) < 8 || used.Quota == nil || len(used.Quota.Quota.Resets) != 2 || used.Quota.Quota.Resets[0].Left != 1 {
		t.Errorf("reply = %+v, want used with a request id and a quota showing one use left", used)
	}
	claims := srv.Claims()
	if len(claims) != 1 || claims[0].ResetID != "weekly" || claims[0].Project != agtest.Project || claims[0].RequestID != used.RequestID {
		t.Errorf("claims = %+v, want one for weekly with the project and the reply's request id", claims)
	}
	if left := srv.BankedResets()[0].RemainingCount; left != 1 {
		t.Errorf("remaining = %d, want 1", left)
	}

	var again mgmt.UseResetReply
	manage(t, base, "POST", "/accounts/ag/resets/use", map[string]any{"reset": "weekly", "request_id": used.RequestID}, &again)
	if left := srv.BankedResets()[0].RemainingCount; left != 1 {
		t.Errorf("remaining = %d after the same request id again, want 1", left)
	}

	var refused mgmt.UseResetReply
	if code := manage(t, base, "POST", "/accounts/ag/resets/use", map[string]any{"reset": "early"}, &refused); code != http.StatusOK || refused.Outcome != "unavailable" {
		t.Errorf("a reset the provider refuses: status %d, %+v, want 200 unavailable", code, refused)
	}
}
