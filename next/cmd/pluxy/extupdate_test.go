package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/management"
)

type fakeUpdatesCore struct {
	setup   string
	applied []management.SetupApplyRequest
	updates []management.UpdateRequest
}

func (f *fakeUpdatesCore) serve(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		switch r.Method + " " + strings.TrimPrefix(r.URL.Path, management.Prefix) {
		case "GET /setup":
			w.Write([]byte(f.setup))
		case "POST /setup/apply":
			var req management.SetupApplyRequest
			json.Unmarshal(body, &req)
			f.applied = append(f.applied, req)
			json.NewEncoder(w).Encode(management.SetupApplyReply{Results: []management.SetupApplyResult{}, UpdateCheck: req.UpdateCheck})
		case "POST /packages/updates/check":
			w.Write([]byte(`{"checked_at":"2026-12-01T08:00:00Z","updates":[{"id":"acme/x","installed":"1.0.0","version":"1.1.0","tier":"unverified"}],"errors":[]}`))
		case "POST /packages/acme/x/update":
			var req management.UpdateRequest
			json.Unmarshal(body, &req)
			f.updates = append(f.updates, req)
			if !req.AllowUnverified {
				w.WriteHeader(http.StatusConflict)
				w.Write([]byte(`{"error":{"code":"unverified","message":"acme/x 1.1.0 is unverified"},"gate":{"id":"acme/x","version":"1.1.0","source":{"kind":"registry","registry":"home"},"sha256":"shown-sha","tier":"unverified","notice":"It runs as you."}}`))
				return
			}
			w.Write([]byte(`{"package":{"id":"acme/x","version":"1.1.0","source":{"kind":"registry","registry":"home"},"enabled":true,"state":"active","tier":"unverified"}}`))
		default:
			w.WriteHeader(http.StatusNotFound)
			w.Write([]byte(`{"error":{"code":"not_found","message":"nope"}}`))
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func runUpdatesCLI(srv *httptest.Server, stdin string, tty bool, args ...string) (string, string, int) {
	env := func(k string) string {
		return map[string]string{"PLUXY_URL": srv.URL, "PLUXY_MANAGEMENT_KEY": "mgmt-secret"}[k]
	}
	var out, errOut bytes.Buffer
	code := runCLIWithInput(args, strings.NewReader(stdin), &out, &errOut, env, tty)
	return out.String(), errOut.String(), code
}

const updateQuestion = "Check extensions for updates once a day? This also turns off any extension withdrawn for safety. [y/N]: "

func setupReply(check, asked bool) string {
	b, _ := json.Marshal(management.Setup{Found: management.SetupFound{Clients: []management.SetupClient{}, SignIns: []management.SetupSignIn{}, Imports: []management.SetupImport{}},
		Picks: []management.SetupPick{}, UpdateCheck: check, UpdateCheckAsked: asked})
	return string(b)
}

func TestSetupAsksOnceAboutTheUpdateCheck(t *testing.T) {
	for _, c := range []struct {
		name         string
		check, asked bool
		tty          bool
		stdin        string
		want         *bool
	}{
		{"answered yes", false, false, true, "y\n", new(true)},
		{"answered no", false, false, true, "n\n", new(false)},
		{"answered before", false, true, true, "y\n", nil},
		{"already on", true, false, true, "y\n", nil},
		{"not a terminal", false, false, false, "y\n", nil},
	} {
		f := &fakeUpdatesCore{setup: setupReply(c.check, c.asked)}
		_, errOut, code := runUpdatesCLI(f.serve(t), c.stdin, c.tty, "setup")
		asked := strings.Contains(errOut, updateQuestion)
		if code != 0 || asked != (c.want != nil) {
			t.Errorf("%s: code %d, asked %v; stderr %q", c.name, code, asked, errOut)
			continue
		}
		if c.want == nil {
			if len(f.applied) != 0 {
				t.Errorf("%s: core was sent %+v", c.name, f.applied)
			}
			continue
		}
		if len(f.applied) != 1 || f.applied[0].UpdateCheck == nil || *f.applied[0].UpdateCheck != *c.want || len(f.applied[0].Picks) != 0 {
			t.Errorf("%s: core was sent %+v, want only update_check %v", c.name, f.applied, *c.want)
		}
	}
}

func TestSetupApplyUpdateCheckFlag(t *testing.T) {
	for args, want := range map[string]bool{"--update-check": true, "--update-check=false": false, "--update-check=true": true} {
		f := &fakeUpdatesCore{setup: setupReply(false, false)}
		out, errOut, code := runUpdatesCLI(f.serve(t), "", false, "setup", "apply", args)
		if code != 0 || len(f.applied) != 1 || f.applied[0].UpdateCheck == nil || *f.applied[0].UpdateCheck != want {
			t.Errorf("setup apply %s: code %d sent %+v out %q err %q", args, code, f.applied, out, errOut)
		}
	}
}

func TestExtUpdateAsksBeforeAnUnverifiedUpdate(t *testing.T) {
	f := &fakeUpdatesCore{}
	srv := f.serve(t)
	out, errOut, code := runUpdatesCLI(srv, "y\n", true, "ext", "update")
	if code != 0 || !strings.Contains(errOut, "Install it? [y/N]") || len(f.updates) != 2 || f.updates[0].AllowUnverified || f.updates[0].ExpectSHA256 != "" || !f.updates[1].AllowUnverified || f.updates[1].ExpectSHA256 != "shown-sha" ||
		!strings.Contains(out, "acme/x 1.1.0 installed from registry home") {
		t.Fatalf("ext update on a terminal, answering y: code %d updates %+v out %q err %q", code, f.updates, out, errOut)
	}

	f.updates = nil
	if _, errOut, code := runUpdatesCLI(srv, "", false, "ext", "update"); code != exitChange || len(f.updates) != 1 || !strings.Contains(errOut, "--sha256 shown-sha") {
		t.Errorf("ext update with no terminal: code %d updates %+v err %q", code, f.updates, errOut)
	}
	f.updates = nil
	if _, _, code := runUpdatesCLI(srv, "", false, "ext", "update", "--unverified", "acme/x"); code != exitChange || len(f.updates) != 1 || f.updates[0].AllowUnverified {
		t.Errorf("ext update --unverified acme/x with no terminal: code %d updates %+v", code, f.updates)
	}
	f.updates = nil
	if _, _, code := runUpdatesCLI(srv, "", true, "ext", "update", "--unverified", "acme/x"); code != 0 || len(f.updates) != 2 || !f.updates[1].AllowUnverified || f.updates[1].ExpectSHA256 != "shown-sha" {
		t.Errorf("ext update --unverified acme/x on a terminal: code %d updates %+v", code, f.updates)
	}
	f.updates = nil
	if _, _, code := runUpdatesCLI(srv, "", false, "ext", "update", "--sha256", "shown-sha", "acme/x"); code != 0 || len(f.updates) != 2 || !f.updates[1].AllowUnverified || f.updates[1].ExpectSHA256 != "shown-sha" {
		t.Errorf("ext update --sha256 shown-sha acme/x: code %d updates %+v", code, f.updates)
	}
	f.updates = nil
	if _, errOut, code := runUpdatesCLI(srv, "", false, "ext", "update", "acme/y"); code != exitNotFound || len(f.updates) != 0 {
		t.Errorf("ext update of a package with no update: code %d updates %+v err %q", code, f.updates, errOut)
	}
	out, _, code = runUpdatesCLI(srv, "", false, "ext", "update", "--check")
	if code != 0 || len(f.updates) != 0 || !strings.Contains(lineContaining(out, "acme/x"), "1.0.0") || !strings.Contains(lineContaining(out, "acme/x"), "1.1.0") {
		t.Errorf("ext update --check: code %d updates %+v out %q", code, f.updates, out)
	}
}

func lineContaining(out, needle string) string {
	for _, l := range strings.Split(out, "\n") {
		if strings.Contains(l, needle) {
			return l
		}
	}
	return ""
}

func TestExtUpdateSaysEachRefusedUpdateOnce(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := strings.TrimPrefix(r.URL.Path, management.Prefix)
		switch {
		case path == "/packages/updates/check":
			w.Write([]byte(`{"checked_at":"2026-12-01T08:00:00Z","updates":[{"id":"acme/x","installed":"1.0.0","version":"1.1.0","tier":"unverified"},{"id":"acme/y","installed":"1.0.0","version":"1.1.0","tier":"unverified"}],"errors":[]}`))
		case strings.HasSuffix(path, "/update"):
			id := strings.TrimSuffix(strings.TrimPrefix(path, "/packages/"), "/update")
			w.WriteHeader(http.StatusConflict)
			w.Write([]byte(`{"error":{"code":"unverified","message":"` + id + ` 1.1.0 is unverified"},"gate":{"id":"` + id + `","version":"1.1.0","source":{"kind":"registry","registry":"home"},"sha256":"sha-of-` + id + `","tier":"unverified","notice":"It runs as you."}}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)

	_, errOut, code := runUpdatesCLI(srv, "", false, "ext", "update")
	if code != exitChange || strings.Count(errOut, "--sha256 sha-of-acme/y") != 1 || strings.Count(errOut, "--sha256 sha-of-acme/x") != 1 ||
		!strings.Contains(errOut, "pluxy: 2 of 2 updates were not installed\n") || strings.Contains(errOut, "acme/x 1.1.0: acme/x") {
		t.Errorf("ext update with two refused updates: code %d, stderr:\n%s\nwant each refusal once and a summary line", code, errOut)
	}

	_, errOut, code = runUpdatesCLI(srv, "", false, "ext", "update", "--json")
	if code != exitChange || strings.Count(errOut, `"sha256":"sha-of-acme/y"`) != 1 || strings.Count(errOut, `"sha256":"sha-of-acme/x"`) != 1 ||
		!strings.Contains(errOut, `{"error":{"code":"unverified","message":"2 of 2 updates were not installed"}}`) || strings.Contains(errOut, "acme/x 1.1.0: acme/x") {
		t.Errorf("ext update --json with two refused updates: code %d, stderr:\n%s\nwant each gate once and a summary line", code, errOut)
	}
}
