package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func runWithTerminals(srv *httptest.Server, stdoutTerm, stderrTerm bool, stdin io.Reader, args ...string) (string, string, int) {
	return runWithTerminalsTTY(srv, stdoutTerm, stderrTerm, false, stdin, args...)
}

func runWithTerminalsTTY(srv *httptest.Server, stdoutTerm, stderrTerm, tty bool, stdin io.Reader, args ...string) (string, string, int) {
	oldOut, oldErr := stdoutIsTerminal, stderrIsTerminal
	stdoutIsTerminal = func(io.Writer) bool { return stdoutTerm }
	stderrIsTerminal = func(io.Writer) bool { return stderrTerm }
	defer func() {
		stdoutIsTerminal = oldOut
		stderrIsTerminal = oldErr
	}()
	var out, errOut bytes.Buffer
	env := func(k string) string {
		return map[string]string{"PLUXY_URL": srv.URL, "PLUXY_MANAGEMENT_KEY": "k"}[k]
	}
	if stdin == nil {
		stdin = strings.NewReader("")
	}
	code := runCLIWithInput(args, stdin, &out, &errOut, env, tty)
	return out.String(), errOut.String(), code
}

const foreignSample = "x\x1b]0;title\x07\x1b[31m\n\t\u009by"
const foreignCellEscaped = `x\x1b]0;title\x07\x1b[31m\x0a\x09\u009by`
const foreignMultiEscaped = "x\\x1b]0;title\\x07\\x1b[31m\n\t\\u009by"

const foreignLiveSample = "x\x1b]0;title\x07\x1b[2J\n\t\u009by"
const foreignLiveEscaped = "x\\x1b]0;title\\x07\\x1b[2J\n\t\\u009by"

func mustJSONString(t *testing.T, s string) string {
	t.Helper()
	b, err := json.Marshal(s)
	if err != nil {
		t.Fatalf("json.Marshal(%q): %v", s, err)
	}
	return string(b)
}

func assertNoRawControls(t *testing.T, label, s string) {
	t.Helper()
	if strings.Contains(s, "\x1b") {
		t.Errorf("%s contains raw ESC:\n%q", label, s)
	}
	if strings.Contains(s, "\u009b") {
		t.Errorf("%s contains raw C1 control:\n%q", label, s)
	}
	if strings.Contains(s, "\x07") {
		t.Errorf("%s contains raw BEL:\n%q", label, s)
	}
}

func TestTableCommandsTerminalEscaping(t *testing.T) {
	q := mustJSONString(t, foreignSample)

	cases := []struct {
		name     string
		args     []string
		body     string
		wantRows int
	}{
		{
			name:     "usage by model",
			args:     []string{"usage"},
			body:     `{"enabled":true,"by":"model","requests":1,"failure":0,"tokens":{"input_tokens":1,"output_tokens":2},"breakdown":[{"name":` + q + `,"requests":1,"failure":0,"tokens":{"input_tokens":1,"output_tokens":2}}]}` + "\n",
			wantRows: 4,
		},
		{
			name:     "usage by account",
			args:     []string{"usage", "--by", "account"},
			body:     `{"enabled":true,"by":"account","requests":1,"failure":0,"tokens":{"input_tokens":1,"output_tokens":2},"breakdown":[{"name":` + q + `,"provider":` + q + `,"requests":1,"failure":0,"tokens":{"input_tokens":1,"output_tokens":2}}]}` + "\n",
			wantRows: 4,
		},
		{
			name:     "account list",
			args:     []string{"account", "list"},
			body:     `{"accounts":[{"id":"acc-1","public_id":"pub-1","label":` + q + `,"extension":"pluxy/codex","source":"oauth","health":{"state":"cooling","why":` + q + `}}]}` + "\n",
			wantRows: 2,
		},
		{
			name:     "account models",
			args:     []string{"account", "models", "acc-1"},
			body:     `{"from":` + q + `,"models":[{"id":` + q + `,"names":[` + q + `],"owned_by":` + q + `}]}` + "\n",
			wantRows: 3,
		},
		{
			name:     "model list",
			args:     []string{"model", "list"},
			body:     `{"models":[{"id":` + q + `,"extension":"pluxy/codex","upstream":` + q + `,"from":"live","accounts":["acc-1"]}]}` + "\n",
			wantRows: 2,
		},
		{
			name:     "model refresh",
			args:     []string{"model", "refresh"},
			body:     `{"accounts":[{"account":"acc-1","models":0,"error":` + q + `,"kept":false},{"account":"acc-2","models":2,"error":` + q + `,"kept":true}],"models":[]}` + "\n",
			wantRows: 3,
		},
		{
			name:     "ext list",
			args:     []string{"ext", "list"},
			body:     `{"packages":[{"id":"pluxy/codex","version":` + q + `,"enabled":true,"state":"crashed","error":` + q + `,"registry":` + q + `,"update":` + q + `,"rolled_back":{"from":` + q + `,"reason":` + q + `,"at":"2026-11-19T12:00:00Z"}}]}` + "\n",
			wantRows: 3,
		},
		{
			name:     "status",
			args:     []string{"status"},
			body:     `{"version":"0.1","active":{"revision":1},"desired":{"revision":2,"error":` + q + `},"extensions":[{"id":"pluxy/codex","version":` + q + `,"state":"crashed","last_error":` + q + `,"generation":1,"current":true,"active_requests":0}]}` + "\n",
			wantRows: 4,
		},
		{
			name:     "ext available",
			args:     []string{"ext", "available"},
			body:     `{"registries":[{"name":` + q + `,"error":` + q + `,"packages":[{"id":"pluxy/codex","title":` + q + `,"kind":` + q + `,"tier":` + q + `,"releases":[{"version":` + q + `}]}]}]}` + "\n",
			wantRows: 3,
		},
		{
			name:     "theme list",
			args:     []string{"theme", "list"},
			body:     `{"current":` + q + `,"themes":[{"id":"my/t","name":` + q + `,"bytes":42}]}` + "\n",
			wantRows: 3,
		},
		{
			name:     "account quota",
			args:     []string{"account", "quota", "acc-1"},
			body:     `{"quota":{"plan":` + q + `,"limits":[{"id":"req","label":` + q + `,"unit":` + q + `,"used":1,"limit":10}]}}` + "\n",
			wantRows: 4,
		},
		{
			name:     "account methods",
			args:     []string{"account", "methods"},
			body:     `{"extensions":[{"extension":"pluxy/codex","methods":[{"method":` + q + `,"kind":"input","label":` + q + `,"inputs":[{"name":` + q + `}]}]}]}` + "\n",
			wantRows: 2,
		},
		{
			name:     "setup",
			args:     []string{"setup"},
			body:     `{"first_run":false,"found":{"core":{"listen":"127.0.0.1:8317"},"clients":[{"id":"pi","installed":true,"version":` + q + `,"state":"ok","config":` + q + `}],"sign_ins":[{"provider":"codex","from":"local","label":` + q + `}]},"picks":[{"id":"pluxy/codex","kind":"provider","title":` + q + `,"installed":false,"suggested":false,"because":` + q + `}]}` + "\n",
			wantRows: 13,
		},
		{
			name:     "setup apply",
			args:     []string{"setup", "apply", "--pick", "pluxy/codex"},
			body:     `{"results":[{"id":"pluxy/codex","status":"ok","package":{"version":` + q + `,"state":"running"}}]}` + "\n",
			wantRows: 2,
		},
		{
			name:     "import cpa",
			args:     []string{"import", "cpa", "/tmp/cpa.yaml"},
			body:     `{"brought":[{"what":"account","name":` + q + `,"as":"acc-1"}],"changed":[{"what":"setting","name":` + q + `,"from":` + q + `,"to":` + q + `,"why":` + q + `}],"not_brought":[{"what":"key","name":` + q + `,"why":` + q + `}],"needs":[{"pick":"pluxy/codex","why":` + q + `}]}` + "\n",
			wantRows: 16,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == mgmt+"/setup" && tc.name == "setup apply" {
					w.Write([]byte(`{"first_run":false}`))
					return
				}
				w.Write([]byte(tc.body))
			}))
			defer srv.Close()

			termOut, termErr, code := runWithTerminals(srv, true, false, nil, tc.args...)
			if code != 0 || termErr != "" {
				t.Fatalf("terminal: code=%d err=%q out=%q", code, termErr, termOut)
			}
			assertNoRawControls(t, tc.name+" terminal", termOut)
			if !strings.Contains(termOut, foreignCellEscaped) {
				t.Errorf("terminal output missing escaped cell %q:\n%q", foreignCellEscaped, termOut)
			}
			gotLines := strings.Split(strings.TrimSuffix(termOut, "\n"), "\n")
			if len(gotLines) != tc.wantRows {
				t.Errorf("terminal row count = %d, want %d (embedded newline added a row?)\n%s", len(gotLines), tc.wantRows, termOut)
			}

			pipeOut, pipeErr, code := runWithTerminals(srv, false, false, nil, tc.args...)
			if code != 0 || pipeErr != "" {
				t.Fatalf("piped: code=%d err=%q out=%q", code, pipeErr, pipeOut)
			}
			if !strings.Contains(pipeOut, "\x1b]0;title\x07\x1b[31m") || !strings.Contains(pipeOut, "\u009b") {
				t.Errorf("piped output should keep raw bytes unchanged:\n%q", pipeOut)
			}

			jsonArgs := append(append([]string{}, tc.args...), "--json")
			for _, term := range []bool{false, true} {
				jOut, jErr, code := runWithTerminals(srv, term, term, nil, jsonArgs...)
				if code != 0 || jErr != "" || jOut != tc.body {
					t.Errorf("--json (term=%v): code=%d err=%q\n got %q\nwant %q", term, code, jErr, jOut, tc.body)
				}
			}
		})
	}
}

func TestMultilineCommandsTerminalEscaping(t *testing.T) {
	t.Run("config show", func(t *testing.T) {
		rawCfg := "listen: 127.0.0.1:8317\n# " + foreignSample + "\r\n"
		body := `{"content":` + mustJSONString(t, rawCfg) + `}` + "\n"
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Write([]byte(body))
		}))
		defer srv.Close()

		wantTerm := "listen: 127.0.0.1:8317\n# " + foreignMultiEscaped + "\n"
		if out, errOut, code := runWithTerminals(srv, true, false, nil, "config", "show"); code != 0 || errOut != "" || out != wantTerm {
			t.Errorf("config show terminal: code=%d err=%q\n got %q\nwant %q", code, errOut, out, wantTerm)
		}
		if out, errOut, code := runWithTerminals(srv, false, false, nil, "config", "show"); code != 0 || errOut != "" || out != rawCfg {
			t.Errorf("config show piped: code=%d err=%q\n got %q\nwant %q", code, errOut, out, rawCfg)
		}
		for _, term := range []bool{false, true} {
			if out, errOut, code := runWithTerminals(srv, term, term, nil, "config", "show", "--json"); code != 0 || errOut != "" || out != body {
				t.Errorf("config show --json (term=%v): code=%d err=%q\n got %q\nwant %q", term, code, errOut, out, body)
			}
		}
	})

	t.Run("config show CRLF and lone CR", func(t *testing.T) {
		rawCfg := "a: 1\r\nb: 2\rc: 3\r\n\r\nd: 4\r"
		body := `{"content":` + mustJSONString(t, rawCfg) + `}` + "\n"
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Write([]byte(body))
		}))
		defer srv.Close()

		wantTerm := "a: 1\nb: 2\\x0dc: 3\n\nd: 4\\x0d\n"
		if out, errOut, code := runWithTerminals(srv, true, false, nil, "config", "show"); code != 0 || errOut != "" || out != wantTerm {
			t.Errorf("config show terminal: code=%d err=%q\n got %q\nwant %q", code, errOut, out, wantTerm)
		}
		if out, errOut, code := runWithTerminals(srv, false, false, nil, "config", "show"); code != 0 || errOut != "" || out != rawCfg+"\n" {
			t.Errorf("config show piped: code=%d err=%q\n got %q\nwant %q", code, errOut, out, rawCfg+"\n")
		}
		for _, term := range []bool{false, true} {
			if out, errOut, code := runWithTerminals(srv, term, term, nil, "config", "show", "--json"); code != 0 || errOut != "" || out != body {
				t.Errorf("config show --json (term=%v): code=%d err=%q\n got %q\nwant %q", term, code, errOut, out, body)
			}
		}
	})

	t.Run("theme show CRLF and lone CR", func(t *testing.T) {
		rawTheme := "{\r\n\t\"name\": \"a\rb\"\r\n}"
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Write([]byte(rawTheme))
		}))
		defer srv.Close()

		wantTerm := "{\n\t\"name\": \"a\\x0db\"\n}\n"
		if out, errOut, code := runWithTerminals(srv, true, false, nil, "theme", "show", "my/t"); code != 0 || errOut != "" || out != wantTerm {
			t.Errorf("theme show terminal: code=%d err=%q\n got %q\nwant %q", code, errOut, out, wantTerm)
		}
		if out, errOut, code := runWithTerminals(srv, false, false, nil, "theme", "show", "my/t"); code != 0 || errOut != "" || out != rawTheme+"\n" {
			t.Errorf("theme show piped: code=%d err=%q\n got %q\nwant %q", code, errOut, out, rawTheme+"\n")
		}
		for _, term := range []bool{false, true} {
			if out, errOut, code := runWithTerminals(srv, term, term, nil, "theme", "show", "my/t", "--json"); code != 0 || errOut != "" || out != rawTheme {
				t.Errorf("theme show --json (term=%v): code=%d err=%q\n got %q\nwant %q", term, code, errOut, out, rawTheme)
			}
		}
	})

	t.Run("theme show", func(t *testing.T) {
		rawTheme := "{\n\t\"name\": \"" + "x\x1b[31m\u009by" + "\"\n}"
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Write([]byte(rawTheme))
		}))
		defer srv.Close()

		wantTerm := "{\n\t\"name\": \"x\\x1b[31m\\u009by\"\n}\n"
		if out, errOut, code := runWithTerminals(srv, true, false, nil, "theme", "show", "my/t"); code != 0 || errOut != "" || out != wantTerm {
			t.Errorf("theme show terminal: code=%d err=%q\n got %q\nwant %q", code, errOut, out, wantTerm)
		}
		if out, errOut, code := runWithTerminals(srv, false, false, nil, "theme", "show", "my/t"); code != 0 || errOut != "" || out != rawTheme+"\n" {
			t.Errorf("theme show piped: code=%d err=%q\n got %q\nwant %q", code, errOut, out, rawTheme+"\n")
		}
		for _, term := range []bool{false, true} {
			if out, errOut, code := runWithTerminals(srv, term, term, nil, "theme", "show", "my/t", "--json"); code != 0 || errOut != "" || out != rawTheme {
				t.Errorf("theme show --json (term=%v): code=%d err=%q\n got %q\nwant %q", term, code, errOut, out, rawTheme)
			}
		}
	})
}

func TestAccountTestTerminalEscaping(t *testing.T) {
	q := mustJSONString(t, foreignSample)

	t.Run("ok served model on stdout", func(t *testing.T) {
		body := `{"result":{"ok":true,"model":"gpt-4o","served_model":` + q + `,"latency_ms":12,"reply":` + q + `}}` + "\n"
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Write([]byte(body))
		}))
		defer srv.Close()

		out, errOut, code := runWithTerminals(srv, true, false, nil, "account", "test", "acc-1")
		if code != 0 || errOut != "" {
			t.Fatalf("terminal: code=%d err=%q out=%q", code, errOut, out)
		}
		assertNoRawControls(t, "account test ok terminal", out)
		if !strings.HasPrefix(out, "ok: "+foreignCellEscaped+" answered in 12 ms: ") {
			t.Errorf("terminal stdout = %q, want escaped served model", out)
		}
		if lines := strings.Split(strings.TrimSuffix(out, "\n"), "\n"); len(lines) != 1 {
			t.Errorf("terminal stdout has %d lines, want 1: %q", len(lines), out)
		}

		pipeOut, pipeErr, code := runWithTerminals(srv, false, false, nil, "account", "test", "acc-1")
		if code != 0 || pipeErr != "" || !strings.HasPrefix(pipeOut, "ok: "+foreignSample+" answered in 12 ms: ") {
			t.Errorf("piped stdout = %q (code=%d err=%q), want raw served model", pipeOut, code, pipeErr)
		}

		for _, term := range []bool{false, true} {
			jOut, jErr, code := runWithTerminals(srv, term, term, nil, "account", "test", "acc-1", "--json")
			if code != 0 || jErr != "" || jOut != body {
				t.Errorf("--json (term=%v): code=%d err=%q got %q want %q", term, code, jErr, jOut, body)
			}
		}
	})

	t.Run("failed error on stderr respects stderr terminal independently", func(t *testing.T) {
		body := `{"result":{"ok":false,"error":{"code":"upstream","message":` + q + `}}}` + "\n"
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Write([]byte(body))
		}))
		defer srv.Close()

		_, errPipe, code := runWithTerminals(srv, true, false, nil, "account", "test", "acc-1")
		wantRaw := "pluxy: the test request failed: " + foreignSample + "\n"
		if code != 1 || errPipe != wantRaw {
			t.Errorf("stdout=tty stderr=pipe: code=%d\n got %q\nwant %q", code, errPipe, wantRaw)
		}

		_, errTerm, code := runWithTerminals(srv, false, true, nil, "account", "test", "acc-1")
		wantEsc := "pluxy: the test request failed: " + foreignMultiEscaped + "\n"
		if code != 1 || errTerm != wantEsc {
			t.Errorf("stdout=pipe stderr=tty: code=%d\n got %q\nwant %q", code, errTerm, wantEsc)
		}
		assertNoRawControls(t, "account test failed stderr terminal", errTerm)
	})
}

func TestPrintErrorStderrTerminalEscaping(t *testing.T) {
	q := mustJSONString(t, foreignSample)
	errBody := `{"error":{"code":"upstream_error","message":` + q + `}}` + "\n"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
		w.Write([]byte(errBody))
	}))
	defer srv.Close()

	_, errPipe, code := runWithTerminals(srv, true, false, nil, "status")
	wantRaw := "pluxy: " + foreignSample + " (upstream_error)\n"
	if code != 1 || errPipe != wantRaw {
		t.Errorf("stdout=tty stderr=pipe: code=%d\n got %q\nwant %q", code, errPipe, wantRaw)
	}

	_, errTerm, code := runWithTerminals(srv, false, true, nil, "status")
	wantEsc := "pluxy: " + foreignMultiEscaped + " (upstream_error)\n"
	if code != 1 || errTerm != wantEsc {
		t.Errorf("stdout=pipe stderr=tty: code=%d\n got %q\nwant %q", code, errTerm, wantEsc)
	}
	assertNoRawControls(t, "printError stderr terminal", errTerm)

	for _, term := range []bool{false, true} {
		out, errJSON, code := runWithTerminals(srv, term, term, nil, "status", "--json")
		if code != 1 || out != "" || errJSON != errBody {
			t.Errorf("--json (term=%v): code=%d out=%q\n got %q\nwant %q", term, code, out, errJSON, errBody)
		}
	}
}

func TestLoginPromptStderrTerminalEscaping(t *testing.T) {
	q := mustJSONString(t, foreignSample)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case mgmt + "/login-methods":
			w.Write([]byte(`{"extensions":[{"extension":"pluxy/ext","methods":[{"method":"device","kind":"device"}]}]}`))
		case mgmt + "/accounts":
			w.Write([]byte(`{"login":{"id":"l1","account":"acc-1","state":"pending","prompt":{"kind":"device","message":` + q + `,"user_code":` + q + `,"verification_uri":` + q + `}}}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	_, errTerm, code := runWithTerminals(srv, false, true, nil, "account", "add", "pluxy/ext", "--no-wait")
	if code != exitWaiting {
		t.Fatalf("stderr=tty: code=%d err=%q", code, errTerm)
	}
	assertNoRawControls(t, "loginPrompt stderr terminal", errTerm)
	if !strings.Contains(errTerm, foreignMultiEscaped+"\n") ||
		!strings.Contains(errTerm, "code: "+foreignCellEscaped+"\n") ||
		!strings.Contains(errTerm, "open: "+foreignCellEscaped+"\n") {
		t.Errorf("stderr=tty prompt not escaped as expected:\n%q", errTerm)
	}

	_, errPipe, code := runWithTerminals(srv, true, false, nil, "account", "add", "pluxy/ext", "--no-wait")
	if code != exitWaiting {
		t.Fatalf("stderr=pipe: code=%d err=%q", code, errPipe)
	}
	if !strings.Contains(errPipe, foreignSample+"\n") ||
		!strings.Contains(errPipe, "code: "+foreignSample+"\n") ||
		!strings.Contains(errPipe, "open: "+foreignSample+"\n") {
		t.Errorf("stderr=pipe prompt should stay raw:\n%q", errPipe)
	}
}
