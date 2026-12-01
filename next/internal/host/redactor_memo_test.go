//go:build unix

package host

import (
	"context"
	"io"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
)

func oauthCredential(token string) *protocol.Credential {
	return &protocol.Credential{Kind: protocol.CredentialOAuth, AccessToken: token, RefreshToken: "rt-" + token[:200], Data: []byte(`{"id_token":"` + token + `"}`)}
}

func TestRedactorIsBuiltOncePerCredentialVersion(t *testing.T) {
	ext, err := Start(filepath.Join(fakePackage(t, "serve"), ManifestFile), Options{Log: io.Discard})
	if err != nil {
		t.Fatal(err)
	}
	defer ext.Stop()
	redactor := func(token string) *protocol.Redactor {
		s := ext.Generate(context.Background(), protocol.Account{ID: "a", Credential: oauthCredential(token)}, llm.Request{Model: "m"})
		defer s.Close()
		r := s.redact.base
		for ev := s.Next(); !ev.Terminal(); ev = s.Next() {
		}
		return r
	}
	first := strings.Repeat("eyJhbGciOiJSUzI1NiJ9abcdefghijklmnop", 60)
	second := strings.Repeat("eyJhbGciOiJSUzI1NiJ9qrstuvwxyzABCDEF", 60)
	a, b := redactor(first), redactor(first)
	if a != b {
		t.Error("two calls with the same credential built two redactors")
	}
	c := redactor(second)
	if c == a {
		t.Fatal("a call with a new credential reused the redactor of the old one")
	}
	if got := c.String("token " + second); got != "token "+protocol.Redacted {
		t.Errorf("the redactor after the credential changed turned the new token into %q", got)
	}
}

func BenchmarkCallRedactor(b *testing.B) {
	token := strings.Repeat("eyJhbGciOiJSUzI1NiJ9abcdefghijklmnop", 60)
	c := oauthCredential(token)
	b.Run("built each call", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			_ = protocol.NewRedactor(c, nil)
		}
	})
	b.Run("memoized", func(b *testing.B) {
		e := &Extension{}
		b.ReportAllocs()
		for b.Loop() {
			_ = e.redactorFor("account a", c, nil)
		}
	})
}
