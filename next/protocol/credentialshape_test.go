package protocol

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func TestRedactorKeepsDeclaredPublicData(t *testing.T) {
	c := &Credential{Kind: CredentialOAuth, AccessToken: "at-Qx7Rv2Lm9Tz4Wp8Ys3", Data: json.RawMessage(
		`{"environment":"production","account_id":"acct-0123456789","id_token":"idt-Lm9Tz4Wp8Ys3Nk6Df1","api_key":"dk-Wp8Ys3Nk6Df1Gh5Jc0"}`)}
	shape := &CredentialShape{Public: []string{"environment", "account_id", "api_key", "access_token", ""}}
	text := "env production, account acct-0123456789, id idt-Lm9Tz4Wp8Ys3Nk6Df1, key dk-Wp8Ys3Nk6Df1Gh5Jc0, token at-Qx7Rv2Lm9Tz4Wp8Ys3"
	got := NewRedactor(shape.WithoutPublic(c)).String(text)
	want := "env production, account acct-0123456789, id [redacted], key [redacted], token [redacted]"
	if got != want {
		t.Errorf("Redactor.String = %q, want %q", got, want)
	}
	if all := NewRedactor(c).String(text); strings.Contains(all, "production") || strings.Contains(all, "acct-0123456789") {
		t.Errorf("without a shape a data value stayed: %q", all)
	}
	if !strings.Contains(string(c.Data), "production") {
		t.Errorf("WithoutPublic changed its argument: %s", c.Data)
	}
}

func TestWithoutPublicReturnsTheCredentialWhenNothingIsDropped(t *testing.T) {
	c := &Credential{Kind: CredentialOAuth, Data: json.RawMessage(`{"id_token":"idt-Lm9Tz4Wp8Ys3Nk6Df1"}`)}
	for name, shape := range map[string]*CredentialShape{
		"nil":            nil,
		"absent member":  {Public: []string{"environment"}},
		"too long name":  {Public: []string{strings.Repeat("i", MaxIdentityKey+1)}},
		"credential key": {Public: []string{"refresh_token"}},
	} {
		if got := shape.WithoutPublic(c); got != c {
			t.Errorf("%s: WithoutPublic = %+v, want its argument", name, got)
		}
	}
	array := &Credential{Kind: CredentialOAuth, Data: json.RawMessage(`["production"]`)}
	if got := (&CredentialShape{Public: []string{"0"}}).WithoutPublic(array); got != array {
		t.Errorf("data that is not an object: WithoutPublic = %+v", got)
	}
}

func TestWithoutPublicKeepsTheSecretPartsOfAURL(t *testing.T) {
	c := &Credential{Kind: CredentialAPIKey, Data: json.RawMessage(`{"base_url":"https://gw-username:gw-pass-0123@gw.example/v1?model=m&key=Qx7Rv2Lm9Tz4Wp8Ys3"}`)}
	r := NewRedactor((&CredentialShape{Public: []string{"base_url"}}).WithoutPublic(c))
	in := "gw.example said: user gw-username, password gw-pass-0123, key Qx7Rv2Lm9Tz4Wp8Ys3, model m"
	if got, want := r.String(in), "gw.example said: user [redacted], password [redacted], key [redacted], model m"; got != want {
		t.Errorf("Redactor.String = %q, want %q", got, want)
	}
}

func TestWithoutPublicKeepsShortURLPartsPublic(t *testing.T) {
	c := &Credential{Kind: CredentialAPIKey, Data: json.RawMessage(`{"base_url":"https://user:pass@gw.example/v1"}`)}
	r := NewRedactor((&CredentialShape{Public: []string{"base_url"}}).WithoutPublic(c))
	in := `{"role":"user","note":"pass it on to https://user:pass@gw.example/v1"}`
	if got := r.String(in); got != in {
		t.Errorf("Redactor.String = %q, want it unchanged", got)
	}
}

func TestWithoutPublicKeepsObjectsAndSecretNamesWhole(t *testing.T) {
	c := &Credential{Kind: CredentialOAuth, Data: json.RawMessage(
		`{"meta":{"t":"tok-Qx7Rv2Lm9Tz4Wp8Ys3"},"list":["lst-Lm9Tz4Wp8Ys3Nk6Df1"],"id_token":"idt-Wp8Ys3Nk6Df1Gh5Jc0","token_uri":"https://oauth2.example/token"}`)}
	r := NewRedactor((&CredentialShape{Public: []string{"meta", "list", "id_token", "token_uri"}}).WithoutPublic(c))
	in := "tok-Qx7Rv2Lm9Tz4Wp8Ys3 lst-Lm9Tz4Wp8Ys3Nk6Df1 idt-Wp8Ys3Nk6Df1Gh5Jc0 https://oauth2.example/token"
	if got, want := r.String(in), "[redacted] [redacted] [redacted] https://oauth2.example/token"; got != want {
		t.Errorf("Redactor.String = %q, want %q", got, want)
	}
}

func TestSignInTokenReadsAKeyWithATokenPrefixAsASignIn(t *testing.T) {
	shape := &CredentialShape{TokenPrefixes: []string{"sk-ant-oat", "bad prefix", ""}}
	got := shape.SignInToken(Credential{Kind: CredentialAPIKey, APIKey: "sk-ant-oat01-made-up"})
	if want := (Credential{Kind: CredentialOAuth, AccessToken: "sk-ant-oat01-made-up"}); !reflect.DeepEqual(got, want) {
		t.Errorf("SignInToken = %+v, want %+v", got, want)
	}
}

func TestSignInTokenLeavesEveryOtherCredentialAlone(t *testing.T) {
	shape := &CredentialShape{TokenPrefixes: []string{"sk-ant-oat", "bad prefix", ""}}
	for name, c := range map[string]Credential{
		"another key":    {Kind: CredentialAPIKey, APIKey: "sk-ant-api03-made-up"},
		"a sign-in":      {Kind: CredentialOAuth, AccessToken: "sk-ant-oat01-made-up", RefreshToken: "r"},
		"a bound key":    {Kind: CredentialAPIKey, APIKey: "sk-ant-oat01-made-up", Data: json.RawMessage(`{"base_url":"https://gateway.example"}`)},
		"an empty key":   {Kind: CredentialAPIKey},
		"a spaced match": {Kind: CredentialAPIKey, APIKey: "bad prefix-made-up"},
	} {
		if got := shape.SignInToken(c); got.Kind != c.Kind || got.APIKey != c.APIKey || got.AccessToken != c.AccessToken || got.RefreshToken != c.RefreshToken {
			t.Errorf("%s: SignInToken = %+v, want %+v", name, got, c)
		}
	}
	key := Credential{Kind: CredentialAPIKey, APIKey: "sk-ant-oat01-made-up"}
	for name, s := range map[string]*CredentialShape{"nil": nil, "none declared": {}} {
		if got := s.SignInToken(key); !reflect.DeepEqual(got, key) {
			t.Errorf("%s shape: SignInToken = %+v, want the key", name, got)
		}
	}
}
