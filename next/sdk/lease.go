package sdk

import (
	"encoding/json"
	"fmt"

	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
)

// CallOnly builds a lease of c for a LeaseHandler: c's kind, API key, access token and expires_at,
// and data, marshalled, as its data (nil: none). Give data as a value of a type whose fields are
// only those calls read, so that a field the stored credential gains later stays out of leases.
// A credential with neither an API key nor an access token cannot be leased: code unsupported,
// scope credential.
func CallOnly(c *protocol.Credential, data any) (*protocol.Credential, error) {
	if c == nil || c.Kind == "" || c.APIKey == "" && c.AccessToken == "" {
		return nil, &llm.Error{Code: llm.CodeUnsupported, Scope: llm.ScopeCredential,
			Message: "the account's credential holds no API key or access token to lease"}
	}
	lease := &protocol.Credential{Kind: c.Kind, APIKey: c.APIKey, AccessToken: c.AccessToken, ExpiresAt: c.ExpiresAt}
	if data != nil {
		raw, err := json.Marshal(data)
		if err != nil {
			return nil, &llm.Error{Code: llm.CodeInternal, Message: fmt.Sprintf("the lease's data: %v", err)}
		}
		if string(raw) != "{}" && string(raw) != "null" {
			lease.Data = raw
		}
	}
	return lease, nil
}
