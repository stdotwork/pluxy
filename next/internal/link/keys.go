package link

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"slices"
	"time"

	"github.com/stdotwork/pluxy/next/management"
	"github.com/stdotwork/pluxy/next/protocol"
)

const outlastsLink = 24 * time.Hour

type LentKey struct {
	ID        string `json:"id"`
	Extension string `json:"extension"`
	Name      string `json:"name"`
	Kind      string `json:"kind"`
	ExpiresAt int64  `json:"expires_at,omitempty"`
	Print     string `json:"print,omitempty"`
}

func Fingerprint(c protocol.Credential) string {
	sum := sha256.Sum256([]byte(c.Kind + "\x00" + c.APIKey + "\x00" + c.AccessToken))
	return hex.EncodeToString(sum[:6])
}

func (k LentKey) fixed() bool {
	return k.Kind == protocol.CredentialAPIKey || k.ExpiresAt == 0
}

func LongLived(kind string, expiresAt int64, now time.Time) bool {
	return kind == protocol.CredentialAPIKey || expiresAt == 0 || expiresAt > now.Add(outlastsLink).Unix()
}

func stillWorking(sent, lent []LentKey, now time.Time) []management.LentKey {
	out := []management.LentKey{}
	for _, k := range sent {
		var why string
		current := slices.IndexFunc(lent, func(o LentKey) bool { return o.ID == k.ID })
		switch {
		case k.fixed() && k.Print != "" && current >= 0 && lent[current].Print != k.Print:
			continue
		case current < 0 && k.fixed():
			why = "its account was removed from the home or is turned off there, but this key may still work at the provider"
		case k.Kind == protocol.CredentialAPIKey:
			why = "an API key does not expire"
		case k.ExpiresAt == 0:
			why = "its credential has no expiry"
		case k.ExpiresAt > now.Unix():
			why = fmt.Sprintf("its token stays valid until %s", time.Unix(k.ExpiresAt, 0).UTC().Format(time.DateTime+" UTC"))
		default:
			continue
		}
		out = append(out, management.LentKey{ID: k.ID, Extension: k.Extension, Name: k.Name, Why: why})
	}
	return out
}
