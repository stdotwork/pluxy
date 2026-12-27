package main

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stdotwork/pluxy/management"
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

func TestLinkProvidersChecksTheLinkUntilInstallationEnds(t *testing.T) {
	restore := providersPoll
	t.Cleanup(func() { providersPoll = restore })
	providersPoll = time.Millisecond
	const linked = `{"state":"linked",` + askedHome + `,"linked_at":"2026-12-01T00:00:00Z"`
	const installing = linked + `,"providers":[{"id":"acme/chat","state":"installing"}]}`
	const done = linked + `}`
	const changed = `{"state":"linked",` + otherHome + `}`
	const ended = `{"state":"none"}`
	const gate = linked + `,"providers":[{"id":"acme/chat","state":"needs_ok","gate":{"id":"acme/chat","version":"1","sha256":"abc","tier":"unverified"}}]}`
	submitted := []cannedReply{{http.StatusAccepted, installing}}
	for _, tc := range []struct {
		name      string
		post, get []cannedReply
		code      int
		want      string
	}{
		{"ended", submitted, []cannedReply{ok(ended)}, exitChange, "pluxy link status"},
		{"ended at submission", []cannedReply{{http.StatusAccepted, ended}}, []cannedReply{ok(done)}, exitChange, "pluxy link status"},
		{"new link waiting", submitted, []cannedReply{ok(waitingHere)}, exitChange, "pluxy link status"},
		{"another home", submitted, []cannedReply{ok(installing), ok(changed)}, exitChange, "pluxy link status"},
		{"home lost", submitted, []cannedReply{ok(`{"state":"linked"}`)}, exitChange, "pluxy link status"},
		{"linked again", submitted, []cannedReply{ok(linkedByCode)}, exitChange, "pluxy link status"},
		{"changed during consent", []cannedReply{{202, installing}, {202, changed}}, []cannedReply{ok(gate), ok(changed)}, exitChange, "pluxy link status"},
		{"changed address", submitted, []cannedReply{ok(installing), ok(strings.Replace(done, "1.20", "1.21", 1))}, exitOK, "has every provider"},
		{"failed", submitted, []cannedReply{ok(strings.Replace(installing, "installing", "failed", 1))}, exitFailed, "failed, tries again"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv, calls := scriptedCore(t, map[string][]cannedReply{"POST /link/providers": tc.post, "GET /link": tc.get})
			out, errOut, code := runLogs(srv, false, "link", "providers", "--sha256", "abc")
			if code != tc.code || !strings.Contains(out+errOut, tc.want) || code != 0 && strings.Contains(out, "has every provider") {
				t.Errorf("link providers: %d %q %q after %v", code, out, errOut, calls())
			}
		})
	}
}

func TestLinkProvidersStillInstallingWhenTheWaitEnds(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const busy = `{"state":"linked","home":{"core_id":"h"},"providers":[{"id":"acme/chat","state":"installing"}]}`
		client := &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(busy)), Request: r}, nil
		})}
		var out strings.Builder
		x := &invocation{ctx: t.Context(), client: &management.Client{URL: "http://localhost", HTTP: client}, stdout: &out, json: true}
		err := runLinkProviders(x)
		if err == nil || exitCode(err, false) != exitWaiting || !strings.Contains(err.Error(), "pluxy link status") || !strings.Contains(out.String(), `"state":"installing"`) {
			t.Errorf("link providers --json: %v, %s", err, &out)
		}
	})
}
