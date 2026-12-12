package sdk

import (
	"crypto/rand"
	"encoding/base64"

	"github.com/stdotwork/pluxy/next/llm"
)

// RandomString returns n bytes from crypto/rand as unpadded base64url, which is about 4n/3
// characters: RandomString(64) is a valid PKCE verifier, RandomString(100) is too long for one.
func RandomString(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

// LoginRefused is the error a sign-in ends with when the provider refuses it: auth, on the
// credential, not retryable.
func LoginRefused(msg string) *llm.Error {
	return &llm.Error{Code: llm.CodeAuth, Message: msg, Scope: llm.ScopeCredential}
}
