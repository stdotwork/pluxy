package main

import (
	"context"
	"errors"
	"testing"

	"github.com/stdotwork/pluxy/next/extensions/antigravity/agtest"
	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
	"github.com/stdotwork/pluxy/next/sdk"
)

func runCheck(t *testing.T, acct protocol.Account) (*protocol.CheckResult, *llm.Error) {
	t.Helper()
	res, err := check(context.Background(), sdk.CheckCall{Account: acct})
	var e *llm.Error
	if err != nil && !errors.As(err, &e) {
		t.Fatalf("check returned %v, want nil or an *llm.Error", err)
	}
	return res, e
}

func TestCheckAsksCloudCodeAboutTheSignInWithoutGenerating(t *testing.T) {
	srv := agtest.New(t)
	srv.PaidTier = "g1-pro-tier"
	access, _ := srv.Grant()
	res, e := runCheck(t, quotaAccount(srv, access))
	if e != nil || res == nil {
		t.Fatalf("check of a working sign-in: %+v %+v", res, e)
	}
	if reqs := srv.Requests(); len(reqs) != 1 || reqs[0].Path != "/v1internal:loadCodeAssist" {
		t.Errorf("the check sent %+v, want one loadCodeAssist", reqs)
	}
	if forms := srv.TokenForms(); len(forms) != 0 {
		t.Errorf("the check renewed the sign-in %d times", len(forms))
	}
	srv.Revoke(access)
	if _, e := runCheck(t, quotaAccount(srv, access)); e == nil || e.Code != llm.CodeAuth {
		t.Errorf("check of a revoked sign-in gave %+v, want auth", e)
	}
	acct := quotaAccount(srv, "")
	if _, e := runCheck(t, acct); e == nil || e.Code != llm.CodeUnsupported {
		t.Errorf("check of a sign-in with no access token gave %+v, want unsupported", e)
	}
}
