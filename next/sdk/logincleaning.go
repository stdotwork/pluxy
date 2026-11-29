package sdk

import (
	"encoding/json"
	"errors"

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

type redactedError struct {
	text string
	err  error
}

func (e *redactedError) Error() string { return e.text }

func (e *redactedError) Is(target error) bool { return errors.Is(e.err, target) }

func (c loginCleaner) cleanError(err error, retryable bool) error {
	var e *llm.Error
	if errors.As(err, &e) {
		return c.clean(e, retryable)
	}
	if !c.needsCleaning(err) {
		return err
	}
	return &redactedError{text: boundText(c.redactor.String(err.Error()), MaxLoginText, c.secrets), err: err}
}

func (c loginCleaner) needsCleaning(err error) bool {
	if err == nil {
		return false
	}
	if text := err.Error(); boundText(c.redactor.String(text), MaxLoginText, c.secrets) != text {
		return true
	}
	switch u := err.(type) {
	case interface{ Unwrap() error }:
		return c.needsCleaning(u.Unwrap())
	case interface{ Unwrap() []error }:
		for _, inner := range u.Unwrap() {
			if c.needsCleaning(inner) {
				return true
			}
		}
	}
	return false
}

func (c loginCleaner) with(secrets ...string) loginCleaner {
	return newLoginCleaner(append(append([]string(nil), c.secrets...), secrets...)...)
}

func tokensIn(body []byte) []string {
	var fields map[string]json.RawMessage
	if json.Unmarshal(body, &fields) != nil {
		return nil
	}
	var out []string
	for _, name := range []string{"access_token", "refresh_token", "id_token"} {
		var s string
		if json.Unmarshal(fields[name], &s) == nil && s != "" {
			out = append(out, s)
		}
	}
	return out
}
