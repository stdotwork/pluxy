package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/stdotwork/pluxy/next/internal/extconfig"
	"github.com/stdotwork/pluxy/next/management"
)

const testSettingsSchema = `{"type":"object","properties":{
	"api_key":{"type":"string","title":"API key","description":"Sent to the upstream.","writeOnly":true},
	"region":{"type":"string","title":"Region","enum":["eu","us"],"default":"us"},
	"timeout":{"type":"integer","title":"Timeout","description":"Seconds.","minimum":1,"maximum":600},
	"ratio":{"type":"number","title":"Ratio"},
	"verbose":{"type":"boolean","title":"Verbose","default":false},
	"note":{"type":"string"}
},"required":["region"]}`

type fakeSettingsCore struct {
	mu      sync.Mutex
	schema  *extconfig.Schema
	stored  extconfig.Stored
	paths   []string
	patches []string
	echoKey bool
}

func newFakeSettingsCore(t *testing.T) *fakeSettingsCore {
	t.Helper()
	s, err := extconfig.Parse(json.RawMessage(testSettingsSchema))
	if err != nil {
		t.Fatal(err)
	}
	return &fakeSettingsCore{schema: s, stored: extconfig.Stored{Values: extconfig.Values{"region": json.RawMessage(`"eu"`)}}}
}

func (f *fakeSettingsCore) reply() []byte {
	view := f.schema.View(f.stored)
	if f.echoKey {
		view.Values["api_key"] = f.stored.Values["api_key"]
	}
	b, _ := json.Marshal(map[string]any{"schema": json.RawMessage(f.schema.Raw()), "values": view.Values, "set": view.Set})
	return b
}

func (f *fakeSettingsCore) serve(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.paths = append(f.paths, r.Method+" "+r.URL.EscapedPath())
		if r.URL.EscapedPath() != management.Prefix+"/extensions/pluxy/claude/config" {
			w.WriteHeader(http.StatusNotFound)
			io.WriteString(w, `{"error":{"code":"not_found","message":"the extension does not run or has no settings"}}`)
			return
		}
		switch r.Method {
		case http.MethodGet:
			w.Write(f.reply())
		case http.MethodPatch:
			body, _ := io.ReadAll(r.Body)
			f.patches = append(f.patches, string(body))
			var req struct {
				Values extconfig.Values `json:"values"`
			}
			json.Unmarshal(body, &req)
			next, err := f.schema.Merge(f.stored, req.Values)
			if err != nil {
				w.WriteHeader(http.StatusUnprocessableEntity)
				json.NewEncoder(w).Encode(map[string]any{"error": map[string]string{"code": "invalid_config", "message": err.Error()}})
				return
			}
			f.stored = next
			w.Write(f.reply())
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func runSettingsCLI(srv *httptest.Server, stdin string, tty bool, args ...string) (string, string, int) {
	env := func(k string) string {
		return map[string]string{"PLUXY_URL": srv.URL, "PLUXY_MANAGEMENT_KEY": "mgmt-secret"}[k]
	}
	var out, errOut bytes.Buffer
	code := runCLIWithInput(args, strings.NewReader(stdin), &out, &errOut, env, tty)
	return out.String(), errOut.String(), code
}

func rowsOf(out string) map[string][]string {
	rows := map[string][]string{}
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		if f := strings.Fields(line); len(f) > 0 {
			rows[f[0]] = f
		}
	}
	return rows
}

func TestExtSettingsListsEachSetting(t *testing.T) {
	core := newFakeSettingsCore(t)
	core.stored.Values["api_key"] = json.RawMessage(`"sk-stored-secret"`)
	core.stored.Values["timeout"] = json.RawMessage(`30`)
	core.echoKey = true
	srv := core.serve(t)

	out, errOut, code := runSettingsCLI(srv, "", false, "ext", "settings", "pluxy/claude")
	if code != 0 || errOut != "" {
		t.Fatalf("ext settings: %d %q %q", code, out, errOut)
	}
	rows := rowsOf(out)
	for name, want := range map[string][]string{
		"api_key": {"api_key", "string", "(set)", "API", "key:", "Sent", "to", "the", "upstream."},
		"region":  {"region", "string", "eu", "Region", "(required)"},
		"timeout": {"timeout", "integer", "30", "Timeout:", "Seconds."},
		"ratio":   {"ratio", "number", "-", "Ratio"},
		"verbose": {"verbose", "boolean", "false", "Verbose"},
		"note":    {"note", "string", "-", "-"},
	} {
		if !reflect.DeepEqual(rows[name], want) {
			t.Errorf("row %s = %q, want %q", name, rows[name], want)
		}
	}
	if strings.Contains(out, "sk-stored-secret") || strings.Contains(errOut, "sk-stored-secret") {
		t.Errorf("a write-only value was printed: %q", out)
	}
	if want := []string{"GET " + management.Prefix + "/extensions/pluxy/claude/config"}; !reflect.DeepEqual(core.paths, want) {
		t.Errorf("calls %q, want %q", core.paths, want)
	}

	core.stored.Values = extconfig.Values{}
	if out, _, _ := runSettingsCLI(srv, "", false, "ext", "settings", "pluxy/claude"); !strings.Contains(out, "(not set)") || strings.Contains(out, "(set)") {
		t.Errorf("an unset write-only setting is not shown as (not set): %q", out)
	}

	out, errOut, code = runSettingsCLI(srv, "", false, "ext", "settings", "pluxy/claude", "--json")
	if code != 0 || errOut != "" || out != string(core.reply())+"\n" && out != string(core.reply()) {
		t.Errorf("ext settings --json: %d %q %q, want the reply's body", code, out, errOut)
	}
}

func TestExtSettingsChangesValuesByTheirType(t *testing.T) {
	core := newFakeSettingsCore(t)
	srv := core.serve(t)

	out, errOut, code := runSettingsCLI(srv, "", false, "ext", "settings", "pluxy/claude", "region=us", "timeout=45", "ratio=0.25", "verbose=true", "note=5", "note=")
	if code != exitUsage || out != "" || errOut == "" || len(core.patches) != 0 {
		t.Fatalf("a name given twice: %d %q %q, patches %q, want exit 2 and nothing sent", code, out, errOut, core.patches)
	}

	out, errOut, code = runSettingsCLI(srv, "", false, "ext", "settings", "pluxy/claude", "region=us", "timeout=45", "ratio=0.25", "verbose=true", "note=5")
	if code != 0 || errOut != "" {
		t.Fatalf("ext settings with values: %d %q %q", code, out, errOut)
	}
	want := `{"values":{"note":"5","ratio":0.25,"region":"us","timeout":45,"verbose":true}}`
	if len(core.patches) != 1 || strings.TrimSpace(core.patches[0]) != want {
		t.Errorf("PATCH bodies %q, want %s", core.patches, want)
	}
	if rows := rowsOf(out); rows["timeout"][2] != "45" || rows["verbose"][2] != "true" || rows["note"][2] != "5" || rows["region"][2] != "us" {
		t.Errorf("the settings after the change: %q", out)
	}
	if want := []string{"GET", "PATCH"}; len(core.paths) != 2 || !strings.HasPrefix(core.paths[0], want[0]) || !strings.HasPrefix(core.paths[1], want[1]) {
		t.Errorf("calls %q, want a GET then a PATCH", core.paths)
	}

	core.patches = nil
	if _, errOut, code := runSettingsCLI(srv, "", false, "ext", "settings", "pluxy/claude", "note=", "timeout="); code != 0 || errOut != "" {
		t.Fatalf("clearing: %d %q", code, errOut)
	}
	if want := `{"values":{"note":null,"timeout":null}}`; strings.TrimSpace(core.patches[0]) != want {
		t.Errorf("PATCH body %s, want %s", core.patches[0], want)
	}
	if _, ok := core.stored.Values["timeout"]; ok {
		t.Errorf("timeout is still stored: %s", core.stored.Values["timeout"])
	}

	out, _, code = runSettingsCLI(srv, "", false, "ext", "settings", "pluxy/claude", "verbose=false", "--json")
	if code != 0 || !strings.Contains(out, `"verbose":false`) {
		t.Errorf("--json after a change: %d %q, want the reply's body", code, out)
	}
}

func TestExtSettingsRefusals(t *testing.T) {
	core := newFakeSettingsCore(t)
	srv := core.serve(t)
	for _, c := range []struct {
		args    []string
		code    int
		message string
	}{
		{[]string{"nope=1"}, exitChange, "nope is not a setting of this extension"},
		{[]string{"timeout=abc"}, exitChange, "timeout must be a number"},
		{[]string{"timeout=1.5"}, exitChange, "timeout must be a whole number"},
		{[]string{"timeout=9999"}, exitChange, "timeout must be at most 600"},
		{[]string{"verbose=yes"}, exitChange, "verbose must be true or false"},
		{[]string{"region=asia"}, exitChange, "region must be one of eu, us"},
		{[]string{"note"}, exitUsage, "is not name=value"},
		{[]string{"=1"}, exitUsage, "is not name=value"},
	} {
		core.mu.Lock()
		before := reflect.DeepEqual(core.stored, extconfig.Stored{Values: extconfig.Values{"region": json.RawMessage(`"eu"`)}})
		core.mu.Unlock()
		out, errOut, code := runSettingsCLI(srv, "", false, append([]string{"ext", "settings", "pluxy/claude"}, c.args...)...)
		if code != c.code || out != "" || !strings.Contains(errOut, c.message) {
			t.Errorf("%q: %d %q %q, want exit %d and %q", c.args, code, out, errOut, c.code, c.message)
		}
		if !before || !reflect.DeepEqual(core.stored.Values, extconfig.Values{"region": json.RawMessage(`"eu"`)}) {
			t.Errorf("%q changed the stored values to %v", c.args, core.stored.Values)
		}
	}

	if _, errOut, code := runSettingsCLI(srv, "", false, "ext", "settings", "pluxy/other"); code != exitNotFound || !strings.Contains(errOut, "does not run") {
		t.Errorf("a package with no settings: %d %q, want exit 5", code, errOut)
	}
}

type terminalInput struct {
	io.Reader
	term *os.File
}

func (t terminalInput) Terminal() *os.File { return t.term }

func TestExtSettingsHidesWhatYouTypeForAWriteOnlySetting(t *testing.T) {
	core := newFakeSettingsCore(t)
	srv := core.serve(t)
	term, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { term.Close() })
	var hidden, restored int
	old := setNoEcho
	setNoEcho = func(f *os.File) (func() error, error) {
		if f != term {
			t.Errorf("echo switched off on %v, want the terminal", f)
		}
		hidden++
		return func() error { restored++; return nil }, nil
	}
	t.Cleanup(func() { setNoEcho = old })
	env := func(k string) string {
		return map[string]string{"PLUXY_URL": srv.URL, "PLUXY_MANAGEMENT_KEY": "mgmt-secret"}[k]
	}
	run := func(stdin string, args ...string) int {
		var out, errOut bytes.Buffer
		return runCLIWithInput(append([]string{"ext", "settings", "pluxy/claude"}, args...), terminalInput{strings.NewReader(stdin), term}, &out, &errOut, env, true)
	}

	if code := run("sk-typed\n", "api_key=-"); code != 0 || hidden != 1 || restored != 1 {
		t.Errorf("a write-only setting: exit %d, echo hidden %d times and restored %d, want 0, 1 and 1", code, hidden, restored)
	}
	hidden, restored = 0, 0
	if code := run("12\n", "timeout=-"); code != 0 || hidden != 0 || restored != 0 {
		t.Errorf("an ordinary setting: exit %d, echo hidden %d times, want 0 and 0", code, hidden)
	}
	if code := run("", "api_key=-"); code != exitUsage || hidden != restored {
		t.Errorf("no line: exit %d, echo hidden %d times and restored %d, want exit 2 and every hide undone", code, hidden, restored)
	}
}

func TestExtSettingsNeedsAPublisherAndName(t *testing.T) {
	srv := newFakeSettingsCore(t).serve(t)
	for _, id := range []string{"claude", "/claude", "pluxy/", "a/b/c"} {
		if out, errOut, code := runSettingsCLI(srv, "", false, "ext", "settings", id); code != exitUsage || out != "" || !strings.Contains(errOut, "publisher/name") {
			t.Errorf("%q: %d %q %q, want exit 2", id, code, out, errOut)
		}
	}
}

func TestExtSettingsReadsAValueFromStandardInput(t *testing.T) {
	const secret = "sk-from-stdin-0123456789"
	core := newFakeSettingsCore(t)
	core.echoKey = true
	srv := core.serve(t)

	out, errOut, code := runSettingsCLI(srv, secret+"\n", false, "ext", "settings", "pluxy/claude", "api_key=-", "timeout=7")
	if code != 0 {
		t.Fatalf("api_key=-: %d %q %q", code, out, errOut)
	}
	if want := `{"values":{"api_key":"` + secret + `","timeout":7}}`; len(core.patches) != 1 || strings.TrimSpace(core.patches[0]) != want {
		t.Errorf("PATCH bodies %q, want %s", core.patches, want)
	}
	if strings.Contains(out, secret) || strings.Contains(errOut, secret) {
		t.Errorf("the write-only value was printed: stdout %q stderr %q", out, errOut)
	}
	if got := rowsOf(out)["api_key"]; len(got) < 3 || got[2] != "(set)" {
		t.Errorf("api_key row %q, want it shown as (set)", got)
	}

	core.patches = nil
	core.echoKey = false
	out, errOut, code = runSettingsCLI(srv, secret+"2\n", false, "ext", "settings", "pluxy/claude", "api_key=-", "--json")
	if code != 0 || strings.Contains(out, secret) || strings.Contains(errOut, secret) || !strings.Contains(out, `"set":["api_key"]`) {
		t.Errorf("--json: %d %q %q, want the reply without the value", code, out, errOut)
	}

	core.patches = nil
	out, errOut, code = runSettingsCLI(srv, secret+"3\r\n", true, "ext", "settings", "pluxy/claude", "api_key=-")
	if code != 0 || !strings.Contains(errOut, "api_key: ") || strings.Contains(out+errOut, secret) {
		t.Errorf("on a terminal: %d %q %q, want a prompt on standard error and no value anywhere", code, out, errOut)
	}
	if want := `{"values":{"api_key":"` + secret + `3"}}`; len(core.patches) != 1 || strings.TrimSpace(core.patches[0]) != want {
		t.Errorf("PATCH bodies %q, want %s", core.patches, want)
	}

	core.patches = nil
	if _, errOut, code := runSettingsCLI(srv, "7\n", false, "ext", "settings", "pluxy/claude", "timeout=-"); code != 0 || errOut != "" || len(core.patches) != 1 || !strings.Contains(core.patches[0], `"timeout":7`) {
		t.Errorf("a number from standard input: %d %q %q", code, errOut, core.patches)
	}

	core.patches = nil
	for _, c := range []struct{ stdin, message string }{
		{"", "which had none"},
		{"\n", "was empty"},
		{strings.Repeat("x", 2*maxInputValue) + "\n", "longer than"},
	} {
		out, errOut, code := runSettingsCLI(srv, c.stdin, false, "ext", "settings", "pluxy/claude", "api_key=-")
		if code != exitUsage || out != "" || !strings.Contains(errOut, c.message) || len(core.patches) != 0 {
			t.Errorf("stdin %.10q: %d %q %q, want exit 2 with %q and nothing sent", c.stdin, code, out, errOut, c.message)
		}
	}
	if _, errOut, code := runSettingsCLI(srv, "x\n", true, "ext", "settings", "pluxy/claude", "api_key=-", "--json"); code != exitUsage || !strings.Contains(errOut, "nothing is asked on a terminal") {
		t.Errorf("--json on a terminal: %d %q, want exit 2", code, errOut)
	}
}

func TestExtSettingsRefusesAWriteOnlyValueItCannotHide(t *testing.T) {
	core := newFakeSettingsCore(t)
	srv := core.serve(t)
	term, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { term.Close() })
	old := setNoEcho
	setNoEcho = func(*os.File) (func() error, error) { return nil, errors.New("no termios here") }
	t.Cleanup(func() { setNoEcho = old })
	env := func(k string) string {
		return map[string]string{"PLUXY_URL": srv.URL, "PLUXY_MANAGEMENT_KEY": "mgmt-secret"}[k]
	}
	in := &countingReader{r: strings.NewReader("sk-typed-value\n")}
	var out, errOut bytes.Buffer
	code := runCLIWithInput([]string{"ext", "settings", "pluxy/claude", "api_key=-"}, terminalInput{in, term}, &out, &errOut, env, true)
	if code != exitUsage {
		t.Fatalf("exit %d, want %d: %s", code, exitUsage, errOut.String())
	}
	for _, want := range []string{"could not hide what you type (no termios here)", "will not read api_key from the terminal", "standard input from a pipe or a file"} {
		if !strings.Contains(errOut.String(), want) {
			t.Errorf("stderr %q does not say %q", errOut.String(), want)
		}
	}
	if n := in.n.Load(); n != 0 {
		t.Errorf("%d bytes were read from standard input after echo could not be hidden", n)
	}
	core.mu.Lock()
	defer core.mu.Unlock()
	if len(core.patches) != 0 {
		t.Errorf("core was sent %v", core.patches)
	}
}

func TestExtSettingsSaysWhenEchoMayStayOff(t *testing.T) {
	core := newFakeSettingsCore(t)
	srv := core.serve(t)
	term, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { term.Close() })
	old := setNoEcho
	setNoEcho = func(*os.File) (func() error, error) {
		return func() error { return errors.New("tcsetattr failed") }, nil
	}
	t.Cleanup(func() { setNoEcho = old })
	env := func(k string) string {
		return map[string]string{"PLUXY_URL": srv.URL, "PLUXY_MANAGEMENT_KEY": "mgmt-secret"}[k]
	}
	var out, errOut bytes.Buffer
	code := runCLIWithInput([]string{"ext", "settings", "pluxy/claude", "api_key=-"}, terminalInput{strings.NewReader("sk-typed-value\n"), term}, &out, &errOut, env, true)
	if code != 0 {
		t.Fatalf("exit %d, want 0 (the value was saved): %s", code, errOut.String())
	}
	if want := "echo may still be off on this terminal (tcsetattr failed)"; !strings.Contains(errOut.String(), want) {
		t.Errorf("stderr %q does not say %q", errOut.String(), want)
	}
}
