//go:build unix

package host

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"

	"github.com/stdotwork/pluxy/next/protocol"
)

func TestManagedLeaseOfAnAPIKeyIsTheKey(t *testing.T) {
	g, _ := prepareFake(t, "serve", 0)
	stored := &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: "sk-conformance", Data: json.RawMessage(`{"base_url":"https://example.invalid"}`)}
	got, e := g.Lease(context.Background(), protocol.Account{ID: "a", Credential: stored})
	if e != nil {
		t.Fatalf("lease of an API key: %+v", e)
	}
	if !reflect.DeepEqual(got, stored) {
		t.Errorf("lease = %+v, want the stored credential %+v", got, stored)
	}
}
