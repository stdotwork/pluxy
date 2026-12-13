package main

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/extensions/codex/codextest"
	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
	"github.com/stdotwork/pluxy/next/sdk"
)

func spendReset(t *testing.T, acct protocol.Account, id, requestID string) (protocol.ResetResult, *llm.Error) {
	t.Helper()
	res, err := useReset(context.Background(), sdk.UseResetCall{ID: "u", Account: acct, Reset: protocol.ResetUse{ID: id, RequestID: requestID}})
	var e *llm.Error
	if err != nil && !errors.As(err, &e) {
		t.Fatalf("useReset returned %v, want nil or an *llm.Error", err)
	}
	return res, e
}

func consumeRequests(srv *codextest.Server) []codextest.Request {
	var out []codextest.Request
	for _, r := range srv.Requests() {
		if strings.HasSuffix(r.Path, "/consume") {
			out = append(out, r)
		}
	}
	return out
}

func TestUseResetSendsTheCreditAndTheIdempotencyKey(t *testing.T) {
	srv := codextest.New(t)
	srv.SetResetCredits(codextest.ResetCredit{ID: "c1", Status: "available"})
	token := srv.IssueToken("text")
	res, e := spendReset(t, testAccount(srv, subscription(token, "")), "c1", "req-0001-aaaa")
	if e != nil || res.Outcome != protocol.ResetUsed || res.Message != "limits reset: 2" {
		t.Fatalf("use_reset = %+v, %+v, want used with limits reset: 2", res, e)
	}
	got := consumeRequests(srv)
	if len(got) != 1 || got[0].Path != "/backend-api/wham/rate-limit-reset-credits/consume" {
		t.Fatalf("consume requests = %+v, want one to /backend-api/wham/rate-limit-reset-credits/consume", got)
	}
	r := got[0]
	for name, want := range map[string]string{"Authorization": "Bearer " + token, "Chatgpt-Account-Id": codextest.AccountID, "Content-Type": "application/json", "User-Agent": settings{}.userAgent(), "Originator": codexOriginator} {
		if v := r.Header.Get(name); v != want {
			t.Errorf("%s = %q, want %q", name, v, want)
		}
	}
	if r.Body["redeem_request_id"] != "req-0001-aaaa" || r.Body["credit_id"] != "c1" || len(r.Body) != 2 {
		t.Errorf("body = %v, want redeem_request_id req-0001-aaaa and credit_id c1", r.Body)
	}
}

func TestUseResetSameRequestIDNeverSpendsTwo(t *testing.T) {
	srv := codextest.New(t)
	srv.SetResetCredits(codextest.ResetCredit{ID: "c1", Status: "available"}, codextest.ResetCredit{ID: "c2", Status: "available"})
	acct := testAccount(srv, subscription(srv.IssueToken("text"), ""))
	if res, e := spendReset(t, acct, "c1", "req-0001-aaaa"); e != nil || res.Outcome != protocol.ResetUsed {
		t.Fatalf("first use_reset = %+v, %+v", res, e)
	}
	if res, e := spendReset(t, acct, "c2", "req-0001-aaaa"); e != nil || res.Outcome != protocol.ResetAlreadyUsed {
		t.Fatalf("same request id again = %+v, %+v, want already_used", res, e)
	}
	q, _ := readQuota(t, acct)
	if len(q.Resets) != 1 || q.Resets[0].ID != "c2" {
		t.Errorf("resets after = %+v, want only c2 left", q.Resets)
	}
}

func TestUseResetMapsEachCode(t *testing.T) {
	for code, want := range map[string]string{"reset": protocol.ResetUsed, "already_redeemed": protocol.ResetAlreadyUsed, "nothing_to_reset": protocol.ResetNotNeeded, "no_credit": protocol.ResetUnavailable} {
		t.Run(code, func(t *testing.T) {
			srv := codextest.New(t)
			srv.ConsumeCode = code
			res, e := spendReset(t, testAccount(srv, subscription(srv.IssueToken("text"), "")), "c1", "req-0001-aaaa")
			if e != nil || res.Outcome != want {
				t.Errorf("code %s = %+v, %+v, want outcome %s", code, res, e, want)
			}
		})
	}
}

func TestUseResetRefusedTokenIsAuth(t *testing.T) {
	srv := codextest.New(t)
	_, e := spendReset(t, testAccount(srv, subscription("not-issued", "")), "c1", "req-0001-aaaa")
	if e == nil || e.Code != llm.CodeAuth {
		t.Errorf("use_reset with a refused token = %+v, want code auth", e)
	}
}

func TestUseResetNeedsASubscription(t *testing.T) {
	srv := codextest.New(t)
	_, e := spendReset(t, testAccount(srv, &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: "sk-test-key"}), "c1", "req-0001-aaaa")
	if e == nil || e.Code != llm.CodeUnsupported || len(consumeRequests(srv)) != 0 {
		t.Errorf("use_reset on an API key = %+v, want unsupported and no request", e)
	}
}

func TestResetsFromKeepsAtMostTheLimitCoreTakes(t *testing.T) {
	var b strings.Builder
	b.WriteString(`{"credits":[`)
	for i := range protocol.MaxQuotaResets + 5 {
		if i > 0 {
			b.WriteByte(',')
		}
		fmt.Fprintf(&b, `{"id":"c%d","status":"available"}`, i)
	}
	b.WriteString(`]}`)
	if got := resetsFrom([]byte(b.String())); len(got) != protocol.MaxQuotaResets {
		t.Fatalf("resetsFrom kept %d resets, want %d: more makes core refuse the whole quota reading", len(got), protocol.MaxQuotaResets)
	}
}
