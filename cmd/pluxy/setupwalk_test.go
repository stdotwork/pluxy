package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/management"
)

type fakeWalk struct {
	mu          sync.Mutex
	switchTags  []string
	srv         *httptest.Server
	firstRun    bool
	scanPolls   int
	clients     []map[string]any
	signIns     []map[string]any
	imports     []map[string]any
	picks       []map[string]any
	accounts    []map[string]any
	skipped     []string
	updateAsked bool
	testFails   bool
	methods     []any
	calls       []string
	bodies      map[string][]map[string]any
	names       []string
	running     []string
	gates       map[string]map[string]any

	extensions     []map[string]any
	dropImports    bool
	updateError    bool
	statusError    bool
	serviceCommand string
}

func walkPick(id, kind, title string, suggested, installed bool, because string) map[string]any {
	return map[string]any{"id": id, "kind": kind, "title": title, "summary": "", "installed": installed, "suggested": suggested, "because": because}
}

func walkClient(id, name, version, state string, connect bool) map[string]any {
	return map[string]any{"id": id, "name": name, "installed": true, "version": version, "config": "~/." + id + "/settings.json", "state": state, "can_connect": connect}
}

func newFakeWalk(t *testing.T) *fakeWalk {
	t.Helper()
	f := &fakeWalk{firstRun: true, updateAsked: true, bodies: map[string][]map[string]any{}, names: []string{"Work", "Home", "Spare"},
		methods: []any{map[string]any{"method": "api_key", "kind": "api_key", "label": "API key"}}}
	f.srv = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeWalk) pools() []any {
	pools := []any{}
	for _, a := range f.accounts {
		ext := a["extension"].(string)
		i := slices.IndexFunc(pools, func(p any) bool { return p.(map[string]any)["provider"] == ext })
		if i < 0 {
			pools = append(pools, map[string]any{"provider": ext, "kind": "oauth", "accounts": []any{}})
			i = len(pools) - 1
		}
		p := pools[i].(map[string]any)
		p["accounts"] = append(p["accounts"].([]any), a["id"])
	}
	return pools
}

func (f *fakeWalk) pick(id string) map[string]any {
	for _, p := range f.picks {
		if p["id"] == id {
			return p
		}
	}
	return nil
}

func (f *fakeWalk) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	path := strings.TrimPrefix(r.URL.Path, "/v0/management")
	call := r.Method + " " + path
	f.calls = append(f.calls, call)
	var body map[string]any
	if r.Method == http.MethodPost {
		_ = json.NewDecoder(r.Body).Decode(&body)
		f.bodies[call] = append(f.bodies[call], body)
	}
	write := func(v any) { _ = json.NewEncoder(w).Encode(v) }
	switch {
	case call == "GET /setup":
		scanning := f.scanPolls > 0
		if scanning {
			f.scanPolls--
		}
		s := map[string]any{"first_run": f.firstRun, "scanning": scanning,
			"found": map[string]any{"clients": f.clients, "sign_ins": f.signIns, "imports": f.imports, "core": map[string]any{"listen": "127.0.0.1:8330", "reachable_from_network": false}},
			"picks": f.picks, "pools": f.pools(), "registries": 1, "update_check": false, "update_check_asked": f.updateAsked,
			"skipped": append([]string{}, f.skipped...)}
		if !scanning {
			s["scanned_at"] = "2026-11-19T12:00:00Z"
		}
		write(s)
		if f.dropImports {
			f.imports = nil
		}
	case call == "POST /setup/skip":
		f.skipped = append(f.skipped, body["step"].(string))
		write(map[string]any{"first_run": f.firstRun, "skipped": f.skipped, "found": map[string]any{}, "picks": []any{}, "pools": []any{}})
	case call == "POST /setup/apply":
		if _, ok := body["update_check"]; ok && f.updateError {
			w.WriteHeader(http.StatusConflict)
			write(map[string]any{"error": map[string]any{"code": "conflict", "message": "cannot save preference"}})
			return
		}
		results := []any{}
		consents, _ := body["consents"].([]any)
		for _, id := range body["picks"].([]any) {
			if gate, ok := f.gates[id.(string)]; ok && !slices.ContainsFunc(consents, func(c any) bool {
				m := c.(map[string]any)
				return m["id"] == id && m["expect_sha256"] == gate["sha256"] && m["version"] == gate["version"]
			}) {
				results = append(results, map[string]any{"id": id, "status": "unverified", "gate": gate})
				continue
			}
			if p := f.pick(id.(string)); p != nil {
				p["installed"] = true
			}
			results = append(results, map[string]any{"id": id, "status": "done", "package": map[string]any{"id": id, "version": "1.0.0", "state": "running"}})
		}
		reply := map[string]any{"results": results}
		if on, ok := body["update_check"]; ok {
			reply["update_check"] = on
			f.updateAsked = true
		}
		write(reply)
	case call == "GET /login-methods":
		exts := []any{}
		for _, p := range f.picks {
			if p["kind"] == "provider" && p["installed"] == true {
				exts = append(exts, map[string]any{"extension": p["id"], "methods": f.methods})
			}
		}
		write(map[string]any{"extensions": exts})
	case call == "GET /link":
		write(management.LinkStatus{State: management.LinkNone})
	case call == "GET /devices":
		write(management.DevicesReply{})
	case call == "GET /accounts":
		write(map[string]any{"accounts": append([]map[string]any{}, f.accounts...)})
	case call == "POST /accounts":
		id := body["id"].(string)
		name := f.names[len(f.accounts)%len(f.names)]
		f.accounts = append(f.accounts, map[string]any{"id": id, "name": name, "extension": body["extension"], "state": "active", "health": map[string]any{"state": "ok"}})
		w.WriteHeader(http.StatusOK)
		write(map[string]any{"login": map[string]any{"id": "L-" + id, "account": id, "extension": body["extension"], "method": body["method"], "state": "done"}})
	case strings.HasPrefix(path, "/setup/clients/") && strings.HasSuffix(path, "/test"):
		if f.testFails {
			write(map[string]any{"result": map[string]any{"ok": false, "tool": "claude-code", "status": 503, "error": "no account can take it"}})
			return
		}
		write(map[string]any{"result": map[string]any{"ok": true, "tool": "claude-code", "model": "fake-model", "status": 200, "latency_ms": 900, "account_name": "Work", "reply": "Hello"}})
	case strings.HasPrefix(path, "/setup/clients/") && strings.HasSuffix(path, "/connect"):
		id := strings.TrimSuffix(strings.TrimPrefix(path, "/setup/clients/"), "/connect")
		var client map[string]any
		for _, c := range f.clients {
			if c["id"] == id {
				c["state"] = "configured"
				client = c
			}
		}
		write(map[string]any{"client": client, "files": []any{map[string]any{"path": "~/." + id + "/settings.json", "change": "created"}}, "model": "fake-model"})
	case call == "GET /status" && f.statusError:
		w.WriteHeader(http.StatusServiceUnavailable)
		write(map[string]any{"error": map[string]any{"code": "unavailable", "message": "status unavailable"}})
	case call == "GET /status":
		exts, running := f.extensions, f.running
		if running == nil && exts == nil {
			for _, p := range f.picks {
				if p["installed"] == true {
					running = append(running, p["id"].(string))
				}
			}
		}
		for _, id := range running {
			exts = append(exts, map[string]any{"id": id, "state": "active", "current": true})
		}
		st := map[string]any{"extensions": exts}
		if f.serviceCommand != "" {
			st["starts_with_computer"], st["service_command"] = false, f.serviceCommand
		}
		write(st)
	case call == "POST /setup/done":
		f.firstRun = false
		write(map[string]any{"first_run": false})
	case call == "GET /settings":
		w.Header().Set("ETag", `"sha256:seen"`)
		write(map[string]any{})
	case call == "POST /setup/switch":
		f.switchTags = append(f.switchTags, r.Header.Get("If-Match"))
		if body["dry_run"] == true {
			write(map[string]any{"dry_run": true, "done": false, "address": "127.0.0.1:8317", "steps": []any{map[string]any{"what": "import", "status": "would"}}, "advice": []any{}})
			return
		}
		for _, im := range f.imports {
			im["switched"] = map[string]any{"at": "2026-11-19T12:00:00Z", "address": "127.0.0.1:8317", "before": "127.0.0.1:8330"}
		}
		write(map[string]any{"dry_run": false, "done": true, "address": "127.0.0.1:8317", "steps": []any{map[string]any{"what": "import", "status": "done"}}, "advice": []any{}})
	default:
		w.WriteHeader(http.StatusNotFound)
		write(map[string]any{"error": map[string]any{"code": "not_found", "message": "no " + call}})
	}
}

func (f *fakeWalk) walk(stdin string, args ...string) (string, string, int) {
	if len(args) == 0 {
		args = []string{"setup"}
	}
	return runWithTerminalsTTY(f.srv, true, true, true, strings.NewReader(stdin), args...)
}

func (f *fakeWalk) called(call string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, c := range f.calls {
		if c == call {
			n++
		}
	}
	return n
}

func (f *fakeWalk) sent(call string) []map[string]any {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]map[string]any(nil), f.bodies[call]...)
}

func freshWalk(t *testing.T) *fakeWalk {
	f := newFakeWalk(t)
	f.clients = []map[string]any{walkClient("claude-code", "Claude Code", "2.1.0", "not-configured", true)}
	f.signIns = []map[string]any{{"provider": "pluxy/claude", "from": "claude-code", "label": "Claude Code is signed in on this computer"}}
	f.picks = []map[string]any{
		walkPick("pluxy/claude", "provider", "Claude", true, false, "Claude Code is signed in on this computer"),
		walkPick("pluxy/codex", "provider", "ChatGPT (Codex)", false, false, ""),
		walkPick("pluxy/claude-code", "client", "Claude Code", true, false, ""),
	}
	return f
}

func wantAll(t *testing.T, label, got string, wants ...string) {
	t.Helper()
	for _, want := range wants {
		if !strings.Contains(got, want) {
			t.Errorf("%s lacks %q:\n%s", label, want, got)
		}
	}
}

func wantNone(t *testing.T, label, got string, unwanted ...string) {
	t.Helper()
	for _, bad := range unwanted {
		if strings.Contains(got, bad) {
			t.Errorf("%s has %q:\n%s", label, bad, got)
		}
	}
}

func TestSetupWalkFullFreshSetup(t *testing.T) {
	f := freshWalk(t)
	out, errOut, code := f.walk("\n\nn\n\n\n")
	if code != 0 {
		t.Fatalf("exit %d\nstdout:\n%s\nstderr:\n%s", code, out, errOut)
	}
	wantAll(t, "stdout", out,
		"1/5 Found", "Claude Code 2.1.0: signed in to Claude",
		"2/5 Install", "1. [x] Claude: Claude Code is signed in on this computer", "2. [ ] ChatGPT (Codex)",
		"3/5 Accounts", "Add another Claude account and pluxy pools them: it shares the work and moves on when one runs out.",
		"4/5 Tools", "Connected Claude Code.",
		"5/5 Done", "Claude: 1 account (Work)", "Tools using pluxy: Claude Code.", "Setup is finished.",
		"Start Claude Code again if it is open, so it reads the new settings.")
	wantNone(t, "stdout", out, "no working account", "cannot take requests")
	wantAll(t, "stderr", errOut,
		"Install Claude? [Y/n/s, or numbers to change the ticks]: ",
		"Sign in to Claude now? [Y/n/s]: ",
		"Add another Claude account? [y/N]: ",
		"Connect Claude Code? pluxy writes its settings into ~/.claude-code/settings.json and keeps a copy of the file. [Y/n/s]: ",
		"Send one short message through pluxy now, as Claude Code would, to see that it works? [Y/n]: ")
	wantNone(t, "stdout", out, "Clients:", "Picks:", "| ")
	if got := f.sent("POST /setup/apply"); len(got) != 1 || len(got[0]["picks"].([]any)) != 1 || got[0]["picks"].([]any)[0] != "pluxy/claude" {
		t.Errorf("install requests: %v", got)
	}
	if got := f.sent("POST /accounts"); len(got) != 1 || got[0]["extension"] != "pluxy/claude" || got[0]["method"] != "api_key" {
		t.Errorf("account requests: %v", got)
	}
	if f.called("POST /setup/clients/claude-code/connect") != 1 || f.called("POST /setup/done") != 1 {
		t.Errorf("calls: %v", f.calls)
	}
	if f.called("POST /setup/skip") != 0 {
		t.Errorf("a skip was recorded: %v", f.sent("POST /setup/skip"))
	}
}

func TestSetupWalkAsksBeforeInstallingAnUnverifiedPickAndSendsItsDigest(t *testing.T) {
	const digest = "5b5f1d0c5b0a4a9a8f4e8d5d3c9d3a1f0e7b6c5d4e3f2a1b0c9d8e7f6a5b4c3d"
	for answer, installs := range map[string]int{"y": 2, "n": 1} {
		t.Run(answer, func(t *testing.T) {
			f := freshWalk(t)
			f.gates = map[string]map[string]any{"pluxy/claude": {"id": "pluxy/claude", "version": "1.0.0", "source": map[string]any{"kind": "registry", "registry": "home"},
				"sha256": digest, "tier": "unverified", "permissions": []string{}, "notice": "It runs as you."}}
			out, errOut, _ := f.walk("\n" + answer + "\n")
			wantAll(t, "stderr", errOut, "pluxy/claude 1.0.0 from registry home is unverified.", "Digest: "+digest, "Install it? [y/N]: ")
			got := f.sent("POST /setup/apply")
			if len(got) != installs {
				t.Fatalf("install requests = %v, want %d\nstdout:\n%s\nstderr:\n%s", got, installs, out, errOut)
			}
			if first := got[0]; first["allow_unverified"] != nil || first["consents"] != nil {
				t.Errorf("first request = %v, want no consent", first)
			}
			if installs == 2 {
				consents, _ := got[1]["consents"].([]any)
				if len(consents) != 1 || consents[0].(map[string]any)["expect_sha256"] != digest || consents[0].(map[string]any)["version"] != "1.0.0" {
					t.Errorf("second request = %v, want the consent for the digest shown", got[1])
				}
			}
		})
	}
}

func TestSetupWalkPoolsASecondAccount(t *testing.T) {
	f := freshWalk(t)
	out, _, code := f.walk("\n\ny\ns\n\nn\n")
	if code != 0 {
		t.Fatalf("exit %d\n%s", code, out)
	}
	wantAll(t, "stdout", out, "Claude: 2 accounts, pooled: pluxy shares the work between Work and Home and moves on when one runs out.")
	if n := len(f.sent("POST /accounts")); n != 2 {
		t.Errorf("%d accounts added, want 2", n)
	}
}

func TestSetupWalkAsksWhichSignInWhenThereAreSeveral(t *testing.T) {
	f := freshWalk(t)
	f.methods = []any{
		map[string]any{"method": "subscription", "kind": "browser", "label": "Claude subscription"},
		map[string]any{"method": "setup_token", "kind": "api_key", "label": "Setup token"},
	}
	out, errOut, code := f.walk("\n\n2\nn\ns\n\nn\n")
	if code != 0 {
		t.Fatalf("exit %d\n%s\n%s", code, out, errOut)
	}
	wantAll(t, "stdout", out, "How do you sign in to Claude?", "1. Claude subscription", "2. Setup token")
	if got := f.sent("POST /accounts"); len(got) != 1 || got[0]["method"] != "setup_token" {
		t.Errorf("account requests: %v", got)
	}
}

func TestSetupWalkNumbersChangeTheTicks(t *testing.T) {
	f := freshWalk(t)
	out, errOut, code := f.walk("1\n2\n7\nx\n\ns\ns\n\n")
	if code != 0 {
		t.Fatalf("exit %d\n%s\n%s", code, out, errOut)
	}
	wantAll(t, "stdout", out, "1. [ ] Claude", "2. [x] ChatGPT (Codex)")
	wantAll(t, "stderr", errOut,
		"Nothing ticked. Enter moves on, s skips, or give numbers to tick: ",
		"Install ChatGPT (Codex)? [Y/n/s, or numbers to change the ticks]: ",
		"There is no number 7 in the list.",
		"Answer Y, n, s, or numbers from the list.")
	if got := f.sent("POST /setup/apply"); len(got) != 1 || len(got[0]["picks"].([]any)) != 1 || got[0]["picks"].([]any)[0] != "pluxy/codex" {
		t.Errorf("install requests: %v", got)
	}
}

func TestSetupWalkNothingTickedMovesOn(t *testing.T) {
	f := freshWalk(t)
	f.picks[0]["suggested"] = false
	_, errOut, code := f.walk("\ns\n\n")
	if code != 0 {
		t.Fatalf("exit %d\n%s", code, errOut)
	}
	if f.called("POST /setup/apply") != 0 {
		t.Errorf("something was installed: %v", f.sent("POST /setup/apply"))
	}
	for _, b := range f.sent("POST /setup/skip") {
		if b["step"] == "install" {
			t.Errorf("Enter on an empty list recorded a skip: %v", f.sent("POST /setup/skip"))
		}
	}
}

func TestSetupWalkSkipsAreRecorded(t *testing.T) {
	f := freshWalk(t)
	f.picks[0]["installed"] = true
	f.accounts = []map[string]any{{"id": "a1", "name": "Work", "extension": "pluxy/claude", "state": "active", "health": map[string]any{"state": "ok"}}}
	f.skipped = nil
	f.accounts = nil
	out, _, code := f.walk("s\ns\n\n")
	if code != 0 {
		t.Fatalf("exit %d\n%s", code, out)
	}
	var steps []string
	for _, b := range f.sent("POST /setup/skip") {
		steps = append(steps, b["step"].(string))
	}
	if !slices.Equal(steps, []string{"accounts", "tools"}) {
		t.Errorf("skips recorded %v", steps)
	}
	wantAll(t, "stdout", out, "2/5 Install: done already", "Not done yet: signing in to an account (skipped), connecting a coding tool (skipped).")
}

func TestSetupWalkSkipAtInstallEndsThatStepOnly(t *testing.T) {
	f := freshWalk(t)
	out, _, code := f.walk("s\nn\n\n")
	if code != 0 {
		t.Fatalf("exit %d\n%s", code, out)
	}
	if got := f.sent("POST /setup/skip"); len(got) != 1 || got[0]["step"] != "install" {
		t.Errorf("skips recorded %v", got)
	}
	wantAll(t, "stdout", out,
		"No kind of AI account is installed yet, so there is nothing to sign in to.",
		"pluxy has no working account yet, so a tool you connect gets errors until you add one.",
		"Not done yet: installing a kind of AI account (skipped), signing in to an account",
		"pluxy cannot take requests until it has a working account: pluxy account add <provider> adds one.")
}

func TestSetupWalkResumeSkipsStepsThatAreDoneOrSkipped(t *testing.T) {
	f := freshWalk(t)
	f.picks[0]["installed"] = true
	f.accounts = []map[string]any{{"id": "a1", "name": "Work", "extension": "pluxy/claude", "state": "active", "health": map[string]any{"state": "ok"}}}
	f.skipped = []string{"tools"}
	out, errOut, code := f.walk("n\n\n")
	if code != 0 {
		t.Fatalf("exit %d\n%s\n%s", code, out, errOut)
	}
	wantAll(t, "stdout", out, "1/5 Found", "2/5 Install: done already", "3/5 Accounts: done already", "4/5 Tools: skipped earlier", "5/5 Done", "Not done yet: connecting a coding tool (skipped).", "Setup is finished.")
	wantNone(t, "stderr", errOut, "Install ", "Sign in to", "Connect ")
	for _, call := range []string{"POST /setup/apply", "POST /accounts", "POST /setup/skip"} {
		if n := f.called(call); n != 0 {
			t.Errorf("%s was called %d times on a resumed setup", call, n)
		}
	}
	if f.called("POST /setup/done") != 1 {
		t.Errorf("calls: %v", f.calls)
	}
}

func TestSetupWalkToolsDoneWhenAnyToolIsConfigured(t *testing.T) {
	f := freshWalk(t)
	f.clients = append(f.clients, walkClient("codex", "Codex", "1.0.0", "configured", true))
	out, _, code := f.walk("s\n\n")
	if code != 0 {
		t.Fatalf("exit %d\n%s", code, out)
	}
	wantAll(t, "stdout", out, "4/5 Tools: done already", "Tools using pluxy: Codex.")
}

func TestSetupWalkInstallIsNotDoneWhileTheProviderIsNotRunning(t *testing.T) {
	f := freshWalk(t)
	f.picks[0]["installed"] = true
	f.running = []string{}
	out, errOut, code := f.walk("\nn\nn\n\n")
	if code != 0 {
		t.Fatalf("exit %d\n%s\n%s", code, out, errOut)
	}
	wantNone(t, "stdout", out, "2/5 Install: done already")
	wantNone(t, "stderr", errOut, "Sign in to Claude")
	wantAll(t, "stdout", out, "pluxy ext list")
	wantNone(t, "stdout", out, "installing a kind of AI account", "signing in to an account")
	wantAll(t, "stdout", out, "Not done yet:")
}

func TestSetupWalkOffersSignInAgainWhenNoAccountCanServe(t *testing.T) {
	f := freshWalk(t)
	f.picks[0]["installed"] = true
	f.running = []string{"pluxy/claude"}
	f.accounts = []map[string]any{{"id": "a1", "name": "Work", "extension": "pluxy/claude", "state": "reauth_required", "health": map[string]any{"state": "ok"}}}
	_, errOut, code := f.walk("s\nn\n\n")
	if code != 0 {
		t.Fatalf("exit %d\n%s", code, errOut)
	}
	wantAll(t, "stderr", errOut, "Sign in to Claude now? [Y/n/s]: ")
	if got := f.sent("POST /setup/skip"); len(got) != 1 || got[0]["step"] != "accounts" {
		t.Errorf("skips recorded %v", got)
	}
}

func TestSetupWalkAsksTheUpdateQuestionAfterSetupIsFinished(t *testing.T) {
	f := freshWalk(t)
	f.firstRun = false
	f.updateAsked = false
	f.picks[0]["installed"] = true
	f.running = []string{"pluxy/claude"}
	f.accounts = []map[string]any{{"id": "a1", "name": "Work", "extension": "pluxy/claude", "state": "active", "health": map[string]any{"state": "ok"}}}
	f.clients[0]["state"] = "configured"
	out, errOut, code := f.walk("n\n")
	if code != 0 {
		t.Fatalf("exit %d\n%s\n%s", code, out, errOut)
	}
	wantAll(t, "stderr", errOut, "Check extensions for updates once a day? This also turns off any extension withdrawn for safety. [y/N]: ")
	wantAll(t, "stdout", out, "Setup is finished already.")
}

func TestWalkAccountServesWhenNotDisabledAndNotNeedingSignIn(t *testing.T) {
	for _, c := range []struct {
		name string
		acct map[string]any
		want bool
	}{
		{"active", map[string]any{"state": "active", "health": map[string]any{"state": "ok"}}, true},
		{"exhausted waits and still counts", map[string]any{"state": "active", "health": map[string]any{"state": "exhausted"}}, true},
		{"disabled", map[string]any{"state": "active", "disabled": true, "health": map[string]any{"state": "ok"}}, false},
		{"needs sign-in", map[string]any{"state": "active", "health": map[string]any{"state": "needs_login"}}, false},
		{"reauth required", map[string]any{"state": "reauth_required", "health": map[string]any{"state": "ok"}}, false},
		{"banned", map[string]any{"state": "active", "health": map[string]any{"state": "banned"}}, false},
		{"broken", map[string]any{"state": "active", "health": map[string]any{"state": "broken"}}, false},
		{"provider not running", map[string]any{"state": "active", "extension": "pluxy/codex", "health": map[string]any{"state": "ok"}}, false},
		{"provider running", map[string]any{"state": "active", "extension": "pluxy/claude", "health": map[string]any{"state": "ok"}}, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			raw, _ := json.Marshal(c.acct)
			var a management.Account
			if err := json.Unmarshal(raw, &a); err != nil {
				t.Fatal(err)
			}
			if got := accountServes(a, map[string]bool{"pluxy/claude": true}); got != c.want {
				t.Errorf("accountServes = %v, want %v", got, c.want)
			}
		})
	}
}

func TestSetupWalkConnectsOnlyWhatCanBeConnected(t *testing.T) {
	f := freshWalk(t)
	f.picks[0]["installed"] = true
	f.accounts = []map[string]any{{"id": "a1", "name": "Work", "extension": "pluxy/claude", "state": "active", "health": map[string]any{"state": "ok"}}}
	f.clients = []map[string]any{
		walkClient("claude-code", "Claude Code", "2.1.0", "not-configured", true),
		walkClient("opencode", "OpenCode", "0.5", "not-configured", false),
	}
	out, errOut, code := f.walk("n\n\nn\n")
	if code != 0 {
		t.Fatalf("exit %d\n%s\n%s", code, out, errOut)
	}
	wantAll(t, "stdout", out, "pluxy cannot connect OpenCode itself: pluxy tool show opencode prints what to paste into its settings.", "Tools using pluxy: none yet.")
	wantNone(t, "stderr", errOut, "Connect OpenCode")
	if f.called("POST /setup/clients/claude-code/connect") != 0 {
		t.Errorf("n connected the tool")
	}
}

func TestSetupWalkSwitchStep(t *testing.T) {
	cpa := func() map[string]any {
		return map[string]any{"kind": "cliproxyapi", "config": "~/cliproxyapi/config.yaml", "auth_dir": "~/.cli-proxy-api", "accounts": 3, "address": "http://127.0.0.1:8317", "running": map[string]any{"pid": 41}}
	}
	t.Run("yes runs the same plan and confirmation as pluxy switch cpa", func(t *testing.T) {
		f := freshWalk(t)
		f.imports = []map[string]any{cpa()}
		out, errOut, code := f.walk("y\ny\ns\ns\n\n")
		if code != 0 {
			t.Fatalf("exit %d\n%s\n%s", code, out, errOut)
		}
		wantAll(t, "stdout", out, "1/6 Found", "CLIProxyAPI setup with 3 accounts, running at http://127.0.0.1:8317 (~/cliproxyapi/config.yaml)",
			"2/6 Switch", "brings across its accounts, keys and settings, stops it, and answers at its address", "You can switch back.",
			"The switch would:", "Done. pluxy answers on 127.0.0.1:8317.")
		wantAll(t, "stderr", errOut, "Switch to pluxy now? [y/N/c/s]: ", "Switch now? [y/N]: ")
		got := f.sent("POST /setup/switch")
		if len(got) != 2 || got[0]["dry_run"] != true || got[1]["dry_run"] == true || got[1]["config"] != "~/cliproxyapi/config.yaml" {
			t.Errorf("switch requests: %v", got)
		}
		if want := []string{"", `"sha256:seen"`}; !slices.Equal(f.switchTags, want) {
			t.Errorf("If-Match of the plan and the switch = %q, want %q", f.switchTags, want)
		}
	})
	t.Run("s records the skip", func(t *testing.T) {
		f := freshWalk(t)
		f.imports = []map[string]any{cpa()}
		_, _, code := f.walk("s\ns\ns\n\n")
		if code != 0 {
			t.Fatalf("exit %d", code)
		}
		if got := f.sent("POST /setup/skip"); len(got) < 1 || got[0]["step"] != "switch" {
			t.Errorf("skips: %v", got)
		}
		if f.called("POST /setup/switch") != 0 {
			t.Errorf("a switch was posted")
		}
	})
	t.Run("N and Enter move on without a skip", func(t *testing.T) {
		for _, answer := range []string{"n\n", "\n"} {
			f := freshWalk(t)
			f.imports = []map[string]any{cpa()}
			_, _, code := f.walk(answer + "s\ns\n\n")
			if code != 0 {
				t.Fatalf("exit %d", code)
			}
			for _, b := range f.sent("POST /setup/skip") {
				if b["step"] == "switch" {
					t.Errorf("%q recorded a switch skip", answer)
				}
			}
			if f.called("POST /setup/switch") != 0 {
				t.Errorf("%q posted a switch", answer)
			}
		}
	})
	t.Run("a setup already switched or imported is not offered again", func(t *testing.T) {
		f := freshWalk(t)
		im := cpa()
		im["last_import"] = map[string]any{"at": "2026-11-19T12:00:00Z", "brought": 3, "changed": 0, "not_brought": 0}
		f.imports = []map[string]any{im}
		out, errOut, _ := f.walk("s\ns\n\n")
		wantAll(t, "stdout", out, "2/6 Switch: done already")
		wantNone(t, "stderr", errOut, "Switch to pluxy now?")
	})
	t.Run("a skip recorded earlier is not asked again", func(t *testing.T) {
		f := freshWalk(t)
		f.imports = []map[string]any{cpa()}
		f.skipped = []string{"switch"}
		out, errOut, _ := f.walk("s\ns\n\n")
		wantAll(t, "stdout", out, "2/6 Switch: skipped earlier")
		wantNone(t, "stderr", errOut, "Switch to pluxy now?")
	})
}

func TestSetupWalkWaitsForTheScan(t *testing.T) {
	old, oldTries := walkScanEvery, walkScanTries
	walkScanEvery, walkScanTries = time.Millisecond, 10
	defer func() { walkScanEvery, walkScanTries = old, oldTries }()
	f := freshWalk(t)
	f.scanPolls = 3
	out, _, code := f.walk("s\ns\n\n")
	if code != 0 {
		t.Fatalf("exit %d", code)
	}
	if n := strings.Count(out, "Looking at this computer…"); n != 1 {
		t.Errorf("the wait was announced %d times:\n%s", n, out)
	}
	wantAll(t, "stdout", out, "Claude Code 2.1.0: signed in to Claude")
	wantNone(t, "stdout", out, "Still looking")
}

func TestSetupWalkGivesUpWaitingForTheScan(t *testing.T) {
	old, oldTries := walkScanEvery, walkScanTries
	walkScanEvery, walkScanTries = time.Millisecond, 3
	defer func() { walkScanEvery, walkScanTries = old, oldTries }()
	f := freshWalk(t)
	f.scanPolls = 1000
	out, _, code := f.walk("s\ns\n\n")
	if code != 0 {
		t.Fatalf("exit %d", code)
	}
	wantAll(t, "stdout", out, "Still looking at this computer: run pluxy setup again later to see more.")
}

func TestSetupWalkSaysWhenNothingIsFound(t *testing.T) {
	f := newFakeWalk(t)
	out, _, code := f.walk("\n\n")
	if code != 0 {
		t.Fatalf("exit %d\n%s", code, out)
	}
	wantAll(t, "stdout", out, "Nothing found on this computer. Next you pick the AI accounts you use.")
}

func TestSetupWalkListsLooseSignIns(t *testing.T) {
	f := freshWalk(t)
	f.clients = nil
	out, _, _ := f.walk("s\n\n")
	wantAll(t, "stdout", out, "Sign-in found: Claude Code is signed in on this computer (Claude)")
}

func TestSetupWalkSaysWhereAMacKeepsClaudeCodesSignIn(t *testing.T) {
	f := freshWalk(t)
	f.clients = nil
	f.signIns = []map[string]any{{"provider": "pluxy/claude", "from": "claude-code", "label": "Claude Code is signed in on this computer, in the macOS Keychain, which pluxy does not read"}}
	out, _, _ := f.walk("s\n\n")
	wantAll(t, "stdout", out, "Sign-in found: Claude Code is signed in on this computer, in the macOS Keychain, which pluxy does not read (Claude)")
}

func TestSetupWalkMarksATool(t *testing.T) {
	f := freshWalk(t)
	f.clients = []map[string]any{walkClient("claude-code", "Claude Code", "2.1.0", "configured", true)}
	out, _, _ := f.walk("s\n\n")
	wantAll(t, "stdout", out, "Claude Code 2.1.0: signed in to Claude, uses pluxy")
}

func TestSetupWalkStopsAtEndOfInput(t *testing.T) {
	f := freshWalk(t)
	out, errOut, code := f.walk("")
	if code != 1 {
		t.Fatalf("exit %d, want 1\n%s\n%s", code, out, errOut)
	}
	wantAll(t, "stderr", errOut, "standard input ended, so setup stopped; run pluxy setup to carry on where it stopped")
	if f.called("POST /setup/apply") != 0 || f.called("POST /setup/done") != 0 {
		t.Errorf("end of input changed something: %v", f.calls)
	}
}

func TestSetupWalkFinishCanBeDeclined(t *testing.T) {
	f := freshWalk(t)
	_, _, code := f.walk("s\ns\nn\n")
	if code != 0 {
		t.Fatalf("exit %d", code)
	}
	if f.called("POST /setup/done") != 0 {
		t.Errorf("setup was finished after n")
	}
}

func TestSetupWalkAsksTheUpdateCheckOnlyOnce(t *testing.T) {
	f := freshWalk(t)
	_, errOut, code := f.walk("s\ns\n\n")
	if code != 0 {
		t.Fatalf("exit %d", code)
	}
	wantNone(t, "stderr", errOut, updateCheckQuestion)
	f = freshWalk(t)
	f.updateAsked = false
	_, errOut, code = f.walk("s\ns\ny\n\n")
	if code != 0 {
		t.Fatalf("exit %d", code)
	}
	wantAll(t, "stderr", errOut, updateCheckQuestion)
	if got := f.sent("POST /setup/apply"); len(got) != 1 || got[0]["update_check"] != true {
		t.Errorf("the update-check answer was not recorded: %v", got)
	}
}

func TestSetupWalkSaysWhenAProviderCannotSignInYet(t *testing.T) {
	f := freshWalk(t)
	f.picks[0]["installed"] = true
	f.methods = nil
	out, errOut, code := f.walk("\n\ns\n\n")
	if code != 0 {
		t.Fatalf("exit %d\n%s\n%s", code, out, errOut)
	}
	wantAll(t, "stdout", out, "Claude is installed but cannot sign in yet")
}

func TestSetupWalkClosedEarlierWithStepsLeftListsThemAndDoesNotCallSetupFinished(t *testing.T) {
	f := freshWalk(t)
	f.firstRun = false
	out, errOut, code := f.walk("s\ns\n")
	if code != 0 {
		t.Fatalf("exit %d\n%s\n%s", code, out, errOut)
	}
	wantAll(t, "stdout", out, "Not done yet: installing a kind of AI account (skipped), signing in to an account, connecting a coding tool (skipped).")
	wantNone(t, "stdout", out, "Setup is finished already.")
	wantNone(t, "stderr", errOut, "Finish setup?")
}

func TestSetupWalkOnlyOnTerminalsWithoutJSONOrYes(t *testing.T) {
	asked := "Install Claude?"
	for _, c := range []struct {
		name               string
		args               []string
		stdoutTerm, tty    bool
		wantWalk           bool
		wantTable, wantRaw string
	}{
		{name: "terminals", args: []string{"setup"}, stdoutTerm: true, tty: true, wantWalk: true},
		{name: "stdout piped", args: []string{"setup"}, stdoutTerm: false, tty: true, wantTable: "Clients:"},
		{name: "stdin piped", args: []string{"setup"}, stdoutTerm: true, tty: false, wantTable: "Clients:"},
		{name: "json", args: []string{"setup", "--json"}, stdoutTerm: true, tty: true, wantRaw: `"first_run"`},
		{name: "yes", args: []string{"setup", "--yes"}, stdoutTerm: true, tty: true, wantTable: "Install: installed Claude"},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := freshWalk(t)
			out, errOut, code := runWithTerminalsTTY(f.srv, c.stdoutTerm, true, c.tty, strings.NewReader("\n\n\n\n\n\n"), c.args...)
			if code != 0 && !(c.name == "yes" && code == exitWaiting) {
				t.Fatalf("exit %d\n%s\n%s", code, out, errOut)
			}
			if c.wantWalk {
				wantAll(t, "stdout", out, "1/5 Found")
				return
			}
			wantNone(t, "stdout", out, "1/5 Found")
			wantNone(t, "stderr", errOut, asked, "Sign in to")
			wantAll(t, "stdout", out, c.wantTable+c.wantRaw)
		})
	}
}

func TestSetupWalkWithYesStillAppliesTheSuggestionsWithoutQuestions(t *testing.T) {
	f := freshWalk(t)
	_, errOut, code := runWithTerminalsTTY(f.srv, true, true, true, strings.NewReader(""), "setup", "--yes")
	if code != exitWaiting {
		t.Fatalf("exit %d\n%s", code, errOut)
	}
	if got := f.sent("POST /setup/apply"); len(got) != 1 || got[0]["picks"].([]any)[0] != "pluxy/claude" {
		t.Errorf("apply: %v", got)
	}
	wantNone(t, "stderr", errOut, "[Y/n", "[y/N")
}

func TestCLISetupSkip(t *testing.T) {
	f := newFakeWalk(t)
	out, _, code := runWithTerminalsTTY(f.srv, false, false, false, nil, "setup", "skip", "tools")
	if code != 0 || !strings.Contains(out, "skipped tools; pluxy setup does not ask about it again") {
		t.Errorf("exit %d: %q", code, out)
	}
	if got := f.sent("POST /setup/skip"); len(got) != 1 || got[0]["step"] != "tools" {
		t.Errorf("request: %v", got)
	}
	out, _, code = runWithTerminalsTTY(f.srv, false, false, false, nil, "setup", "skip", "switch", "--json")
	if code != 0 || !json.Valid([]byte(out)) || !strings.Contains(out, "skipped") {
		t.Errorf("--json: exit %d: %q", code, out)
	}
	_, errOut, code := runWithTerminalsTTY(f.srv, false, false, false, nil, "setup", "skip", "found")
	if code != 2 || !strings.Contains(errOut, "unknown setup step \"found\" (steps: switch, install, accounts, tools)") {
		t.Errorf("unknown step: exit %d: %q", code, errOut)
	}
	if f.called("POST /setup/skip") != 2 {
		t.Errorf("an unknown step reached core: %v", f.calls)
	}
}

func TestWalkFlowNeverTakesALineAfterItIsClosed(t *testing.T) {
	r, w := io.Pipe()
	defer w.Close()
	in := newWalkInput(t.Context(), r, nil)
	flow := in.flow()
	read := make(chan error, 1)
	go func() {
		_, err := flow.Read(make([]byte, 64))
		read <- err
	}()
	time.Sleep(20 * time.Millisecond)
	flow.close()
	select {
	case err := <-read:
		if err != io.EOF {
			t.Fatalf("a closed flow read %v, want EOF", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("a closed flow's read never returned")
	}
	go w.Write([]byte("next answer\n"))
	got, err := in.line()
	if err != nil || got != "next answer" {
		t.Fatalf("the next prompt read %q, %v: the closed flow took the line", got, err)
	}
}

type countedReader struct {
	calls atomic.Int32
	io.Reader
}

func (c *countedReader) Read(p []byte) (int, error) {
	c.calls.Add(1)
	return c.Reader.Read(p)
}

func TestWalkInputReadsOnlyWhenAPromptWaits(t *testing.T) {
	src := &countedReader{Reader: strings.NewReader("y\n")}
	in := newWalkInput(t.Context(), src, nil)
	time.Sleep(50 * time.Millisecond)
	if n := src.calls.Load(); n != 0 {
		t.Fatalf("standard input was read %d times before any prompt waited: a secret prompt that turns echo off later would echo", n)
	}
	if got, err := in.line(); err != nil || got != "y" {
		t.Fatalf("the prompt read %q, %v", got, err)
	}
}

func TestWalkInputStartsNoReadAfterAClosedViewsReadAnswersTheNextPrompt(t *testing.T) {
	r, w := io.Pipe()
	defer w.Close()
	src := &countedReader{Reader: r}
	in := newWalkInput(t.Context(), src, nil)
	flow := in.flow()
	go func() { _, _ = flow.Read(make([]byte, 64)) }()
	for src.calls.Load() == 0 {
		time.Sleep(5 * time.Millisecond)
	}
	flow.close()
	go w.Write([]byte("answer\n"))
	if got, err := in.line(); err != nil || got != "answer" {
		t.Fatalf("the next prompt read %q, %v", got, err)
	}
	time.Sleep(50 * time.Millisecond)
	if n := src.calls.Load(); n != 1 {
		t.Fatalf("standard input was read %d times; a read started with no prompt waiting", n)
	}
}

func TestWalkFlowGivesOneLineAtATime(t *testing.T) {
	in := newWalkInput(t.Context(), strings.NewReader("one\ntwo\nthree\n"), nil)
	flow := in.flow()
	defer flow.close()
	buf := make([]byte, 64)
	n, err := flow.Read(buf)
	if err != nil || string(buf[:n]) != "one\n" {
		t.Fatalf("first read %q, %v", buf[:n], err)
	}
	if got, _ := in.line(); got != "two" {
		t.Fatalf("the prompt after it read %q", got)
	}
}

func TestSetupWalkEscapesForeignText(t *testing.T) {
	f := freshWalk(t)
	f.clients = []map[string]any{walkClient("claude-code", foreignSample, foreignSample, "not-configured", true)}
	f.clients[0]["config"] = foreignSample
	f.signIns = []map[string]any{{"provider": "pluxy/claude", "from": "elsewhere", "label": foreignSample}}
	f.picks[0]["title"] = foreignSample
	f.picks[0]["because"] = foreignSample
	f.picks = append(f.picks, walkPick("pluxy/other", "provider", foreignSample, false, false, foreignSample))
	f.imports = []map[string]any{{"kind": "cliproxyapi", "config": foreignSample, "auth_dir": "~/a", "accounts": 1, "address": foreignSample}}
	f.names = []string{foreignSample}
	out, errOut, code := f.walk("\n\n\n\nn\n\n\n")
	if code != 0 {
		t.Fatalf("exit %d\n%q\n%q", code, out, errOut)
	}
	assertNoRawControls(t, "stdout", out)
	assertNoRawControls(t, "stderr", errOut)
	wantAll(t, "stdout", out, foreignCellEscaped)
}

func TestSetupWalkEndsWithARealTest(t *testing.T) {
	f := freshWalk(t)
	out, errOut, code := f.walk("\n\nn\n\n\n")
	if code != 0 || f.called("POST /setup/clients/claude-code/test") != 1 || f.called("POST /setup/done") != 1 {
		t.Fatalf("exit %d, calls %v\n%s", code, f.calls, errOut)
	}
	wantAll(t, "stdout", out, "Claude Code: fake-model answered in 0.9 s through Work.", "Setup is finished.")
	wantNone(t, "stdout and stderr", out+errOut, "pluxy tool test", "Finish setup?")

	failing := freshWalk(t)
	failing.testFails = true
	_, errOut, code = failing.walk("\n\nn\n\n\nn\n")
	if code != 0 || failing.called("POST /setup/done") != 0 {
		t.Fatalf("after a failed test and n: exit %d, calls %v\n%s", code, failing.calls, errOut)
	}
	wantAll(t, "stderr", errOut, "Claude Code: the test request failed (503): no account can take it", "Finish setup? [Y/n]: ")

	declined := freshWalk(t)
	out, errOut, code = declined.walk("\n\nn\n\nn\n\n")
	if code != 0 || declined.called("POST /setup/clients/claude-code/test") != 0 || declined.called("POST /setup/done") != 1 {
		t.Fatalf("after declining the test: exit %d, calls %v\n%s", code, declined.calls, errOut)
	}
	wantAll(t, "stdout", out, "pluxy tool test claude-code sends one short message")
}

func TestSetupOffersToLinkOnlyOnAFreshComputer(t *testing.T) {
	const picks = `"picks":[{"id":"pluxy/claude","kind":"provider","title":"Claude","suggested":true}]`
	const fresh, none = `{"first_run":true,` + picks + `}`, `{"state":"none"}`
	for _, tc := range []struct {
		name, setup, link, devices string
		accounts                   cannedReply
		offer                      bool
	}{
		{"fresh", fresh, none, `{}`, listed(), true},
		{"last attempt failed", fresh, `{"state":"none","attempt":{"ended_at":"2026-12-24T14:02:08Z"}}`, `{}`, listed(), true},
		{"linked", fresh, linkedHere, `{}`, listed(), false},
		{"waiting", fresh, waitingHere, `{}`, listed(), false},
		{"home", fresh, none, `{"linking":{"open":true}}`, listed(), false},
		{"disabled account", fresh, none, `{}`, listed(`{"id":"mine","extension":"pluxy/claude","disabled":true}`), false},
		{"skipped accounts", `{"first_run":true,"skipped":["accounts"],` + picks + `}`, none, `{}`, listed(), false},
		{"finished", `{"first_run":false,` + picks + `}`, none, `{}`, listed(), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv, calls := scriptedCore(t, map[string][]cannedReply{
				"GET /setup": {ok(tc.setup)}, "GET /accounts": {tc.accounts}, "GET /status": {ok(`{}`)},
				"GET /link": {ok(tc.link)}, "GET /devices": {ok(tc.devices)},
			})
			w, asked := setupAt(srv.URL, "")
			want := "Install Claude?"
			if tc.offer {
				want = "Answer [1/2"
			}
			if err := w.run(); err != errWalkEnded || !strings.HasPrefix(asked.String(), want) {
				t.Fatalf("first prompt = %q, want %q, error %v after %v", asked.String(), want, err, calls())
			}
		})
	}
}

func TestSetupCanSignInLocallyAfterBackingOutOfLinking(t *testing.T) {
	f := freshWalk(t)
	f.methods = []any{map[string]any{"method": "api_key", "kind": "api_key", "label": "API key",
		"inputs": []any{map[string]any{"name": "api_key", "label": "API key", "secret": true}}}}
	key := newAccountID()
	var out, asked strings.Builder
	x := &invocation{ctx: t.Context(), client: &management.Client{URL: f.srv.URL, Key: newAccountID()}, tty: true, getenv: noEnv,
		stdin: strings.NewReader("2\nback\n1\n\n\n" + key + "\n"), stdout: &out, stderr: &asked}
	if err := walkSetup(x); err != errWalkEnded {
		t.Fatalf("setup returned %v, want it to stop at the next question", err)
	}
	added := f.sent("POST /accounts")
	if len(added) != 1 || added[0]["input"].(map[string]any)["api_key"] != key || f.called("POST /link") != 0 {
		t.Fatal("the local sign-in did not get its answer or setup tried to link")
	}
	wantAll(t, "stderr", asked.String(), "API key:", "Add another Claude account?")
}

func TestSetupCanContinueLocallyWithoutLinkSupport(t *testing.T) {
	for _, tc := range []struct {
		path   string
		status int
		local  bool
	}{
		{"GET /link", http.StatusNotFound, true},
		{"GET /devices", http.StatusServiceUnavailable, true},
		{"GET /link", http.StatusUnauthorized, false},
		{"GET /devices", http.StatusForbidden, false},
	} {
		t.Run(http.StatusText(tc.status), func(t *testing.T) {
			replies := map[string][]cannedReply{
				"GET /setup":    {ok(`{"first_run":true,"picks":[{"id":"pluxy/claude","kind":"provider","suggested":true}]}`)},
				"GET /accounts": {listed()}, "GET /status": {ok(`{}`)},
				"GET /link": {ok(`{"state":"none"}`)},
			}
			replies[tc.path] = []cannedReply{{tc.status, apiError("unavailable", http.StatusText(tc.status))}}
			srv, calls := scriptedCore(t, replies)
			w, asked := setupAt(srv.URL, "")
			err := w.run()
			if tc.local {
				wantAll(t, "stderr", asked.String(), "warning", http.StatusText(tc.status), "Install Claude?")
				wantNone(t, "stderr", asked.String(), "Answer [1/2")
			} else if err == nil || exitCode(err, false) != exitRefused || asked.Len() != 0 {
				t.Errorf("setup returned %v with prompts %q after %v", err, asked.String(), calls())
			}
		})
	}
}

func TestSetupChecksTheLentAccountAgainBeforeTestingTheTool(t *testing.T) {
	f := freshWalk(t)
	f.firstRun, f.updateAsked = false, false
	f.clients[0]["state"] = management.ClientStateConfigured
	f.pick("pluxy/claude")["installed"] = true
	w, asked := setupAt(f.srv.URL, "\n\n")
	w.device, w.x.getenv = true, noEnv
	var out strings.Builder
	w.x.stdout = &out
	before, err := w.load()
	if err != nil {
		t.Fatal(err)
	}
	f.mu.Lock()
	f.accounts = []map[string]any{{"id": "work", "name": "Work", "extension": "pluxy/claude", "source": "home", "state": "active", "health": map[string]any{"state": "ok"}}}
	f.mu.Unlock()
	if err := w.finish(before); err != nil {
		t.Fatal(err)
	}
	wantAll(t, "stderr", asked.String(), updateCheckQuestion, "Send one short message")
	wantAll(t, "stdout", out.String(), "fake-model answered")
	wantNone(t, "stdout", out.String(), "None is ready yet")
}
