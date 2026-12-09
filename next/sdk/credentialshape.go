package sdk

import (
	"sync/atomic"

	"github.com/stdotwork/pluxy/next/protocol"
)

var credentialShape atomic.Pointer[protocol.CredentialShape]

// NewRedactor returns protocol.NewRedactor for the credentials cs without the data members the
// served Extension's Credential declares public, for a credential's values in an extension's own
// logs and messages.
func NewRedactor(cs ...*protocol.Credential) *protocol.Redactor {
	shape := credentialShape.Load()
	secret := make([]*protocol.Credential, len(cs))
	for i, c := range cs {
		secret[i] = shape.WithoutPublic(c)
	}
	return protocol.NewRedactor(secret...)
}
