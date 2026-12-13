package server

import (
	"encoding/json"
	"fmt"
	"maps"
	"strings"

	"github.com/stdotwork/pluxy/next/internal/cred"
	"github.com/stdotwork/pluxy/next/internal/route"
	"github.com/stdotwork/pluxy/next/internal/upheader"
	"github.com/stdotwork/pluxy/next/internal/upstreamaddr"
	"github.com/stdotwork/pluxy/next/protocol"
)

type accountHome int

const (
	storedAccount accountHome = iota
	configAccount
)

func holdsSecret(c *protocol.Credential) bool {
	return c != nil && (c.APIKey != "" || c.AccessToken != "" || c.RefreshToken != "" || len(c.Data) > 0)
}

func (m *Management) sentAgain(raw json.RawMessage, has bool) bool {
	return has && !m.Redactor.HoldsPlaceholder(raw)
}

func (m *Management) movedSecrets(before, after route.Account, credential *protocol.Credential, home accountHome, req map[string]json.RawMessage) error {
	if upstreamaddr.Addresses(before.Settings, before.ProxyURL) == upstreamaddr.Addresses(after.Settings, after.ProxyURL) {
		return nil
	}
	var kept []string
	if holdsSecret(credential) {
		_, keySent := req["api_key"]
		if !keySent || home == configAccount || credential.Kind != protocol.CredentialAPIKey {
			return fmt.Errorf("%w: %s", cred.ErrInvalid, keyMovedMessage(home, credential))
		}
	}
	if m.Redactor == nil {
		return nil
	}
	if len(upheader.Secrets(before.Headers)) > 0 {
		raw, has := req["headers"]
		if !m.sentAgain(raw, has) {
			kept = append(kept, "headers")
		}
	}
	if len(m.Redactor.SettingsSecrets(before.Settings)) > 0 {
		raw, has := req["settings"]
		if !m.sentAgain(raw, has) {
			kept = append(kept, "settings")
		}
	}
	if len(kept) == 0 {
		return nil
	}
	return fmt.Errorf("%w: the address (base_url or proxy_url) changed, so the account's secret %s do not go with it: send %s again with the secrets written out, not as redacted values",
		cred.ErrInvalid, strings.Join(kept, " and "), strings.Join(kept, " and "))
}

func keyMovedMessage(home accountHome, credential *protocol.Credential) string {
	switch {
	case home == configAccount:
		return "the address (base_url or proxy_url) changed, so the account's key does not go with it: an account set in the config keeps its key in the file, so write the key out at the new address there (PUT /config)"
	case credential.Kind != protocol.CredentialAPIKey:
		return "the address (base_url or proxy_url) changed, so the account's sign-in does not go with it: sign in again at the new address by removing the account and adding it again"
	}
	return "the address (base_url or proxy_url) changed, so the account's key does not go with it: send the key again as api_key"
}

func cloneAccount(a route.Account) route.Account {
	a.Headers = maps.Clone(a.Headers)
	return a
}
