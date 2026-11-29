package sdk

import (
	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
)

type loginCleaner struct {
	secrets  []string
	redactor *protocol.Redactor
}

func newLoginCleaner(secrets ...string) loginCleaner {
	var creds []*protocol.Credential
	var held []string
	for _, s := range secrets {
		if s != "" {
			creds = append(creds, &protocol.Credential{APIKey: s})
			held = append(held, s)
		}
	}
	return loginCleaner{secrets: held, redactor: protocol.NewRedactor(creds...)}
}

func (c loginCleaner) clean(e *llm.Error, retryable bool) *llm.Error {
	out := c.redactor.Event(llm.Event{Type: llm.EventError, Error: e}).Error
	cp := *out
	cp.Message = boundText(cp.Message, MaxLoginText, c.secrets)
	cp.ProviderCode = LoginCode(cp.ProviderCode)
	cp.Raw = nil
	cp.Retryable = retryable
	return &cp
}

func loginRefused(msg string) *llm.Error {
	return &llm.Error{Code: llm.CodeAuth, Message: msg, Scope: llm.ScopeCredential}
}
