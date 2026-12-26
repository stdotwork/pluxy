package main

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestLinkProvidersShowsAnUnverifiedProviderAndInstallsItOnceItsDigestIsGiven(t *testing.T) {
	restore := providersPoll
	t.Cleanup(func() { providersPoll = restore })
	providersPoll = time.Millisecond
	var bodies []string
	allowed := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			b, _ := io.ReadAll(r.Body)
			bodies = append(bodies, strings.TrimSpace(string(b)))
			allowed = strings.Contains(string(b), "allow")
		}
		if allowed {
			io.WriteString(w, `{"state":"linked"}`)
			return
		}
		io.WriteString(w, `{"state":"linked","providers":[{"id":"acme/chat","state":"needs_ok","why":"w","gate":{"id":"acme/chat","version":"1.0.0","sha256":"abc","source":{"kind":"url","url":"https://acme.example/index.json"},"permissions":[],"tier":"unverified","notice":"n"}}]}`)
	}))
	t.Cleanup(srv.Close)
	env := func(k string) string {
		return map[string]string{"PLUXY_URL": srv.URL, "PLUXY_MANAGEMENT_KEY": "mgmt-secret"}[k]
	}
	var out, errOut bytes.Buffer
	if code := runCLI([]string{"link", "providers"}, &out, &errOut, env); code == 0 || !strings.Contains(errOut.String(), "--sha256 abc") || !strings.Contains(out.String(), "acme/chat") {
		t.Fatalf("exit %d without the OK\n%s%s", code, &out, &errOut)
	}
	out.Reset()
	if code := runCLI([]string{"link", "providers", "--sha256", "abc"}, &out, &errOut, env); code != 0 || !strings.Contains(out.String(), "has every provider") {
		t.Fatalf("exit %d with the OK\n%s%s", code, &out, &errOut)
	}
	if last := bodies[len(bodies)-1]; last != `{"allow":[{"id":"acme/chat","sha256":"abc"}]}` {
		t.Errorf("sent %s", last)
	}
}
