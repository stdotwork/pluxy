package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/internal/packages"
	"github.com/stdotwork/pluxy/next/management"
)

const (
	shownDigest = "5b5f1d0c5b0a4a9a8f4e8d5d3c9d3a1f0e7b6c5d4e3f2a1b0c9d8e7f6a5b4c3d"
	otherDigest = "a1a1d0c5b0a4a9a8f4e8d5d3c9d3a1f0e7b6c5d4e3f2a1b0c9d8e7f6a5b4c3d"
)

func unverifiedGate(id, version, digest string, source packages.Source) packages.Gate {
	return packages.Gate{ID: id, Version: version, Source: source, Title: "Themes", Summary: "adds themes", Kinds: []string{"theme"}, Permissions: []string{"read files"},
		SHA256: digest, Tier: packages.TierUnverified, Notice: packages.UnverifiedNotice}
}

type consentCore struct {
	gates      map[string]packages.Gate
	conflict   string
	installs   []management.InstallRequest
	uploads    []url.Values
	updates    map[string][]management.UpdateRequest
	pins       []management.PinRequest
	setups     []management.SetupApplyRequest
	updateIDs  []string
	setupGates map[string]packages.Gate
}

func (f *consentCore) reply(w http.ResponseWriter, g packages.Gate, allow bool, expect string) bool {
	if !allow {
		w.WriteHeader(http.StatusConflict)
		json.NewEncoder(w).Encode(management.GateReply{Error: map[string]string{"code": "unverified", "message": "unverified"}, Gate: g})
		return false
	}
	if f.conflict != "" || (expect != "" && expect != g.SHA256) {
		w.WriteHeader(http.StatusConflict)
		msg := f.conflict
		if msg == "" {
			msg = "the package changed since it was shown"
		}
		json.NewEncoder(w).Encode(map[string]any{"error": map[string]string{"code": "conflict", "message": msg}})
		return false
	}
	return true
}

func (f *consentCore) serve(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		path := strings.TrimPrefix(r.URL.Path, management.Prefix)
		installed := func(id, version string) {
			w.Write([]byte(`{"package":{"id":"` + id + `","version":"` + version + `","state":"active","source":{"kind":"folder"},"tier":"unverified"}}` + "\n"))
		}
		switch {
		case r.Method == "POST" && path == "/packages":
			var req management.InstallRequest
			json.Unmarshal(body, &req)
			f.installs = append(f.installs, req)
			g := f.gates["install"]
			if f.reply(w, g, req.AllowUnverified, req.ExpectSHA256) {
				installed(g.ID, g.Version)
			}
		case r.Method == "POST" && path == "/packages/upload":
			q := r.URL.Query()
			f.uploads = append(f.uploads, q)
			g := f.gates["upload"]
			if len(body) == 0 {
				t.Errorf("upload with no body")
			}
			if f.reply(w, g, q.Get("allow_unverified") == "true", q.Get("expect_sha256")) {
				installed(g.ID, g.Version)
			}
		case r.Method == "POST" && path == "/packages/updates/check":
			var ups []string
			for _, id := range f.updateIDs {
				ups = append(ups, `{"id":"`+id+`","installed":"1.0.0","version":"1.1.0","tier":"unverified"}`)
			}
			w.Write([]byte(`{"checked_at":"2026-12-01T08:00:00Z","updates":[` + strings.Join(ups, ",") + `],"errors":[]}`))
		case r.Method == "POST" && strings.HasSuffix(path, "/update"):
			id := strings.TrimSuffix(strings.TrimPrefix(path, "/packages/"), "/update")
			var req management.UpdateRequest
			json.Unmarshal(body, &req)
			if f.updates == nil {
				f.updates = map[string][]management.UpdateRequest{}
			}
			f.updates[id] = append(f.updates[id], req)
			if f.reply(w, f.gates[id], req.AllowUnverified, req.ExpectSHA256) {
				installed(id, "1.1.0")
			}
		case r.Method == "POST" && strings.HasSuffix(path, "/pin"):
			var req management.PinRequest
			json.Unmarshal(body, &req)
			f.pins = append(f.pins, req)
			if f.reply(w, f.gates["pin"], req.AllowUnverified, req.ExpectSHA256) {
				installed("acme/x", req.Version)
			}
		case r.Method == "POST" && path == "/setup/apply":
			var req management.SetupApplyRequest
			json.Unmarshal(body, &req)
			f.setups = append(f.setups, req)
			var reply management.SetupApplyReply
			for _, id := range req.Picks {
				g := f.setupGates[id]
				consent := -1
				for i, c := range req.Consents {
					if c.ID == id {
						consent = i
					}
				}
				switch {
				case consent >= 0 && req.Consents[consent].ExpectSHA256 == g.SHA256:
					reply.Results = append(reply.Results, management.SetupApplyResult{ID: id, Status: management.SetupApplyDone, Package: &management.Package{Installed: packages.Installed{ID: id, Version: g.Version}, State: "active"}})
				case consent >= 0:
					reply.Results = append(reply.Results, management.SetupApplyResult{ID: id, Status: management.SetupApplyError, Error: "changed since it was shown"})
				default:
					gate := g
					reply.Results = append(reply.Results, management.SetupApplyResult{ID: id, Status: management.SetupApplyUnverified, Gate: &gate})
				}
			}
			json.NewEncoder(w).Encode(reply)
		default:
			w.WriteHeader(http.StatusNotFound)
			w.Write([]byte(`{"error":{"code":"not_found","message":"nope"}}`))
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func runConsentCLI(srv *httptest.Server, stdin string, tty bool, args ...string) (string, string, int) {
	env := func(k string) string {
		return map[string]string{"PLUXY_URL": srv.URL, "PLUXY_MANAGEMENT_KEY": "mgmt-secret"}[k]
	}
	var out, errOut bytes.Buffer
	code := runCLIWithInput(args, strings.NewReader(stdin), &out, &errOut, env, tty)
	return out.String(), errOut.String(), code
}

func folderCore(t *testing.T) (*consentCore, *httptest.Server, string) {
	t.Helper()
	dir := t.TempDir()
	f := &consentCore{gates: map[string]packages.Gate{"install": unverifiedGate("acme/themes", "1.4.0", shownDigest, packages.Source{Kind: packages.SourceFolder, Path: dir})}}
	return f, f.serve(t), dir
}

func TestFolderInstallWithNoFlagAndNoTerminalShowsTheFactsAndInstallsNothing(t *testing.T) {
	f, srv, dir := folderCore(t)
	out, errOut, code := runConsentCLI(srv, "", false, "ext", "install", dir)
	if code != exitChange || out != "" || len(f.installs) != 1 || f.installs[0].AllowUnverified {
		t.Fatalf("code %d out %q requests %+v err %q", code, out, f.installs, errOut)
	}
	for _, want := range []string{"acme/themes 1.4.0", "Adds: theme", "Asks to: read files", "Digest: " + shownDigest, "run again with --sha256 " + shownDigest} {
		if !strings.Contains(errOut, want) {
			t.Errorf("stderr lacks %q: %q", want, errOut)
		}
	}
	if strings.Contains(errOut, "[y/N]") {
		t.Errorf("asked a question with no terminal: %q", errOut)
	}
}

func TestGateOutputSaysWhenAPackageReadsPrompts(t *testing.T) {
	const line = "Reads: the text of your requests (a virtual model is sent each request's last message)"
	for name, reads := range map[string]bool{"reads prompts": true, "does not read prompts": false} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			g := unverifiedGate("acme/router", "1.0.0", shownDigest, packages.Source{Kind: packages.SourceFolder, Path: dir})
			g.ReadsPrompt = reads
			f := &consentCore{gates: map[string]packages.Gate{"install": g}}
			srv := f.serve(t)
			_, errOut, code := runConsentCLI(srv, "", false, "ext", "install", dir)
			if code != exitChange {
				t.Fatalf("code = %d, err = %q", code, errOut)
			}
			if got := strings.Contains(errOut, line); got != reads {
				t.Errorf("stderr contains %q = %v, want %v:\n%s", line, got, reads, errOut)
			}
		})
	}
}

func TestFolderInstallWithTheDigestCoreShowedRetriesBoundToIt(t *testing.T) {
	f, srv, dir := folderCore(t)
	out, errOut, code := runConsentCLI(srv, "", false, "ext", "install", "--sha256", otherDigest, "--sha256", shownDigest, dir)
	if code != 0 || len(f.installs) != 2 || !strings.Contains(out, "acme/themes 1.4.0 installed") {
		t.Fatalf("code %d out %q requests %+v err %q", code, out, f.installs, errOut)
	}
	if errOut != "" {
		t.Errorf("stderr = %q, want the facts agreed to by digest not shown again", errOut)
	}
	if first := f.installs[0]; first.AllowUnverified || first.ExpectSHA256 != "" {
		t.Errorf("first request = %+v, want no consent", first)
	}
	if retry := f.installs[1]; !retry.AllowUnverified || retry.ExpectSHA256 != shownDigest || retry.Version != "1.4.0" {
		t.Errorf("retry = %+v, want allow_unverified, expect_sha256 %s and version 1.4.0", retry, shownDigest)
	}
}

func TestFolderInstallWithAnotherDigestIsRefusedAndSaysWhatCoreShowsNow(t *testing.T) {
	f, srv, dir := folderCore(t)
	out, errOut, code := runConsentCLI(srv, "", false, "ext", "install", "--sha256", otherDigest, dir)
	if code != exitChange || out != "" || len(f.installs) != 1 {
		t.Fatalf("code %d out %q requests %+v err %q", code, out, f.installs, errOut)
	}
	for _, want := range []string{"Digest: " + shownDigest, "changed since it was shown", "Nothing was installed", "--sha256 " + shownDigest} {
		if !strings.Contains(errOut, want) {
			t.Errorf("stderr lacks %q: %q", want, errOut)
		}
	}
}

func TestUnverifiedFlagAloneNeedsATerminalWhereCoreShowsADigest(t *testing.T) {
	f, srv, dir := folderCore(t)
	_, errOut, code := runConsentCLI(srv, "", false, "ext", "install", "--unverified", dir)
	if code != exitChange || len(f.installs) != 1 || !strings.Contains(errOut, "--sha256 "+shownDigest) {
		t.Errorf("--unverified with no terminal: code %d requests %+v err %q", code, f.installs, errOut)
	}
	f.installs = nil
	_, errOut, code = runConsentCLI(srv, "y\n", true, "ext", "install", "--unverified", "--json", dir)
	if code != exitChange || len(f.installs) != 1 || !strings.Contains(errOut, shownDigest) {
		t.Errorf("--unverified --json on a terminal: code %d requests %+v err %q", code, f.installs, errOut)
	}
}

func TestGitInstallConsentShowsCommitAndNeedsDigestWithoutATerminal(t *testing.T) {
	const commit = "0123456789abcdef0123456789abcdef01234567"
	f := &consentCore{gates: map[string]packages.Gate{"install": unverifiedGate("acme/themes", "1.4.0", shownDigest,
		packages.Source{Kind: packages.SourceGit, URL: "https://example.com/themes.git", Commit: commit})}}
	srv := f.serve(t)
	_, errOut, code := runConsentCLI(srv, "", false, "ext", "install", "git+https://example.com/themes.git")
	if code != exitChange || len(f.installs) != 1 || !strings.Contains(errOut, "Digest: "+shownDigest) ||
		!strings.Contains(errOut, "Commit: "+commit) || !strings.Contains(errOut, "run again with --sha256 "+shownDigest) {
		t.Fatalf("git source with no flag: code %d requests %+v err %q", code, f.installs, errOut)
	}
	f.installs = nil
	_, errOut, code = runConsentCLI(srv, "", false, "ext", "install", "--unverified", "git+https://example.com/themes.git")
	if code != exitChange || len(f.installs) != 1 || !strings.Contains(errOut, "--sha256 "+shownDigest) {
		t.Errorf("git source with --unverified and no terminal: code %d requests %+v err %q", code, f.installs, errOut)
	}
	f.installs = nil
	out, errOut, code := runConsentCLI(srv, "", false, "ext", "install", "--sha256", shownDigest, "git+https://example.com/themes.git")
	if code != 0 || len(f.installs) != 2 || f.installs[0].AllowUnverified || !f.installs[1].AllowUnverified || f.installs[1].ExpectSHA256 != shownDigest {
		t.Errorf("git source with --sha256: code %d requests %+v out %q err %q", code, f.installs, out, errOut)
	}

	empty := &consentCore{gates: map[string]packages.Gate{"install": unverifiedGate("acme/themes", "", "", packages.Source{Kind: packages.SourceGit, URL: "https://example.com/themes.git"})}}
	emptySrv := empty.serve(t)
	_, _, code = runConsentCLI(emptySrv, "", false, "ext", "install", "--unverified", "git+https://example.com/themes.git")
	if code != exitChange || len(empty.installs) != 1 {
		t.Errorf("--unverified without a terminal when gate has no digest: code %d requests %+v, want refused", code, empty.installs)
	}
}

func TestUnverifiedFlagOnATerminalAgreesWithoutAskingAndBindsToTheDigestShown(t *testing.T) {
	f, srv, dir := folderCore(t)
	out, errOut, code := runConsentCLI(srv, "", true, "ext", "install", "--unverified", dir)
	if code != 0 || len(f.installs) != 2 || strings.Contains(errOut, "[y/N]") || !strings.Contains(errOut, "Digest: "+shownDigest) || !strings.Contains(out, "installed") {
		t.Fatalf("code %d requests %+v out %q err %q", code, f.installs, out, errOut)
	}
	if retry := f.installs[1]; !retry.AllowUnverified || retry.ExpectSHA256 != shownDigest || retry.Version != "1.4.0" {
		t.Errorf("retry = %+v", retry)
	}
}

func TestInstallOnATerminalAsksAndBindsAnAnswerOfYes(t *testing.T) {
	for question, c := range map[string]struct {
		args []string
		want string
	}{
		"install": {[]string{"ext", "install"}, "Install it? [y/N]"},
		"try":     {[]string{"ext", "try"}, "Try it until core stops? [y/N]"},
	} {
		t.Run(question, func(t *testing.T) {
			f, srv, dir := folderCore(t)
			_, errOut, code := runConsentCLI(srv, "y\n", true, append(c.args, dir)...)
			if code != 0 || len(f.installs) != 2 || !strings.Contains(errOut, c.want) {
				t.Fatalf("answering y: code %d requests %+v err %q", code, f.installs, errOut)
			}
			if retry := f.installs[1]; !retry.AllowUnverified || retry.ExpectSHA256 != shownDigest || retry.Version != "1.4.0" || retry.Trial != (question == "try") {
				t.Errorf("retry = %+v", retry)
			}
		})
	}
}

func TestInstallOnATerminalAnsweredNoSendsNothingMore(t *testing.T) {
	f, srv, dir := folderCore(t)
	_, errOut, code := runConsentCLI(srv, "n\n", true, "ext", "install", dir)
	if code != exitChange || len(f.installs) != 1 || !strings.Contains(errOut, "was not installed") {
		t.Errorf("answering n: code %d requests %+v err %q", code, f.installs, errOut)
	}
}

func TestPackageFileIsUploadedTwiceAndTheSecondUploadCarriesTheConsent(t *testing.T) {
	file := filepath.Join(t.TempDir(), "themes.tar.gz")
	if err := os.WriteFile(file, []byte("archive bytes"), 0o644); err != nil {
		t.Fatal(err)
	}
	f := &consentCore{gates: map[string]packages.Gate{"upload": unverifiedGate("acme/themes", "1.4.0", shownDigest, packages.Source{Kind: packages.SourceFile})}}
	srv := f.serve(t)
	out, errOut, code := runConsentCLI(srv, "", false, "ext", "install", "--sha256", shownDigest, file)
	if code != 0 || len(f.uploads) != 2 || !strings.Contains(out, "acme/themes 1.4.0 installed") {
		t.Fatalf("code %d uploads %+v out %q err %q", code, f.uploads, out, errOut)
	}
	if first := f.uploads[0]; first.Get("allow_unverified") != "false" || first.Get("expect_sha256") != "" {
		t.Errorf("first upload = %v, want no consent", first)
	}
	if second := f.uploads[1]; second.Get("allow_unverified") != "true" || second.Get("expect_sha256") != shownDigest || second.Get("version") != "1.4.0" {
		t.Errorf("second upload = %v", second)
	}

	f.uploads = nil
	_, errOut, code = runConsentCLI(srv, "", false, "ext", "install", file)
	if code != exitChange || len(f.uploads) != 1 || !strings.Contains(errOut, "--sha256 "+shownDigest) {
		t.Errorf("file with no flag and no terminal: code %d uploads %+v err %q", code, f.uploads, errOut)
	}
	for _, want := range []string{"Adds: theme", "Digest: " + shownDigest} {
		if !strings.Contains(errOut, want) {
			t.Errorf("stderr lacks %q: %q", want, errOut)
		}
	}
	f.uploads = nil
	_, errOut, code = runConsentCLI(srv, "", false, "ext", "install", "--sha256", otherDigest, file)
	if code != exitChange || len(f.uploads) != 1 || !strings.Contains(errOut, "changed since it was shown") {
		t.Errorf("file with another digest: code %d uploads %+v err %q", code, f.uploads, errOut)
	}
}

func TestAChangeBetweenTheTwoCallsShowsCoresMessageAndExitsAsAConflict(t *testing.T) {
	f, srv, dir := folderCore(t)
	f.conflict = "acme/themes changed after it was shown"
	_, errOut, code := runConsentCLI(srv, "", false, "ext", "install", "--sha256", shownDigest, dir)
	if code != exitChange || len(f.installs) != 2 || !strings.Contains(errOut, f.conflict) {
		t.Errorf("code %d requests %+v err %q", code, f.installs, errOut)
	}
}

func TestJSONInstallPrintsNothingExtraAndCarriesTheGateWhenRefused(t *testing.T) {
	f, srv, dir := folderCore(t)
	for name, args := range map[string][]string{
		"no flag":             {"ext", "install", "--json", dir},
		"unverified":          {"ext", "install", "--json", "--unverified", dir},
		"another digest":      {"ext", "install", "--json", "--sha256", otherDigest, dir},
		"no flag on a tty":    {"ext", "install", "--json", dir},
		"unverified on a tty": {"ext", "install", "--json", "--unverified", dir},
	} {
		t.Run(name, func(t *testing.T) {
			f.installs = nil
			out, errOut, code := runConsentCLI(srv, "y\n", strings.HasSuffix(name, "tty"), args...)
			if code != exitChange || out != "" || len(f.installs) != 1 {
				t.Fatalf("code %d out %q requests %+v err %q", code, out, f.installs, errOut)
			}
			var e management.GateReply
			if err := json.Unmarshal([]byte(errOut), &e); err != nil || e.Gate.SHA256 != shownDigest || e.Error["message"] == "" || strings.Contains(strings.TrimSpace(errOut), "\n") {
				t.Errorf("stderr is not one JSON error carrying the gate: %q (%v)", errOut, err)
			}
			if !strings.Contains(e.Error["message"], "--sha256 "+shownDigest) {
				t.Errorf("message %q does not say to pass --sha256 with the digest", e.Error["message"])
			}
		})
	}
	f.installs = nil
	out, errOut, code := runConsentCLI(srv, "", false, "ext", "install", "--json", "--sha256", shownDigest, dir)
	if code != 0 || errOut != "" || len(f.installs) != 2 || !strings.Contains(out, `"acme/themes"`) || strings.Count(out, "\n") != 1 {
		t.Errorf("--json with the digest: code %d out %q err %q requests %+v", code, out, errOut, f.installs)
	}
}

func TestUpdateAndPinTakeTheDigestCoreShowed(t *testing.T) {
	f := &consentCore{
		updateIDs: []string{"acme/x", "acme/y"},
		gates: map[string]packages.Gate{
			"acme/x": unverifiedGate("acme/x", "1.1.0", shownDigest, packages.Source{Kind: packages.SourceRegistry, Registry: "home"}),
			"acme/y": unverifiedGate("acme/y", "1.1.0", otherDigest, packages.Source{Kind: packages.SourceRegistry, Registry: "home"}),
			"pin":    unverifiedGate("acme/x", "1.2.0", shownDigest, packages.Source{Kind: packages.SourceRegistry, Registry: "home"}),
		},
	}
	srv := f.serve(t)
	out, errOut, code := runConsentCLI(srv, "", false, "ext", "update", "--sha256", shownDigest)
	if code != exitChange || !strings.Contains(out, "acme/x 1.1.0 installed") || strings.Contains(out, "acme/y") {
		t.Fatalf("ext update --sha256: code %d out %q err %q", code, out, errOut)
	}
	if x := f.updates["acme/x"]; len(x) != 2 || x[0].AllowUnverified || !x[1].AllowUnverified || x[1].ExpectSHA256 != shownDigest {
		t.Errorf("acme/x updates %+v", x)
	}
	if y := f.updates["acme/y"]; len(y) != 1 || y[0].AllowUnverified {
		t.Errorf("acme/y updates %+v, want only the request that got the gate", y)
	}
	if !strings.Contains(errOut, "\nacme/y 1.1.0 from registry home is not the one agreed to: core shows it with the digest "+otherDigest) || !strings.Contains(errOut, "--sha256 "+otherDigest) {
		t.Errorf("stderr does not report acme/y as refused with its digest: %q", errOut)
	}

	out, errOut, code = runConsentCLI(srv, "", false, "ext", "pin", "--sha256", shownDigest, "acme/x@1.2.0")
	if code != 0 || len(f.pins) != 2 || f.pins[0].AllowUnverified || !f.pins[1].AllowUnverified || f.pins[1].ExpectSHA256 != shownDigest || f.pins[1].Version != "1.2.0" || !strings.Contains(out, "pinned at 1.2.0") {
		t.Errorf("ext pin --sha256: code %d pins %+v out %q err %q", code, f.pins, out, errOut)
	}
	f.pins = nil
	_, errOut, code = runConsentCLI(srv, "", false, "ext", "pin", "--unverified", "acme/x@1.2.0")
	if code != exitChange || len(f.pins) != 1 || !strings.Contains(errOut, "--sha256 "+shownDigest) {
		t.Errorf("ext pin --unverified with no terminal: code %d pins %+v err %q", code, f.pins, errOut)
	}
}

func setupConsentCore(t *testing.T) (*consentCore, *httptest.Server) {
	t.Helper()
	reg := packages.Source{Kind: packages.SourceRegistry, Registry: "home"}
	f := &consentCore{setupGates: map[string]packages.Gate{
		"acme/a": unverifiedGate("acme/a", "1.0.0", shownDigest, reg),
		"acme/b": unverifiedGate("acme/b", "2.0.0", otherDigest, reg),
	}}
	return f, f.serve(t)
}

func TestSetupApplyConsentsOnlyToThePicksWhoseDigestWasGiven(t *testing.T) {
	f, srv := setupConsentCore(t)
	out, errOut, code := runConsentCLI(srv, "", false, "setup", "apply", "--pick", "acme/a", "--pick", "acme/b", "--sha256", shownDigest)
	if code != exitFailed || len(f.setups) != 2 {
		t.Fatalf("code %d requests %+v out %q err %q", code, f.setups, out, errOut)
	}
	if first := f.setups[0]; first.AllowUnverified || len(first.Consents) != 0 || len(first.Picks) != 2 {
		t.Errorf("first request = %+v, want both picks and no consent", first)
	}
	second := f.setups[1]
	if len(second.Picks) != 1 || second.Picks[0] != "acme/a" || len(second.Consents) != 1 || second.Consents[0] != (management.SetupConsent{ID: "acme/a", Version: "1.0.0", ExpectSHA256: shownDigest}) || second.AllowUnverified {
		t.Errorf("second request = %+v, want only acme/a with its consent", second)
	}
	if line := lineContaining(out, "acme/a"); !strings.Contains(line, "done") || !strings.Contains(line, "1.0.0 (active)") {
		t.Errorf("acme/a row = %q", line)
	}
	if line := lineContaining(out, "acme/b"); !strings.Contains(line, "unverified") || !strings.Contains(line, "changed since it was shown") || !strings.Contains(line, "--sha256 "+otherDigest) {
		t.Errorf("acme/b row = %q", line)
	}

	f.setups = nil
	out, _, code = runConsentCLI(srv, "", false, "setup", "apply", "--pick", "acme/a", "--pick", "acme/b", "--json", "--sha256", shownDigest)
	var merged management.SetupApplyReply
	if err := json.Unmarshal([]byte(out), &merged); err != nil || code != exitFailed || len(merged.Results) != 2 || merged.Results[0].Status != management.SetupApplyDone || merged.Results[1].Status != management.SetupApplyUnverified || merged.Results[1].Gate == nil || merged.Results[1].Gate.SHA256 != otherDigest {
		t.Errorf("--json: code %d out %q (%v)", code, out, err)
	}
}

func TestSetupApplyWithNoDigestOrTerminalInstallsNothingAndNamesTheDigest(t *testing.T) {
	f, srv := setupConsentCore(t)
	for _, args := range [][]string{{"setup", "apply", "--pick", "acme/a"}, {"setup", "apply", "--pick", "acme/a", "--unverified"}} {
		f.setups = nil
		out, errOut, code := runConsentCLI(srv, "", false, args...)
		if code != exitFailed || len(f.setups) != 1 || !strings.Contains(lineContaining(out, "acme/a"), "--sha256 "+shownDigest) || !strings.Contains(errOut, "Digest: "+shownDigest) {
			t.Errorf("%v: code %d requests %+v out %q err %q", args, code, f.setups, out, errOut)
		}
	}
}

func TestSetupApplyOnATerminalAsksForEachUnverifiedPick(t *testing.T) {
	f, srv := setupConsentCore(t)
	out, errOut, code := runConsentCLI(srv, "y\nn\n", true, "setup", "apply", "--pick", "acme/a", "--pick", "acme/b")
	if code != exitFailed || strings.Count(errOut, "Install it? [y/N]") != 2 || len(f.setups) != 2 || len(f.setups[1].Picks) != 1 || f.setups[1].Picks[0] != "acme/a" || f.setups[1].Consents[0].ExpectSHA256 != shownDigest {
		t.Errorf("code %d requests %+v out %q err %q", code, f.setups, out, errOut)
	}
}
