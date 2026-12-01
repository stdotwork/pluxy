package cred

import (
	"testing"

	"github.com/stdotwork/pluxy/next/protocol"
)

func TestNameIsWhatAPersonRecognises(t *testing.T) {
	key := &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: "sk-test-0123456789abcdefWXYZ"}
	for _, c := range []struct {
		name, label string
		identity    map[string]string
		cred        *protocol.Credential
		want        string
	}{
		{"label first", " Work laptop ", map[string]string{"email": "jane@example.test"}, key, "Work laptop"},
		{"the e-mail without a label", "", map[string]string{"account_id": "u-1", "email": "jane@example.test"}, key, "jane@example.test"},
		{"another e-mail field", "", map[string]string{"client_email": "svc@project.iam.example.test"}, nil, "svc@project.iam.example.test"},
		{"an e-mail field that holds no address", "", map[string]string{"client_email": "not-an-address"}, nil, "acc_1"},
		{"an API key by its last characters", "", nil, key, "API key …WXYZ"},
		{"a short API key is not shown in part", "", nil, &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: "short-key-123"}, "acc_1"},
		{"a sign-in with nothing else", "", map[string]string{"account_id": "u-1"}, &protocol.Credential{Kind: protocol.CredentialOAuth, AccessToken: "token-0123456789abcdefWXYZ"}, "acc_1"},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := Name("acc_1", c.label, c.identity, c.cred); got != c.want {
				t.Fatalf("Name = %q, want %q", got, c.want)
			}
		})
	}
}

func TestARecordIsNamedByItsLabelThenItsEmail(t *testing.T) {
	r := Record{ID: "acc_1", Identity: map[string]string{"email": "jane@example.test"}, Credential: protocol.Credential{Kind: protocol.CredentialOAuth}}
	if got := r.Name(); got != "jane@example.test" {
		t.Fatalf("unlabelled record named %q, want its e-mail", got)
	}
	r.setLabel("Jane's work account")
	if got := r.Name(); got != "Jane's work account" {
		t.Fatalf("renamed record named %q", got)
	}
	r.setLabel("")
	if got := r.Name(); got != "jane@example.test" {
		t.Fatalf("record with its label cleared named %q, want its e-mail again", got)
	}
}
