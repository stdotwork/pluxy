package host

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/sdk/llm"
	"github.com/stdotwork/pluxy/sdk/payload"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

func declaringInfo(minor int) protocol.Info {
	return protocol.Info{
		ProtocolMinor:   minor,
		Catalogue:       &protocol.Catalogue{Providers: []string{"p"}},
		PayloadChannel:  "chan",
		ModelLists:      []string{"x.models"},
		KeepsLiteOutput: true,
		Credential:      &protocol.CredentialShape{Public: []string{"base_url"}},
		LoginMethods: []protocol.LoginMethod{
			{Method: "plain", Kind: "api_key"},
			{Method: "file", Kind: "api_key", File: &protocol.LoginFile{Import: "vertex", Input: "json"}},
		},
	}
}

func TestDeclaredClearsWhatProtocolBelow47CannotCarry(t *testing.T) {
	t.Parallel()
	old := declared(declaringInfo(protocol.DeclaresMinor - 1))
	if old.Catalogue != nil || old.PayloadChannel != "" || old.ModelLists != nil || old.KeepsLiteOutput || old.Credential != nil {
		t.Errorf("minor 46 kept a declaration: %+v", old)
	}
	for _, m := range old.LoginMethods {
		if m.File != nil {
			t.Errorf("minor 46 kept the file of login method %q", m.Method)
		}
	}
	if len(old.LoginMethods) != 2 {
		t.Errorf("minor 46 login methods = %+v, want both kept", old.LoginMethods)
	}

	in := declaringInfo(protocol.DeclaresMinor - 1)
	declared(in)
	if in.LoginMethods[1].File == nil {
		t.Error("declared changed the login methods of its argument")
	}

	cur := declared(declaringInfo(protocol.DeclaresMinor))
	if cur.Catalogue == nil || cur.PayloadChannel != "chan" || !slices.Equal(cur.ModelLists, []string{"x.models"}) || !cur.KeepsLiteOutput || cur.LoginMethods[1].File == nil {
		t.Errorf("minor 47 lost a declaration: %+v", cur)
	}
}

func TestDeclaredClearsHeadersWithReplyBelow74(t *testing.T) {
	t.Parallel()
	for minor, want := range map[int]bool{protocol.HeadersWithReplyMinor - 1: false, protocol.HeadersWithReplyMinor: true} {
		if got := declared(protocol.Info{ProtocolMinor: minor, HeadersWithReply: true}).HeadersWithReply; got != want {
			t.Errorf("minor %d: headers_with_reply is %v, want %v", minor, got, want)
		}
	}
}

func TestDeclaredClearsTheCredentialShapeBelow54(t *testing.T) {
	t.Parallel()
	if got := declared(declaringInfo(protocol.CredentialShapeMinor - 1)); got.Credential != nil || got.Catalogue == nil {
		t.Errorf("minor 53: credential %+v, catalogue %+v; want the credential shape cleared and the rest kept", got.Credential, got.Catalogue)
	}
	if got := declared(declaringInfo(protocol.CredentialShapeMinor)); got.Credential == nil || !slices.Equal(got.Credential.Public, []string{"base_url"}) {
		t.Errorf("minor 54 lost the credential shape: %+v", got.Credential)
	}
}

func TestDeclaredClearsTheEndpointFormatsBelow59(t *testing.T) {
	t.Parallel()
	info := declaringInfo(protocol.EndpointFormatsMinor - 1)
	info.EndpointFormats = []string{"openai.rest"}
	if got := declared(info); got.EndpointFormats != nil || got.Credential == nil {
		t.Errorf("minor 58: endpoint formats %v, credential %+v; want the formats cleared and the rest kept", got.EndpointFormats, got.Credential)
	}
	info.ProtocolMinor = protocol.EndpointFormatsMinor
	if got := declared(info); !slices.Equal(got.EndpointFormats, []string{"openai.rest"}) {
		t.Errorf("minor 59 lost the endpoint formats: %v", got.EndpointFormats)
	}
}

func TestDeclaredKeepsLoginAccessFrom67AndOnlyKnownValues(t *testing.T) {
	t.Parallel()
	info := declaringInfo(protocol.LoginAccessMinor - 1)
	info.LoginMethods = []protocol.LoginMethod{
		{Method: "a", Kind: protocol.LoginAPIKey, Access: protocol.AccessSubscription},
		{Method: "b", Kind: protocol.LoginAPIKey, Access: protocol.AccessKey},
		{Method: "c", Kind: protocol.LoginAPIKey, Access: "free"},
		{Method: "d", Kind: protocol.LoginBrowser},
	}
	access := func(info protocol.Info) []string {
		var got []string
		for _, m := range declared(info).LoginMethods {
			got = append(got, m.Access)
		}
		return got
	}
	if got := access(info); !slices.Equal(got, []string{"", "", "", ""}) {
		t.Errorf("minor 66: access %q, want none kept", got)
	}
	info.ProtocolMinor = protocol.LoginAccessMinor
	if got := access(info); !slices.Equal(got, []string{protocol.AccessSubscription, protocol.AccessKey, "", ""}) {
		t.Errorf("minor 67: access %q, want the two known values kept and the unknown one dropped", got)
	}
	if info.LoginMethods[0].Access != protocol.AccessSubscription || info.LoginMethods[2].Access != "free" {
		t.Errorf("declared changed the extension's own methods: %+v", info.LoginMethods)
	}
}

func TestDeclaredKeepsLoginAboutAndMoreFrom71(t *testing.T) {
	t.Parallel()
	long := strings.Repeat("x", protocol.MaxLoginAbout+1)
	info := declaringInfo(protocol.LoginAboutMinor - 1)
	info.LoginMethods = []protocol.LoginMethod{
		{Method: "a", Kind: protocol.LoginBrowser, About: "For most people."},
		{Method: "b", Kind: protocol.LoginBrowser, About: "For a few.", More: true},
		{Method: "c", Kind: protocol.LoginBrowser, About: long, More: true},
	}
	shown := func(info protocol.Info) []string {
		var got []string
		for _, m := range declared(info).LoginMethods {
			got = append(got, fmt.Sprintf("%s %t", m.About, m.More))
		}
		return got
	}
	if got := shown(info); !slices.Equal(got, []string{" false", " false", " false"}) {
		t.Errorf("minor 70: %q, want no about and no more", got)
	}
	info.ProtocolMinor = protocol.LoginAboutMinor
	if got := shown(info); !slices.Equal(got, []string{"For most people. false", "For a few. true", " true"}) {
		t.Errorf("minor 71: %q, want each kept, and an about over the limit dropped", got)
	}
	if info.LoginMethods[2].About != long {
		t.Errorf("declared changed the extension's own methods: %+v", info.LoginMethods[2])
	}
}

func TestDeclaredKeepsTokenPrefixesFrom68(t *testing.T) {
	t.Parallel()
	info := declaringInfo(protocol.TokenPrefixesMinor - 1)
	info.Credential = &protocol.CredentialShape{KeyPrefixes: []string{"sk-"}, TokenPrefixes: []string{"sk-ant-oat"}}
	got := declared(info).Credential
	if got == nil || len(got.TokenPrefixes) != 0 || len(got.KeyPrefixes) != 1 {
		t.Errorf("minor 67: credential = %+v, want the key prefixes and no token prefixes", got)
	}
	if len(info.Credential.TokenPrefixes) != 1 {
		t.Errorf("declared changed the extension's own shape: %+v", info.Credential)
	}
	info.ProtocolMinor = protocol.TokenPrefixesMinor
	if got := declared(info).Credential; got == nil || len(got.TokenPrefixes) != 1 {
		t.Errorf("minor 68: credential = %+v, want the token prefixes kept", got)
	}
}

func payloadFrom(t *testing.T, id, channel string) *payload.Rules {
	t.Helper()
	rules := &payload.Rules{Override: []payload.Rule{
		{Models: []payload.Model{{Name: "m", Protocol: "wanted"}}, Params: map[string]any{"a": 1}},
	}}
	e := &Extension{manifest: &Manifest{ID: id}, info: protocol.Info{ProtocolMinor: protocol.Minor, PayloadChannel: channel}, opts: Options{Payload: func() *payload.Rules { return rules }}}
	got, lerr := e.payload(context.Background(), llm.Request{Model: "m"}, payloadMinor)
	if lerr != nil {
		t.Fatalf("payload: %v", lerr)
	}
	return got
}

func TestPayloadChannelIsTheDeclaredOneOrTheLastPartOfTheID(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name, id, channel string
		matches           bool
	}{
		{"default", "pluxy/wanted", "", true},
		{"default for another ID", "pluxy/other", "", false},
		{"declared", "pluxy/other", "wanted", true},
		{"declared replaces the default", "pluxy/wanted", "other", false},
	} {
		if got := payloadFrom(t, c.id, c.channel) != nil; got != c.matches {
			t.Errorf("%s: rules selected = %v, want %v", c.name, got, c.matches)
		}
	}
}

func TestDeclaredClearsTheKeyEndpointFormatsBelow76(t *testing.T) {
	t.Parallel()
	for minor, want := range map[int]int{protocol.KeyEndpointFormatsMinor - 1: 0, protocol.KeyEndpointFormatsMinor: 1} {
		if got := declared(protocol.Info{ProtocolMinor: minor, KeyEndpointFormats: []string{"openai.rest"}}).KeyEndpointFormats; len(got) != want {
			t.Errorf("minor %d: key_endpoint_formats is %v, want %d", minor, got, want)
		}
	}
}
