package server

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"reflect"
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

func boundToAddress(c *protocol.Credential) bool {
	var d struct {
		BaseURL string `json:"base_url"`
	}
	return c != nil && len(c.Data) > 0 && json.Unmarshal(c.Data, &d) == nil && d.BaseURL != ""
}

func headersRestored(raw json.RawMessage, after map[string]string) bool {
	var sent map[string]string
	if json.Unmarshal(raw, &sent) != nil {
		return false
	}
	for name, value := range sent {
		if after[name] != value {
			return true
		}
	}
	return false
}

func settingsRestored(raw, after json.RawMessage) bool {
	if string(raw) == "null" {
		return false
	}
	read := func(b json.RawMessage) (any, bool) {
		d := json.NewDecoder(bytes.NewReader(b))
		d.UseNumber()
		var v any
		return v, d.Decode(&v) == nil
	}
	sent, ok := read(raw)
	now, ok2 := read(after)
	return ok && ok2 && !reflect.DeepEqual(sent, now)
}

func (m *Management) movedSecrets(before, after route.Account, credential *protocol.Credential, home accountHome, req map[string]json.RawMessage) error {
	if upstreamaddr.Addresses(before.Settings, before.ProxyURL) == upstreamaddr.Addresses(after.Settings, after.ProxyURL) {
		return nil
	}
	if holdsSecret(credential) {
		_, keySent := req["api_key"]
		switch {
		case !keySent || home == configAccount || credential.Kind != protocol.CredentialAPIKey:
			return fmt.Errorf("%w: %s", cred.ErrInvalid, keyMovedMessage(home, credential))
		case boundToAddress(credential):
			return fmt.Errorf("%w: the address (base_url or proxy_url) changed, but the account's key is bound by its provider to the address it was added at: remove the account and add it again at the new address", cred.ErrInvalid)
		}
	}
	if m.Redactor == nil {
		return nil
	}
	var kept []string
	headers, sentHeaders := req["headers"]
	if len(upheader.Secrets(before.Headers)) > 0 && !sentHeaders || sentHeaders && headersRestored(headers, after.Headers) {
		kept = append(kept, "headers")
	}
	settings, sentSettings := req["settings"]
	if m.Redactor.HoldsSecrets(before.Settings) && !sentSettings || sentSettings && settingsRestored(settings, after.Settings) {
		kept = append(kept, "settings")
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
