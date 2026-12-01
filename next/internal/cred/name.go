package cred

import (
	"maps"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/stdotwork/pluxy/next/protocol"
)

const (
	keyTailRunes   = 4
	keyTailMinimum = 20
)

func Name(id, label string, identity map[string]string, c *protocol.Credential) string {
	if label = strings.TrimSpace(label); label != "" {
		return label
	}
	if email := identityEmail(identity); email != "" {
		return email
	}
	if c != nil && c.Kind == protocol.CredentialAPIKey {
		if key := strings.TrimSpace(c.APIKey); utf8.RuneCountInString(key) >= keyTailMinimum {
			r := []rune(key)
			return "API key …" + string(r[len(r)-keyTailRunes:])
		}
	}
	return id
}

func identityEmail(identity map[string]string) string {
	if v := strings.TrimSpace(identity["email"]); v != "" {
		return v
	}
	for _, k := range slices.Sorted(maps.Keys(identity)) {
		if v := strings.TrimSpace(identity[k]); strings.HasSuffix(k, "email") && strings.Contains(v, "@") {
			return v
		}
	}
	return ""
}

func (r Record) Name() string {
	return Name(r.ID, r.Label, r.Identity, &r.Credential)
}
