package sdk

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"testing"

	"github.com/stdotwork/pluxy/next/protocol"
)

func TestBindAndReadKeyAddress(t *testing.T) {
	cred := &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: "sk-test"}
	BindKeyAddress(cred, "https://gateway.example/v1")

	var got map[string]string
	if err := json.Unmarshal(cred.Data, &got); err != nil || len(got) != 1 || got["base_url"] != "https://gateway.example/v1" {
		t.Fatalf("cred.Data = %s (%v), want base_url only", cred.Data, err)
	}
	base, ok := KeyAddress(cred)
	if !ok || base != "https://gateway.example/v1" {
		t.Errorf("KeyAddress = (%q, %v), want (%q, true)", base, ok, "https://gateway.example/v1")
	}

	BindKeyAddress(nil, "https://gateway.example/v1")
}

func TestKeyAddressUnbound(t *testing.T) {
	cases := map[string]*protocol.Credential{
		"nil cred":      nil,
		"nil data":      {Kind: protocol.CredentialAPIKey, APIKey: "sk-test"},
		"empty data":    {Kind: protocol.CredentialAPIKey, APIKey: "sk-test", Data: json.RawMessage{}},
		"null data":     {Kind: protocol.CredentialAPIKey, APIKey: "sk-test", Data: json.RawMessage("null")},
		"empty object":  {Kind: protocol.CredentialAPIKey, APIKey: "sk-test", Data: json.RawMessage("{}")},
		"empty base":    {Kind: protocol.CredentialAPIKey, APIKey: "sk-test", Data: json.RawMessage(`{"base_url":""}`)},
		"other fields":  {Kind: protocol.CredentialAPIKey, APIKey: "sk-test", Data: json.RawMessage(`{"other":"v"}`)},
		"null base_url": {Kind: protocol.CredentialAPIKey, APIKey: "sk-test", Data: json.RawMessage(`{"base_url":null}`)},
	}
	for name, cred := range cases {
		t.Run(name, func(t *testing.T) {
			base, ok := KeyAddress(cred)
			if !ok || base != "" {
				t.Errorf("KeyAddress = (%q, %v), want (\"\", true)", base, ok)
			}
		})
	}
}

func TestKeyAddressUnreadable(t *testing.T) {
	bad := []string{
		`{"base_url":`,
		`"https://gateway.example"`,
		`[]`,
		`{"base_url":5}`,
		`{"base_url":"ftp://gateway.example"}`,
		`{"base_url":"gateway.example"}`,
		`{"base_url":"https://"}`,
		`{"base_url":"http://:80"}`,
		`{"base_url":"https://user:pass@gateway.example/v1"}`,
		`{"base_url":"://gateway.example"}`,
	}
	for _, raw := range bad {
		cred := &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: "sk-test", Data: json.RawMessage(raw)}
		base, ok := KeyAddress(cred)
		if ok || base != "" {
			t.Errorf("data %s: KeyAddress = (%q, %v), want (\"\", false)", raw, base, ok)
		}
	}
}

func TestUnderAddress(t *testing.T) {
	cases := []struct {
		name string
		raw  string
		base string
		want bool
	}{
		{"exact base", "https://gw.example/v1", "https://gw.example/v1", true},
		{"base with trailing slash", "https://gw.example/v1/", "https://gw.example/v1", true},
		{"path below base", "https://gw.example/v1/responses", "https://gw.example/v1", true},
		{"nested path below base", "https://gw.example/v1/a/b?k=v", "https://gw.example/v1", true},
		{"root base allows any path", "https://gw.example/v1/models", "https://gw.example", true},
		{"case insensitive scheme and host", "HTTPS://GW.EXAMPLE/v1/models", "https://gw.example/v1", true},
		{"default https port on target", "https://gw.example:443/v1/models", "https://gw.example/v1", true},
		{"default https port on base", "https://gw.example/v1/models", "https://gw.example:443/v1", true},
		{"default http port on target", "http://gw.example:80/v1/models", "http://gw.example/v1", true},
		{"default http port on base", "http://gw.example/v1/models", "http://gw.example:80/v1", true},
		{"explicit matching port", "https://gw.example:8443/v1/models", "https://gw.example:8443/v1", true},
		{"other scheme", "http://gw.example/v1/models", "https://gw.example/v1", false},
		{"other host", "https://other.example/v1/models", "https://gw.example/v1", false},
		{"near miss host suffix", "https://gw.example0/v1/models", "https://gw.example/v1", false},
		{"near miss host subdomain", "https://gw.example.evil.test/v1/models", "https://gw.example/v1", false},
		{"other port", "https://gw.example:8443/v1/models", "https://gw.example/v1", false},
		{"http port on https", "https://gw.example:80/v1/models", "https://gw.example/v1", false},
		{"sibling path prefix", "https://gw.example/v1x", "https://gw.example/v1", false},
		{"sibling path prefix deeper", "https://gw.example/v1x/models", "https://gw.example/v1", false},
		{"parent path", "https://gw.example/", "https://gw.example/v1", false},
		{"dot dot escape", "https://gw.example/v1/../v2", "https://gw.example/v1", false},
		{"encoded dot dot escape", "https://gw.example/v1/%2e%2e/v2", "https://gw.example/v1", false},
		{"encoded slash escape", "https://gw.example/v1/..%2fv2", "https://gw.example/v1", false},
		{"user info", "https://user@gw.example/v1/models", "https://gw.example/v1", false},
		{"user and password", "https://user:pass@gw.example/v1/models", "https://gw.example/v1", false},
		{"encoded backslash in path", "https://gw.example/v1/%5c../v2", "https://gw.example/v1", false},
		{"invalid base", "https://gw.example/v1", "not-a-url", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			u, err := url.Parse(tc.raw)
			if err != nil {
				t.Fatalf("url.Parse(%q): %v", tc.raw, err)
			}
			if got := UnderAddress(u, tc.base); got != tc.want {
				t.Errorf("UnderAddress(%q, %q) = %v, want %v", tc.raw, tc.base, got, tc.want)
			}
		})
	}

	rawBackslash := &url.URL{Scheme: "https", Host: "gw.example", Path: `/v1\..\v2`}
	if UnderAddress(rawBackslash, "https://gw.example/v1") {
		t.Error("UnderAddress accepted a raw backslash in the path")
	}
	if UnderAddress(nil, "https://gw.example/v1") {
		t.Error("UnderAddress accepted a nil URL")
	}
}

func TestLeaseKeyKeepsTheKeysAddress(t *testing.T) {
	bound := &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: "sk-gw"}
	BindKeyAddress(bound, "https://gateway.example/v1")
	lease, err := LeaseKey(bound)
	if err != nil {
		t.Fatal(err)
	}
	if got, ok := KeyAddress(lease); !ok || got != "https://gateway.example/v1" || lease.APIKey != "sk-gw" {
		t.Errorf("lease of a bound key: %+v, address (%q, %v); want the key bound to https://gateway.example/v1", lease, got, ok)
	}

	lease, err = LeaseKey(&protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: "sk-plain"})
	if err != nil || lease.Data != nil {
		t.Errorf("lease of an unbound key: %+v, %v; want no data", lease, err)
	}

	if lease, err := LeaseKey(&protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: "sk-x", Data: json.RawMessage(`{"base_url":"ftp://x"}`)}); err == nil {
		t.Errorf("lease of a key with an unreadable address: %+v, want an error", lease)
	}
}

func TestKeyAtAndKeyRedirect(t *testing.T) {
	under, _ := url.Parse("https://gw.example/v1/responses")
	other, _ := url.Parse("https://gw.example/v2/responses")
	if err := KeyAt(under, "https://gw.example/v1"); err != nil {
		t.Errorf("KeyAt under the address: %v", err)
	}
	if err := KeyAt(other, "https://gw.example/v1"); err == nil {
		t.Error("KeyAt outside the address: nil, want an error")
	}
	if err := KeyAt(other, ""); err != nil {
		t.Errorf("KeyAt for an unbound key: %v", err)
	}
	ctx := WithKeyAddress(context.Background(), "https://gw.example/v1")
	for u, want := range map[*url.URL]bool{under: true, other: false} {
		req, _ := http.NewRequestWithContext(ctx, http.MethodPost, u.String(), nil)
		if got := KeyRedirect(req); got != want {
			t.Errorf("KeyRedirect(%s) = %v, want %v", u, got, want)
		}
	}
	req, _ := http.NewRequest(http.MethodPost, other.String(), nil)
	if !KeyRedirect(req) {
		t.Error("KeyRedirect without a key address: false, want true")
	}
}
