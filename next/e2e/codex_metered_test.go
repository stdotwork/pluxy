package e2e

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/next/extensions/codex/codextest"
)

func codexSubscriptionCore(t *testing.T, srv *codextest.Server) string {
	t.Helper()
	base := runCore(t, map[string]any{
		"listen":          "127.0.0.1:0",
		"client_keys":     []string{clientKey},
		"management_key":  managementKeyHash,
		"credentials_dir": filepath.Join(t.TempDir(), "credentials"),
		"extension": map[string]any{
			"manifest": filepath.Join(binDir, "codex", "pluxy-extension.json"),
			"accounts": []any{},
		},
	})
	settings := map[string]any{"base_url": srv.URL + "/backend-api/codex", "auth_base_url": srv.URL}
	var l loginReply
	if code := manage(t, base, "POST", "/accounts", map[string]any{"id": "chatgpt", "method": "device", "settings": settings}, &l); code != http.StatusAccepted ||
		l.Login.Prompt == nil || l.Login.Prompt.UserCode == "" {
		t.Fatalf("starting the login: status %d, %+v", code, l.Login)
	}
	srv.ApproveDevice(l.Login.Prompt.UserCode)
	deadline := time.Now().Add(15 * time.Second)
	for l.Login.State == "pending" {
		if time.Now().After(deadline) {
			t.Fatal("the login did not finish")
		}
		time.Sleep(100 * time.Millisecond)
		manage(t, base, "GET", "/logins/"+l.Login.ID, nil, &l)
	}
	if l.Login.State != "done" {
		t.Fatalf("login ended %s: %+v", l.Login.State, l.Login.Error)
	}
	return base
}

type meteredAccounts struct {
	Accounts []struct {
		ID    string `json:"id"`
		Quota *struct {
			Quota *struct {
				Limits []struct {
					ID          string   `json:"id"`
					UsedPercent *float64 `json:"used_percent"`
					Feature     bool     `json:"feature"`
				} `json:"limits"`
			} `json:"quota"`
		} `json:"quota"`
		Health struct {
			Failures *struct {
				Status int    `json:"status"`
				Said   string `json:"said"`
			} `json:"failures"`
		} `json:"health"`
	} `json:"accounts"`
}

func TestCodexMeteredLimitFrameReachesTheAccountQuota(t *testing.T) {
	t.Parallel()
	srv := codextest.New(t)
	srv.ReplyFrames = []string{fmt.Sprintf(`{"type":"codex.rate_limits","plan_type":"plus","metered_limit_name":"codex_bengalfox",
		"rate_limits":{"allowed":true,"limit_reached":false,"primary":{"used_percent":64,"window_minutes":300,"reset_at":%d},"secondary":null},
		"credits":{"has_credits":true,"unlimited":false,"balance":"12.50"}}`, time.Now().Add(3*time.Hour).Unix())}
	base := codexSubscriptionCore(t, srv)
	resp := postPath(t, context.Background(), base, "/v1/responses", clientKey, `{"model":"gpt-6.1-sol","input":"hi","stream":true}`)
	_, _ = io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status %d", resp.StatusCode)
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		var got meteredAccounts
		manage(t, base, "GET", "/accounts", nil, &got)
		for _, a := range got.Accounts {
			if a.ID != "chatgpt" || a.Quota == nil || a.Quota.Quota == nil {
				continue
			}
			for _, l := range a.Quota.Quota.Limits {
				if l.ID == "codex_bengalfox_five_hour" {
					if l.UsedPercent == nil || *l.UsedPercent != 64 || !l.Feature {
						t.Fatalf("metered limit = %+v, want 64%% used on a feature limit", l)
					}
					return
				}
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("the account's quota never held the metered limit: %+v", got)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func TestCodexPaymentRequiredShowsTheProviderCode(t *testing.T) {
	t.Parallel()
	srv := codextest.New(t)
	base := codexSubscriptionCore(t, srv)
	srv.PaymentRequired = true
	resp := postPath(t, context.Background(), base, "/v1/responses", clientKey, `{"model":"gpt-6.1-sol","input":"hi"}`)
	_, _ = io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	if resp.StatusCode == http.StatusOK {
		t.Fatal("a 402 from the provider was served as a success")
	}
	var got meteredAccounts
	manage(t, base, "GET", "/accounts", nil, &got)
	for _, a := range got.Accounts {
		if a.ID != "chatgpt" {
			continue
		}
		if f := a.Health.Failures; f == nil || f.Status != http.StatusPaymentRequired || f.Said != "deactivated_workspace" {
			t.Fatalf("failures = %+v, want status 402 said %q", f, "deactivated_workspace")
		}
		return
	}
	t.Fatalf("no account chatgpt: %+v", got)
}
