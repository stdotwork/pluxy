package sdk

import (
	"encoding/base64"
	"testing"

	"github.com/stdotwork/pluxy/next/llm"
)

func TestRandomString(t *testing.T) {
	a, b := RandomString(32), RandomString(32)
	if a == b {
		t.Errorf("two calls gave the same string %q", a)
	}
	raw, err := base64.RawURLEncoding.DecodeString(a)
	if err != nil || len(raw) != 32 {
		t.Errorf("RandomString(32) = %q: decodes to %d bytes, err %v; want 32 bytes of unpadded base64url", a, len(raw), err)
	}
}

func TestLoginRefusedIsACredentialAuthError(t *testing.T) {
	e := LoginRefused("the sign-in was denied")
	if e.Code != llm.CodeAuth || e.Scope != llm.ScopeCredential || e.Message != "the sign-in was denied" || e.Retryable {
		t.Errorf("LoginRefused = %+v", e)
	}
}
