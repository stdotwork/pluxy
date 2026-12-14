package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
)

type recordedCall struct{ method, path, client, body string }

func fakeConfigCore(t *testing.T, replies map[string]string) (*httptest.Server, func() []recordedCall) {
	t.Helper()
	var mu sync.Mutex
	var calls []recordedCall
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		calls = append(calls, recordedCall{r.Method, strings.TrimPrefix(r.URL.Path, mgmt), r.Header.Get("X-Pluxy-Client"), string(b)})
		mu.Unlock()
		reply, ok := replies[r.Method+" "+strings.TrimPrefix(r.URL.Path, mgmt)]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			w.Write([]byte(`{"error":{"code":"not_found","message":"no such config revision"}}`))
			return
		}
		w.Write([]byte(reply + "\n"))
	}))
	t.Cleanup(srv.Close)
	return srv, func() []recordedCall {
		mu.Lock()
		defer mu.Unlock()
		return append([]recordedCall(nil), calls...)
	}
}

func TestConfigHistoryAndRestore(t *testing.T) {
	srv, calls := fakeConfigCore(t, map[string]string{
		"GET /config/history": `{"entries":[` +
			`{"id":5,"kind":"appearance","at":"2026-12-13T10:40:00Z","by":"panel","why":"changed mode","hash":"h5","sections":["mode"],"current":true},` +
			`{"id":1000000012,"kind":"account","account":"work-max","at":"2026-12-13T10:30:00Z","by":"cli","why":"changed priority","hash":"h4","sections":["priority"],"current":true},` +
			`{"id":3,"kind":"config","at":"2026-12-13T10:20:00Z","by":"panel","why":"changed routing.strategy","hash":"h3","sections":["routing"],"current":true},` +
			`{"id":2,"at":"2026-12-13T10:10:00Z","by":"cli","why":"changed usage.keep_days","hash":"h2","current":false},` +
			`{"id":1,"at":"2026-12-13T10:00:00Z","by":"start","why":"start","hash":"h1","current":false}]}`,
		"GET /config/history/2":                   `{"id":2,"format":"json","content":"{\"listen\":\"x\"}","now":"{}"}`,
		"POST /config/history/2/restore":          `{"restored":2,"changed":true}`,
		"POST /config/history/3/restore":          `{"restored":3,"changed":false}`,
		"POST /config/history/1000000012/restore": `{"restored":1000000012,"kind":"account","account":"work-max","changed":true,"notes":["header Authorization held a secret that is not there now, so it stays out"]}`,
		"POST /config/history/5/restore":          `{"restored":5,"kind":"appearance","changed":false}`,
	})

	out, errOut, code := runLogs(srv, false, "config", "history")
	if code != 0 || errOut != "" {
		t.Fatalf("config history: %d %q %q", code, out, errOut)
	}
	for _, want := range []string{"3 *", "1000000012 *  account work-max", "panel", "routing", "pluxy command", "changed routing.strategy", "file read at start", "account work-max", "appearance", "config file"} {
		if !strings.Contains(out, want) {
			t.Errorf("config history output lacks %q:\n%s", want, out)
		}
	}
	if got := calls()[0].client; got != "cli" {
		t.Errorf("the call names its client %q, want cli", got)
	}

	out, _, code = runLogs(srv, false, "config", "history", "show", "2")
	if code != 0 || !strings.Contains(out, `{"listen":"x"}`) {
		t.Errorf("config history show 2: %d %q", code, out)
	}

	out, _, code = runLogs(srv, false, "config", "restore", "2")
	if code != 0 || !strings.Contains(out, "revision 2 is back") {
		t.Errorf("config restore 2: %d %q", code, out)
	}
	out, _, code = runLogs(srv, false, "config", "restore", "3")
	if code != 0 || !strings.Contains(out, "nothing changed") {
		t.Errorf("config restore of what runs now: %d %q", code, out)
	}
	out, _, code = runLogs(srv, false, "config", "restore", "1000000012")
	if code != 0 || !strings.Contains(out, "revision 1000000012 of account work-max is back") || !strings.Contains(out, "header Authorization held a secret") {
		t.Errorf("config restore of an account's settings: %d %q", code, out)
	}
	out, _, code = runLogs(srv, false, "config", "restore", "5")
	if code != 0 || !strings.Contains(out, "revision 5 is the appearance now; nothing changed") {
		t.Errorf("config restore of the appearance as it is: %d %q", code, out)
	}
	if _, _, code := runLogs(srv, false, "config", "restore", "9"); code != exitNotFound {
		t.Errorf("config restore of a revision not kept = exit %d, want %d", code, exitNotFound)
	}
	n := len(calls())
	for _, arg := range []string{"x", "-1", "../config"} {
		if _, errOut, code := runLogs(srv, false, "config", "restore", arg); code != exitUsage || errOut == "" {
			t.Errorf("config restore %q: %d %q, want exit 2 and a reason", arg, code, errOut)
		}
	}
	if len(calls()) != n {
		t.Errorf("a bad revision number was sent to core")
	}
}

func TestConfigValidate(t *testing.T) {
	srv, calls := fakeConfigCore(t, map[string]string{"POST /config/validate": `{"valid":false,"error":"routing: wrong type"}`})
	file := t.TempDir() + "/config.json"
	if err := os.WriteFile(file, []byte(`{"listen":"x"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	out, errOut, code := runLogs(srv, false, "config", "validate", file)
	if code != 1 || !strings.Contains(errOut, "config is not valid: routing: wrong type") || out != "" {
		t.Fatalf("an invalid file: %d %q %q, want exit 1 and the mistake", code, out, errOut)
	}
	var sent struct{ Content string }
	if err := json.Unmarshal([]byte(calls()[0].body), &sent); err != nil || sent.Content != `{"listen":"x"}` {
		t.Errorf("sent %q, %v", calls()[0].body, err)
	}

	valid, _ := fakeConfigCore(t, map[string]string{"POST /config/validate": `{"valid":true,"notices":["listen waits for a restart"]}`})
	out, _, code = runLogs(valid, false, "config", "validate", file)
	if code != 0 || !strings.Contains(out, "valid") || !strings.Contains(out, "listen waits for a restart") {
		t.Errorf("a valid file: %d %q", code, out)
	}
	if _, _, code := runLogs(valid, false, "config", "validate", file+".missing"); code != exitUsage {
		t.Errorf("a file that is not there: exit %d, want %d", code, exitUsage)
	}
}

func TestConfigApply(t *testing.T) {
	var gotIfMatch, gotBody string
	status := http.StatusOK
	reply := `{"format":"json","hash":"sha256:def456","content":"{\"listen\":\"127.0.0.1:7589\"}"}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPut || r.URL.Path != mgmt+"/config" {
			t.Errorf("unexpected call: %s %s", r.Method, r.URL.Path)
		}
		b, _ := io.ReadAll(r.Body)
		gotIfMatch, gotBody = r.Header.Get("If-Match"), string(b)
		w.WriteHeader(status)
		w.Write([]byte(reply + "\n"))
	}))
	t.Cleanup(srv.Close)

	file := t.TempDir() + "/config.json"
	if err := os.WriteFile(file, []byte(`{"listen":"127.0.0.1:7589"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	out, errOut, code := runWithTerminals(srv, false, false, nil, "config", "apply", file, "--if-match", "sha256:abc")
	if code != exitOK || errOut != "" {
		t.Fatalf("config apply: exit %d, out %q, err %q", code, out, errOut)
	}
	if gotIfMatch != `"sha256:abc"` {
		t.Errorf("If-Match = %q, want %q", gotIfMatch, `"sha256:abc"`)
	}
	var sent struct{ Content string }
	if err := json.Unmarshal([]byte(gotBody), &sent); err != nil || sent.Content != `{"listen":"127.0.0.1:7589"}` {
		t.Errorf("sent body = %q, %v", gotBody, err)
	}
	mustContain(t, "config apply", out, "config applied (sha256:def456)")

	out, errOut, code = runWithTerminals(srv, false, false, strings.NewReader(`{"listen":"127.0.0.1:9999"}`), "config", "apply", "-", "--json")
	if code != exitOK || errOut != "" || !strings.Contains(out, `"hash":"sha256:def456"`) {
		t.Fatalf("config apply -: exit %d, out %q, err %q", code, out, errOut)
	}
	if err := json.Unmarshal([]byte(gotBody), &sent); err != nil || sent.Content != `{"listen":"127.0.0.1:9999"}` {
		t.Errorf("stdin body = %q, %v", gotBody, err)
	}

	if _, _, code := runWithTerminals(srv, false, false, nil, "config", "apply", file+".missing"); code != exitUsage {
		t.Errorf("missing file = exit %d, want %d", code, exitUsage)
	}

	status = http.StatusPreconditionFailed
	reply = apiError("conflict", "the config file changed since it was read")
	if _, errOut, code := runWithTerminals(srv, false, false, nil, "config", "apply", file, "--if-match", "sha256:old"); code != exitChange || !strings.Contains(errOut, "changed since it was read") {
		t.Errorf("stale If-Match: exit %d, err %q, want exit %d", code, errOut, exitChange)
	}
}

func TestAppearanceSet(t *testing.T) {
	srv, calls := fakeConfigCore(t, map[string]string{
		"GET /appearance":   `{"theme":"pluxy/paper","mode":"dark","plans":"","density":"","layout":{"list":"cards"},"saved":true}`,
		"PATCH /appearance": `{"theme":"pluxy/paper","mode":"dark","plans":"metal","density":"","layout":{"list":"cards"},"saved":true}`,
	})
	out, _, code := runLogs(srv, false, "appearance")
	if code != 0 || !strings.Contains(out, "pluxy/paper") || !strings.Contains(out, "layout.list") || !strings.Contains(out, "cards") {
		t.Errorf("appearance: %d %q", code, out)
	}

	if _, _, code := runLogs(srv, false, "appearance", "set", "mode=dark", "plans=metal", "layout.list=cards", "layout.nav=null", "theme=pluxy/paper"); code != 0 {
		t.Fatalf("appearance set: %d", code)
	}
	last := calls()[len(calls())-1]
	if last.method != http.MethodPatch || last.body != `{"layout":{"list":"cards","nav":""},"mode":"dark","plans":"metal","theme":"pluxy/paper"}` {
		t.Errorf("sent %s %s", last.method, last.body)
	}

	n := len(calls())
	for _, args := range [][]string{
		{"appearance", "set"},
		{"appearance", "set", "mode"},
		{"appearance", "set", "colour=red"},
	} {
		if out, errOut, code := runLogs(srv, false, args...); code != exitUsage || out != "" || errOut == "" {
			t.Errorf("%q: %d %q %q, want exit 2 and a reason", args, code, out, errOut)
		}
	}
	if len(calls()) != n {
		t.Errorf("a bad pair was sent to core")
	}
}
