package protocol

import (
	"encoding/json"
	"strings"
)

// LeaseProblem says what makes lease unfit to answer a lease call for the stored credential sent,
// or "" when nothing does. A lease keeps sent's kind, holds an API key or an access token, and
// carries no refresh token, no refresh_at and no copy of sent's refresh token anywhere in it.
func LeaseProblem(sent, lease *Credential) string {
	switch {
	case lease == nil || lease.Kind == "":
		return "has no credential"
	case sent != nil && lease.Kind != sent.Kind:
		return "has kind " + lease.Kind + ", not the stored credential's " + sent.Kind
	case lease.APIKey == "" && lease.AccessToken == "":
		return "holds neither an API key nor an access token"
	case lease.RefreshToken != "":
		return "holds a refresh token"
	case lease.RefreshAt != 0:
		return "has a refresh_at"
	case sent != nil && sent.RefreshToken != "" && holds(lease, sent.RefreshToken):
		return "holds the stored credential's refresh token"
	}
	return ""
}

func holds(c *Credential, secret string) bool {
	raw, err := json.Marshal(c)
	if err != nil {
		return true
	}
	var v any
	if json.Unmarshal(raw, &v) != nil {
		return true
	}
	return holdsIn(v, secret)
}

func holdsIn(v any, secret string) bool {
	switch v := v.(type) {
	case string:
		return strings.Contains(v, secret)
	case map[string]any:
		for k, x := range v {
			if strings.Contains(k, secret) || holdsIn(x, secret) {
				return true
			}
		}
	case []any:
		for _, x := range v {
			if holdsIn(x, secret) {
				return true
			}
		}
	}
	return false
}
