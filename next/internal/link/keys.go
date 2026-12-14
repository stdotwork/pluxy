package link

import (
	"fmt"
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
}

func LongLived(kind string, expiresAt int64, now time.Time) bool {
	return kind == protocol.CredentialAPIKey || expiresAt == 0 || expiresAt > now.Add(outlastsLink).Unix()
}

func stillWorking(keys []LentKey, now time.Time) []management.LentKey {
	out := []management.LentKey{}
	for _, k := range keys {
		var why string
		switch {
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
