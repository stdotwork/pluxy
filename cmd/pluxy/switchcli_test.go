package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
)

type fakeSwitchCore struct {
	mu       sync.Mutex
	imports  string
	firstRun bool
	reply    string
	calls    []string
	requests []map[string]any
	ifMatch  []string
	srv      *httptest.Server
}

const (
	switchedReply = `{"dry_run":false,"done":true,"address":"127.0.0.1:18317","import":{"dry_run":false,"brought":[{"what":"api-keys","as":"1 client key"}],"changed":[],"not_brought":[]},"steps":[{"what":"import","status":"done","detail":"2 brought"},{"what":"stop CLIProxyAPI","status":"done","detail":"cli-proxy-api (PID 41)"}],"advice":["pluxy stops when this computer restarts. To keep it running, run: pluxy service install"]}`
	planReply     = `{"dry_run":true,"done":false,"address":"127.0.0.1:18317","steps":[{"what":"import","status":"would"},{"what":"stop CLIProxyAPI","status":"would"}],"advice":[]}`
	failedReply   = `{"dry_run":false,"done":false,"address":"127.0.0.1:18317","steps":[{"what":"stop CLIProxyAPI","status":"done"},{"what":"answer on 127.0.0.1:18317","status":"failed","detail":"taking it: refused"},{"what":"start CLIProxyAPI again","status":"undone"}],"advice":[]}`
)

func newFakeSwitchCore(t *testing.T, imports string) *fakeSwitchCore {
	t.Helper()
	f := &fakeSwitchCore{imports: imports}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		path := strings.TrimPrefix(r.URL.Path, "/v0/management")
		f.calls = append(f.calls, r.Method+" "+path)
		switch r.Method + " " + path {
		case "GET /setup":
			fmt.Fprintf(w, `{"first_run":%v,"scanning":false,"scanned_at":"2026-11-19T12:00:00Z","found":{"clients":[],"sign_ins":[],"imports":[%s],"core":{"listen":"127.0.0.1:8330","reachable_from_network":false}},"picks":[]}`, f.firstRun, f.imports)
		case "GET /settings":
			w.Header().Set("ETag", `"sha256:seen"`)
			w.Write([]byte(`{}`))
		case "POST /setup/switch", "POST /setup/switch/back":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			f.requests = append(f.requests, body)
			f.ifMatch = append(f.ifMatch, r.Header.Get("If-Match"))
			reply := f.reply
			if body["dry_run"] == true && !strings.Contains(reply, `"dry_run":true`) {
				reply = planReply
			}
			w.Write([]byte(reply))
		default:
			w.WriteHeader(http.StatusNotFound)
			w.Write([]byte(`{"error":{"code":"not_found","message":"nope"}}`))
		}
	}))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeSwitchCore) run(stdin string, tty bool, args ...string) (string, string, int) {
	env := func(k string) string {
		return map[string]string{"PLUXY_URL": f.srv.URL, "PLUXY_MANAGEMENT_KEY": "k"}[k]
	}
	var out, errOut bytes.Buffer
	code := runCLIWithInput(args, strings.NewReader(stdin), &out, &errOut, env, tty)
	return out.String(), errOut.String(), code
}

func (f *fakeSwitchCore) posted() []map[string]any {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]map[string]any(nil), f.requests...)
}

func (f *fakeSwitchCore) called(call string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, c := range f.calls {
		if c == call {
			return true
		}
	}
	return false
}

func importRow(config string, running bool) string {
	row := fmt.Sprintf(`{"kind":"cliproxyapi","config":%q,"auth_dir":"~/.cli-proxy-api","accounts":2,"address":":8317"`, config)
	if running {
		row += `,"running":{"pid":41}`
	}
	return row + "}"
}

func TestCLISwitchCPAChoosesTheSetup(t *testing.T) {
	for _, tc := range []struct {
		name       string
		imports    []string
		wantConfig string
		wantCode   int
		wantErr    []string
	}{
		{name: "one found", imports: []string{importRow("~/cliproxyapi/config.yaml", false)}, wantConfig: "~/cliproxyapi/config.yaml"},
		{name: "one of several runs", imports: []string{importRow("~/a/config.yaml", false), importRow("~/b/config.yaml", true), importRow("~/c/config.yaml", false)}, wantConfig: "~/b/config.yaml"},
		{name: "another kind is not counted", imports: []string{`{"kind":"other","config":"~/x.yaml","auth_dir":"~/x","accounts":1}`, importRow("~/cliproxyapi/config.yaml", false)}, wantConfig: "~/cliproxyapi/config.yaml"},
		{name: "several and none runs", imports: []string{importRow("~/a/config.yaml", false), importRow("~/b/config.yaml", false)}, wantCode: 2,
			wantErr: []string{"found several CLIProxyAPI setups", "~/a/config.yaml", "~/b/config.yaml", "name the one to switch from"}},
		{name: "several run", imports: []string{importRow("~/a/config.yaml", true), importRow("~/b/config.yaml", true)}, wantCode: 2,
			wantErr: []string{"found several CLIProxyAPI setups", "~/a/config.yaml", "~/b/config.yaml"}},
		{name: "none", imports: nil, wantCode: 2, wantErr: []string{"found no CLIProxyAPI setup", "pluxy switch cpa ~/cliproxyapi/config.yaml"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFakeSwitchCore(t, strings.Join(tc.imports, ","))
			f.reply = switchedReply
			_, errOut, code := f.run("", false, "switch", "cpa", "--yes")
			if code != tc.wantCode {
				t.Fatalf("exit %d, want %d: %s", code, tc.wantCode, errOut)
			}
			if tc.wantCode != 0 {
				for _, want := range tc.wantErr {
					if !strings.Contains(errOut, want) {
						t.Errorf("stderr %q lacks %q", errOut, want)
					}
				}
				if got := f.posted(); len(got) != 0 {
					t.Errorf("the switch was called: %v", got)
				}
				return
			}
			got := f.posted()
			if len(got) != 1 || got[0]["config"] != tc.wantConfig || got[0]["dry_run"] == true {
				t.Errorf("requests %v, want one real switch of %s", got, tc.wantConfig)
			}
		})
	}
}

func TestCLISwitchCPAWithAFileDoesNotScan(t *testing.T) {
	f := newFakeSwitchCore(t, importRow("~/other/config.yaml", true))
	f.reply = switchedReply
	_, errOut, code := f.run("", false, "switch", "cpa", "--yes", "--auth-dir", "~/auths", "~/given/config.yaml")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errOut)
	}
	if f.called("GET /setup") {
		t.Errorf("the setup scan was asked for although a file was named")
	}
	got := f.posted()
	if len(got) != 1 || got[0]["config"] != "~/given/config.yaml" || got[0]["auth_dir"] != "~/auths" {
		t.Errorf("requests %v", got)
	}

	f = newFakeSwitchCore(t, "")
	f.reply = switchedReply
	if _, errOut, code = f.run("", false, "switch", "cpa", "--yes", "conf/relative.yaml"); code != 0 {
		t.Fatalf("exit %d: %s", code, errOut)
	}
	abs, _ := filepath.Abs("conf/relative.yaml")
	if got := f.posted(); len(got) != 1 || got[0]["config"] != abs {
		t.Errorf("requests %v, want the config as %s", got, abs)
	}
}

func TestCLISwitchCPAAsksOnlyOnATerminal(t *testing.T) {
	f := newFakeSwitchCore(t, importRow("~/cliproxyapi/config.yaml", true))
	f.reply = switchedReply
	_, errOut, code := f.run("", false, "switch", "cpa")
	if code != 2 || !strings.Contains(errOut, "--yes") || !strings.Contains(errOut, "--dry-run") {
		t.Errorf("exit %d: %q, want a usage error naming --yes and --dry-run", code, errOut)
	}
	if got := f.posted(); len(got) != 0 {
		t.Errorf("the switch was called without --yes: %v", got)
	}

	f = newFakeSwitchCore(t, importRow("~/cliproxyapi/config.yaml", true))
	f.reply = switchedReply
	out, errOut, code := f.run("n\n", true, "switch", "cpa")
	if code != 0 || !strings.Contains(out, "The switch would:") || !strings.Contains(errOut, "Switch now? [y/N]:") || !strings.Contains(errOut, "nothing changed") {
		t.Errorf("answer n: exit %d\nstdout %s\nstderr %s", code, out, errOut)
	}
	if got := f.posted(); len(got) != 1 || got[0]["dry_run"] != true {
		t.Errorf("answer n: requests %v, want only the plan", got)
	}

	f = newFakeSwitchCore(t, importRow("~/cliproxyapi/config.yaml", true))
	f.reply = switchedReply
	out, errOut, code = f.run("y\n", true, "switch", "cpa")
	if code != 0 || !strings.Contains(out, "The switch would:") || !strings.Contains(out, "Done. pluxy answers on 127.0.0.1:18317.") {
		t.Errorf("answer y: exit %d\nstdout %s\nstderr %s", code, out, errOut)
	}
	if got := f.posted(); len(got) != 2 || got[0]["dry_run"] != true || got[1]["dry_run"] == true {
		t.Errorf("answer y: requests %v, want the plan, then the switch", got)
	}
	if want := []string{"", `"sha256:seen"`}; !slices.Equal(f.ifMatch, want) {
		t.Errorf("answer y: If-Match of the plan and the switch = %q, want %q: the version read before the plan", f.ifMatch, want)
	}
}

func TestCLISwitchCPADryRun(t *testing.T) {
	f := newFakeSwitchCore(t, importRow("~/cliproxyapi/config.yaml", true))
	f.reply = switchedReply
	out, errOut, code := f.run("", false, "switch", "cpa", "--dry-run")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errOut)
	}
	if got := f.posted(); len(got) != 1 || got[0]["dry_run"] != true || got[0]["config"] != "~/cliproxyapi/config.yaml" {
		t.Errorf("requests %v", got)
	}
	for _, want := range []string{"The switch would:", "STEP", "stop CLIProxyAPI", "would"} {
		if !strings.Contains(out, want) {
			t.Errorf("stdout lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "Done.") {
		t.Errorf("a dry run says it is done:\n%s", out)
	}

	f = newFakeSwitchCore(t, importRow("~/cliproxyapi/config.yaml", true))
	f.reply = switchedReply
	if _, errOut, code = f.run("", true, "switch", "cpa", "--dry-run"); code != 0 {
		t.Fatalf("on a terminal: exit %d: %s", code, errOut)
	}
	if got := f.posted(); len(got) != 1 || strings.Contains(errOut, "Switch now?") {
		t.Errorf("a dry run on a terminal asked or switched: %v %q", got, errOut)
	}
}

func TestCLISwitchCPAReportsWhatTheSwitchDid(t *testing.T) {
	f := newFakeSwitchCore(t, importRow("~/cliproxyapi/config.yaml", true))
	f.reply = switchedReply
	out, errOut, code := f.run("", false, "switch", "cpa", "--yes")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errOut)
	}
	for _, want := range []string{"Done. pluxy answers on 127.0.0.1:18317.", "stop CLIProxyAPI", "cli-proxy-api (PID 41)", "pluxy service install", "Brought (1):", "1 client key"} {
		if !strings.Contains(out, want) {
			t.Errorf("stdout lacks %q:\n%s", want, out)
		}
	}
}

func TestCLISwitchCPAThatDidNotFinishFails(t *testing.T) {
	f := newFakeSwitchCore(t, importRow("~/cliproxyapi/config.yaml", true))
	f.reply = failedReply
	out, errOut, code := f.run("", false, "switch", "cpa", "--yes")
	if code == 0 {
		t.Fatalf("exit 0 although the switch did not finish:\n%s\n%s", out, errOut)
	}
	if !strings.Contains(out, "The switch stopped:") || !strings.Contains(out, "failed") || !strings.Contains(out, "undone") || strings.Contains(out, "Done.") {
		t.Errorf("stdout:\n%s", out)
	}
	if !strings.Contains(errOut, "did not finish") {
		t.Errorf("stderr %q", errOut)
	}
}

func TestCLISwitchCPAJSONPrintsTheReport(t *testing.T) {
	f := newFakeSwitchCore(t, importRow("~/cliproxyapi/config.yaml", true))
	f.reply = switchedReply
	out, errOut, code := f.run("", false, "switch", "cpa", "--yes", "--json")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errOut)
	}
	var rep struct {
		Done    bool   `json:"done"`
		Address string `json:"address"`
	}
	if err := json.Unmarshal([]byte(out), &rep); err != nil || !rep.Done || rep.Address != "127.0.0.1:18317" {
		t.Errorf("stdout %q: %v", out, err)
	}
}

func TestCLISwitchBack(t *testing.T) {
	const backReply = `{"dry_run":false,"done":true,"address":"127.0.0.1:8330","steps":[{"what":"answer on 127.0.0.1:8330 again","status":"done"},{"what":"start CLIProxyAPI","status":"done"}],"advice":[]}`
	t.Run("not on a terminal without a flag", func(t *testing.T) {
		f := newFakeSwitchCore(t, "")
		f.reply = backReply
		_, errOut, code := f.run("", false, "switch", "back")
		if code != 2 || !strings.Contains(errOut, "--yes") {
			t.Errorf("exit %d: %q", code, errOut)
		}
		if got := f.posted(); len(got) != 0 {
			t.Errorf("requests %v", got)
		}
	})
	t.Run("yes", func(t *testing.T) {
		f := newFakeSwitchCore(t, "")
		f.reply = backReply
		out, errOut, code := f.run("", false, "switch", "back", "--yes")
		if code != 0 {
			t.Fatalf("exit %d: %s", code, errOut)
		}
		if got := f.posted(); len(got) != 1 || got[0]["dry_run"] == true {
			t.Errorf("requests %v", got)
		}
		if !strings.Contains(out, "Done. pluxy answers on 127.0.0.1:8330.") || !strings.Contains(out, "start CLIProxyAPI") {
			t.Errorf("stdout:\n%s", out)
		}
	})
	t.Run("dry run", func(t *testing.T) {
		f := newFakeSwitchCore(t, "")
		f.reply = backReply
		out, errOut, code := f.run("", false, "switch", "back", "--dry-run")
		if code != 0 {
			t.Fatalf("exit %d: %s", code, errOut)
		}
		if got := f.posted(); len(got) != 1 || got[0]["dry_run"] != true {
			t.Errorf("requests %v", got)
		}
		if !strings.Contains(out, "Switching back would:") {
			t.Errorf("stdout:\n%s", out)
		}
	})
	t.Run("asks on a terminal", func(t *testing.T) {
		f := newFakeSwitchCore(t, "")
		f.reply = backReply
		_, errOut, code := f.run("n\n", true, "switch", "back")
		if code != 0 || !strings.Contains(errOut, "Switch back now? [y/N]:") || !strings.Contains(errOut, "nothing changed") {
			t.Errorf("answer n: exit %d: %q", code, errOut)
		}
		if got := f.posted(); len(got) != 1 || got[0]["dry_run"] != true {
			t.Errorf("answer n: requests %v", got)
		}
		f = newFakeSwitchCore(t, "")
		f.reply = backReply
		out, _, code := f.run("y\n", true, "switch", "back")
		if code != 0 || !strings.Contains(out, "Done.") {
			t.Errorf("answer y: exit %d: %s", code, out)
		}
		if got := f.posted(); len(got) != 2 || got[0]["dry_run"] != true || got[1]["dry_run"] == true {
			t.Errorf("answer y: requests %v", got)
		}
	})
	t.Run("did not finish", func(t *testing.T) {
		f := newFakeSwitchCore(t, "")
		f.reply = failedReply
		out, errOut, code := f.run("", false, "switch", "back", "--yes")
		if code == 0 || !strings.Contains(out, "Switching back stopped:") || !strings.Contains(errOut, "did not finish") {
			t.Errorf("exit %d\nstdout %s\nstderr %s", code, out, errOut)
		}
	})
}

func TestCLISwitchRefusalIsNotASuccess(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusConflict)
		w.Write([]byte(`{"error":{"code":"conflict","message":"2 programs run CLIProxyAPI with /h/c.yaml; stop all but one, then switch"}}`))
	}))
	defer srv.Close()
	env := func(k string) string {
		return map[string]string{"PLUXY_URL": srv.URL, "PLUXY_MANAGEMENT_KEY": "k"}[k]
	}
	var out, errOut bytes.Buffer
	code := runCLIWithInput([]string{"switch", "cpa", "--yes", "/h/c.yaml"}, strings.NewReader(""), &out, &errOut, env, false)
	if code != exitChange || !strings.Contains(errOut.String(), "2 programs run CLIProxyAPI") {
		t.Errorf("exit %d: %q", code, errOut.String())
	}
}

func TestCLISetupSuggestsTheSwitch(t *testing.T) {
	for _, tc := range []struct {
		name    string
		imports string
		want    string
	}{
		{"spaces", importRow("~/my apps/config.yaml", true), `Next: pluxy switch cpa "~/my apps/config.yaml" brings`},
		{"not switched", importRow("~/cliproxyapi/config.yaml", true), "Next: pluxy switch cpa ~/cliproxyapi/config.yaml brings that CLIProxyAPI setup across and takes its place on :8317"},
		{"already switched", strings.TrimSuffix(importRow("~/cliproxyapi/config.yaml", true), "}") + `,"switched":{"at":"2026-11-20T08:30:05Z","address":":8317","before":"127.0.0.1:8330"}}`, ""},
		{"already imported", strings.TrimSuffix(importRow("~/cliproxyapi/config.yaml", true), "}") + `,"last_import":{"at":"2026-11-20T08:30:05Z","brought":1,"changed":0,"not_brought":0}}`, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFakeSwitchCore(t, tc.imports)
			f.firstRun = true
			_, errOut, code := f.run("", false, "setup")
			if code != 0 {
				t.Fatalf("exit %d: %s", code, errOut)
			}
			if tc.want == "" {
				if strings.Contains(errOut, "pluxy switch cpa") {
					t.Errorf("stderr suggests the switch: %q", errOut)
				}
				return
			}
			if !strings.Contains(errOut, tc.want) {
				t.Errorf("stderr %q lacks %q", errOut, tc.want)
			}
		})
	}
}
