package sdk

import (
	"crypto/rand"
	"encoding/base64"

	"github.com/stdotwork/pluxy/next/llm"
)

func RandomString(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

func LoginRefused(msg string) *llm.Error {
	return &llm.Error{Code: llm.CodeAuth, Message: msg, Scope: llm.ScopeCredential}
}
