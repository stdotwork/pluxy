package core

import (
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/stdotwork/pluxy/internal/server"
	"github.com/stdotwork/pluxy/sdk/llm"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

const (
	cutMark       = "…"
	shortestStart = 4
)

type errorSecrets struct {
	split  *protocol.Redactor
	whole  *strings.Replacer
	starts []string
}

func newErrorSecrets(secrets []*protocol.Credential) *errorSecrets {
	var split []*protocol.Credential
	var whole []string
	e := &errorSecrets{}
	for _, c := range secrets {
		if c == nil {
			continue
		}
		for _, s := range []string{c.APIKey, c.AccessToken, c.RefreshToken} {
			if tooShortToHideInErrors(s) {
				continue
			}
			parts := protocol.SecretParts(s, 1)
			long := slices.DeleteFunc(slices.Clone(parts), tooShortToHideInErrors)
			e.starts = append(append(e.starts, s), long...)
			if len(long) == len(parts) {
				split = append(split, &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: s})
				continue
			}
			for _, k := range append([]string{s}, long...) {
				whole = append(whole, k, protocol.Redacted)
			}
		}
	}
	e.split, e.whole = protocol.NewRedactor(split...), strings.NewReplacer(whole...)
	return e
}

func tooShortToHideInErrors(secret string) bool {
	return utf8.RuneCountInString(secret) < server.MinClientKeyRunes
}

func (e *errorSecrets) clean(ev llm.Event) llm.Event {
	if e == nil || ev.Error == nil {
		return ev
	}
	ev = e.split.Event(ev)
	failed := *ev.Error
	failed.Message = e.withoutCutKeys(e.whole.Replace(failed.Message))
	if len(failed.Raw) > 0 {
		failed.Raw = []byte(e.whole.Replace(string(failed.Raw)))
	}
	ev.Error = &failed
	return ev
}

func (e *errorSecrets) withoutCutKeys(text string) string {
	pieces := strings.Split(text, cutMark)
	for i, p := range pieces[:len(pieces)-1] {
		cut := 0
		for _, s := range e.starts {
			cut = max(cut, startAtEnd(p, s))
		}
		if cut > 0 {
			pieces[i] = p[:len(p)-cut] + protocol.Redacted
		}
	}
	return strings.Join(pieces, cutMark)
}

func startAtEnd(text, secret string) int {
	for n := min(len(text), len(secret)); n >= shortestStart; n-- {
		if strings.HasSuffix(text, secret[:n]) {
			return n
		}
	}
	return 0
}
