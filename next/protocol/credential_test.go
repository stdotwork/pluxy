package protocol

import (
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/llm"
)

func TestRedactorKeepsTheExpiryOfAnOAuthCredential(t *testing.T) {
	c := &Credential{Kind: CredentialOAuth, AccessToken: "at-0123456789abcdef", ExpiresAt: 1767225600}
	ev := llm.Event{Type: llm.EventError, Error: &llm.Error{Code: llm.CodeAuth, Message: "refused at-0123456789abcdef until 1767225600"}}
	if got := NewRedactor(c).Event(ev).Error.Message; !strings.Contains(got, "1767225600") {
		t.Errorf("the expiry, which is not secret, was removed: %s", got)
	}
}
