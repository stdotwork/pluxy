package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func expandForeign(s string, terminal bool) string {
	cell, multi, key, live := foreignSample, foreignSample, "\x1bc", foreignLiveSample
	if terminal {
		cell, multi, key, live = foreignCellEscaped, foreignMultiEscaped, `\x1bc`, foreignLiveEscaped
	}
	return strings.NewReplacer("{cell}", cell, "{multi}", multi, "{key}", key, "{live}", live).Replace(s)
}

func TestForeignTextSitesTerminalEscaping(t *testing.T) {
	q := mustJSONString(t, foreignSample)
	setup := `{"first_run":true,"scanning":false,"found":{"clients":[],"sign_ins":[],"imports":[],"core":{"listen":` + q +
		`,"reachable_from_network":false}},"picks":[{"id":` + q + `,"kind":"provider","title":"T","summary":"S","installed":false,"suggested":true}],"update_check_asked":true}`
	paste := `{"tool":"pi","name":` + q + `,"base_url":` + q + `,"key":"<client-key:1d2e (\u001bc******89)>","files":[{"path":` + q +
		`,"content":` + q + `}],"note":` + q + `}`
	live := mustJSONString(t, foreignLiveSample)
	extCommands := `{"commands":[{"name":"count","summary":` + q + `,"usage":` + q + `,"package":"acme/count","package_title":` + q + `,"timeout_seconds":600}]}`
	pkg := `{"package":{"id":` + q + `,"version":` + q + `,"state":` + q + `,"source":{"kind":"folder","path":` + q + `}}}`

	cases := []struct {
		name    string
		args    []string
		stdin   string
		routes  map[string]string
		wantOut []string
		wantErr []string
		code    int

		terminalOnly bool
	}{
		{
			name:    "requests: model, account, key, endpoint and trace",
			args:    []string{"requests"},
			routes:  map[string]string{"GET /requests": `{"requests":[{"id":` + q + `,"started_at":"2026-01-01T00:00:00Z","endpoint":` + q + `,"stream":true,"model":` + q + `,"key_id":` + q + `,"account":` + q + `}]}`},
			wantOut: []string{"AGE", "TRACE\n"},
		},
		{
			name:    "request cancel: the trace core answered with",
			args:    []string{"request", "cancel", "t1"},
			routes:  map[string]string{"POST /requests/t1/cancel": `{"request":{"id":` + q + `,"started_at":"2026-01-01T00:00:00Z","endpoint":"/v1/messages","stream":true}}`},
			wantOut: []string{"request {cell} cancelled\n"},
		},
		{
			name: "setup --yes: the coding tools found",
			args: []string{"setup", "--yes"},
			routes: map[string]string{"GET /setup": `{"first_run":true,"found":{"clients":[{"id":"x","name":` + q + `,"installed":true,"config":"c","state":"not-configured"}],"sign_ins":[],"imports":[]},"picks":[],"update_check_asked":true}`,
				"GET /accounts": `{"accounts":[]}`, "GET /status": `{}`},
			code:    exitWaiting,
			wantOut: []string{"Found: coding tools {cell}\n"},
		},
		{
			name:   "setup apply: confirm prompt and next step",
			args:   []string{"setup", "apply"},
			stdin:  "n\n",
			routes: map[string]string{"GET /setup": setup},
			wantErr: []string{
				"Apply suggested picks ({cell})? [y/N]: ",
				"Next: pluxy setup apply --yes installs what core suggests ({multi}).\n",
			},
		},
		{
			name:   "client show: name, address, path, file content, note and stored key hint",
			args:   []string{"client", "show", "pi", "--key-id", "1d2e"},
			routes: map[string]string{"GET /setup/clients/pi/paste": paste},
			wantOut: []string{
				"Client: {cell}\nAddress: {cell}\n",
				"\n{cell}:\n{multi}\n",
				"{multi}\n\n{multi}\n",
			},
			wantErr: []string{
				"Replace <client-key:1d2e ({key}******89)> with that key's full value",
			},
		},
		{
			name:    "ext install",
			args:    []string{"ext", "install", "pluxy/x"},
			routes:  map[string]string{"POST /packages": pkg},
			wantOut: []string{"{cell} {cell} installed from folder {cell}: {cell}, Unverified\n"},
		},
		{
			name:    "ext enable",
			args:    []string{"ext", "enable", "pluxy/x"},
			routes:  map[string]string{"POST /packages/pluxy/x/enable": pkg},
			wantOut: []string{"{cell} enabled: {cell}\n"},
		},
		{
			name:    "route with no account to try",
			args:    []string{"route", "m"},
			routes:  map[string]string{"GET /route": `{"model":` + q + `,"order":[],"left_out":[{"id":"a1","account":"acc_1","state":"disabled"}]}`},
			wantOut: []string{"no account would be tried for {cell}\n"},
		},
		{
			name: "route: headers, fold and providers off",
			args: []string{"route", "m"},
			routes: map[string]string{"GET /route": `{"model":` + q + `,"account":` + q + `,"chain":[{"model":"x"}],"decided_by":` + q +
				`,"order":[{"id":"a1","provider":"p","model":"x","step":1}],"left_out":[{"id":` + q + `,"reason":"not_offered"}],"providers_off":[{"provider":` + q + `,"state":` + q + `,"accounts":["z"]}]}`},
			wantOut: []string{
				"chain {cell}: x\n",
				"{cell} picks among the first group",
				"the request names account {cell}, so",
				"{cell} does not offer a model of chain {cell}\n",
				"1 account of {cell} is not considered: the provider is {cell}\n",
			},
		},
		{
			name:    "route: a virtual model and its router",
			args:    []string{"route", "m"},
			routes:  map[string]string{"GET /route": `{"model":` + q + `,"virtual":` + q + `,"order":[],"left_out":[]}`},
			wantOut: []string{"{cell} is a virtual model: {cell} chooses"},
		},
		{
			name: "notifications: package, tone, title and body",
			args: []string{"notifications"},
			routes: map[string]string{"GET /notifications": `{"notifications":[{"id":"n-2","package":` + q + `,"tone":` + q + `,"title":` + q + `,"body":` + q + `,"at":"2026-01-01T00:00:00Z"},` +
				`{"id":"n-1","package":"acme/alerts","tone":"warn","title":"Running low","at":"2026-01-01T00:00:00Z"}]}`},
			wantOut: []string{"  {cell}  {cell}  {cell}\n{multi}\n\n", "  acme/alerts  warn  Running low\n"},
		},
		{
			name:    "an extension command's output on each stream",
			args:    []string{"count"},
			routes:  map[string]string{"POST /extensions/commands/run": `{"type":"out","text":` + live + "}\n" + `{"type":"err","text":` + live + "}\n" + `{"type":"exit","code":0}`},
			wantOut: []string{"{live}"},
			wantErr: []string{"{live}"},
		},
		{
			name:    "an extension command's last line, an error",
			args:    []string{"count"},
			routes:  map[string]string{"POST /extensions/commands/run": `{"type":"error","error":{"code":"extension_crashed","message":` + q + `}}`},
			wantErr: []string{"pluxy: count: {multi}\n"},
			code:    exitFailed,
		},
		{
			name:    "ext commands: name, usage, package title and summary",
			args:    []string{"ext", "commands"},
			routes:  map[string]string{"GET /extensions/commands": extCommands},
			wantOut: []string{"count {cell}", "{cell}\n"},

			terminalOnly: true,
		},
		{
			name:    "help: an extension command's usage, summary and package title",
			args:    []string{"help"},
			routes:  map[string]string{"GET /extensions/commands": extCommands},
			wantOut: []string{"\nFrom extensions:\n  count {cell}", "{cell} ({cell})\n"},

			terminalOnly: true,
		},
		{
			name:    "help of an extension command: usage, summary and package title",
			args:    []string{"help", "count"},
			routes:  map[string]string{"GET /extensions/commands": extCommands},
			wantOut: []string{"usage: pluxy count {cell}\n", "  {cell}\n", "  from the package {cell} (acme/count)\n"},
		},
		{
			name:    "account import: skipped line",
			args:    []string{"account", "import", "{file}"},
			routes:  map[string]string{"POST /accounts/import": `{"imported":[],"skipped":[` + q + `]}`},
			wantOut: []string{"skipped: {cell}\n"},
		},
		{
			name:    "status: config notices",
			args:    []string{"status"},
			routes:  map[string]string{"GET /status": `{"version":"1.2.3","active":{"revision":1},"desired":{"revision":1},"notices":[` + q + `],"extensions":[]}`},
			wantOut: []string{"warning: {cell}\n"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			file := filepath.Join(t.TempDir(), "cred.json")
			if err := os.WriteFile(file, []byte(`{}`), 0o600); err != nil {
				t.Fatal(err)
			}
			args := append([]string(nil), tc.args...)
			for i, a := range args {
				if a == "{file}" {
					args[i] = file
				}
			}
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				body, ok := tc.routes[r.Method+" "+strings.TrimPrefix(r.URL.Path, "/v0/management")]
				if !ok {
					w.WriteHeader(http.StatusNotFound)
					return
				}
				w.Write([]byte(body + "\n"))
			}))
			defer srv.Close()

			for _, terminal := range []bool{true, false} {
				out, errOut, code := runWithTerminalsTTY(srv, terminal, terminal, true, strings.NewReader(tc.stdin), args...)
				if code != tc.code {
					t.Fatalf("terminal=%v: code=%d out=%q err=%q", terminal, code, out, errOut)
				}
				if terminal {
					assertNoRawControls(t, "stdout", out)
					assertNoRawControls(t, "stderr", errOut)
				}
				if tc.terminalOnly && !terminal {
					continue
				}
				for _, want := range tc.wantOut {
					if want = expandForeign(want, terminal); !strings.Contains(out, want) {
						t.Errorf("terminal=%v: stdout lacks %q:\n%q", terminal, want, out)
					}
				}
				for _, want := range tc.wantErr {
					if want = expandForeign(want, terminal); !strings.Contains(errOut, want) {
						t.Errorf("terminal=%v: stderr lacks %q:\n%q", terminal, want, errOut)
					}
				}
			}
		})
	}
}

func TestSignInForeignTextTerminalEscaping(t *testing.T) {
	cases := []struct {
		name    string
		method  string
		stdin   string
		setup   func(f *fakeAccountCore)
		wantErr string
	}{
		{
			name:   "label of a field the sign-in asks for",
			method: "input",
			stdin:  "1\n",
			setup: func(f *fakeAccountCore) {
				f.onCreate = func(l *fakeAccountLogin) {
					l.prompt = map[string]any{"kind": "input", "message": "Enter the code.",
						"inputs": []any{map[string]any{"name": "code", "label": foreignSample}}}
				}
			},
			wantErr: "{cell}: ",
		},
		{
			name:    "label of a field asked for before the sign-in starts",
			method:  "triple",
			stdin:   "1\n\n3\n",
			setup:   func(f *fakeAccountCore) { f.firstLabel = foreignSample },
			wantErr: "{cell}: ",
		},
		{
			name:   "reason core gave for refusing an answer",
			method: "input",
			stdin:  "1\n1\n",
			setup: func(f *fakeAccountCore) {
				f.onCreate = func(l *fakeAccountLogin) { l.failInputs, l.failMessage = 1, foreignSample }
			},
			wantErr: "the sign-in did not take that ({multi}",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			for _, terminal := range []bool{true, false} {
				f := newFakeAccountCore(t)
				tc.setup(f)
				out, errOut, code := runWithTerminalsTTY(f.srv, false, terminal, true, strings.NewReader(tc.stdin),
					"account", "add", "test/ext", "--method", tc.method, "--id", "acc-1")
				if code != 0 {
					t.Fatalf("terminal=%v: code=%d out=%q err=%q", terminal, code, out, errOut)
				}
				if terminal {
					assertNoRawControls(t, "stderr", errOut)
				}
				if want := expandForeign(tc.wantErr, terminal); !strings.Contains(errOut, want) {
					t.Errorf("terminal=%v: stderr lacks %q:\n%q", terminal, want, errOut)
				}
			}
		})
	}
}
