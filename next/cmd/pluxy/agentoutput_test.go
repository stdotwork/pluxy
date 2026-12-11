package main

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/internal/server"
)

func decodeOneObject(t *testing.T, what, out string) map[string]any {
	t.Helper()
	var m map[string]any
	dec := json.NewDecoder(strings.NewReader(out))
	if err := dec.Decode(&m); err != nil {
		t.Fatalf("%s: standard output is not a JSON object: %v\n%q", what, err, out)
	}
	if dec.More() || strings.Count(strings.TrimSpace(out), "\n") != 0 {
		t.Fatalf("%s: standard output is more than one line: %q", what, out)
	}
	return m
}

func TestInitJSONPrintsTheFactsAndNoKey(t *testing.T) {
	for _, terminal := range []bool{false, true} {
		path := filepath.Join(t.TempDir(), "config.json")
		old := stdoutIsTerminal
		stdoutIsTerminal = func(io.Writer) bool { return terminal }
		var out, errOut bytes.Buffer
		code := initConfig([]string{"-port", "0", "-config", path, "--json"}, &out, &errOut, noEnv)
		stdoutIsTerminal = old
		if code != exitOK || errOut.Len() != 0 {
			t.Fatalf("init --json (terminal %v): %d, standard error %q", terminal, code, errOut.String())
		}
		got := decodeOneObject(t, "init --json", out.String())
		cfg, err := server.LoadConfig(path)
		if err != nil {
			t.Fatal(err)
		}
		if got["config"] != path || got["listen"] != cfg.Listen || got["home"] != false {
			t.Errorf("init --json = %v, want config %q, listen %q, home false", got, path, cfg.Listen)
		}
		if cmd, _ := got["management_key_command"].(string); !strings.HasPrefix(cmd, "pluxy key rotate-management --show-key --config ") {
			t.Errorf("init --json management_key_command = %q", cmd)
		}
		if strings.Contains(out.String(), cfg.ManagementKey) || strings.Contains(out.String(), "bcrypt") || strings.Contains(strings.ToLower(out.String()), "management key (") {
			t.Errorf("init --json holds a management key or its hash: %q", out.String())
		}
	}
}

func TestInitJSONSaysWhenTheConfigIsPluxysHome(t *testing.T) {
	h := newTestHome(t)
	emptyFolder(t)
	var out, errOut bytes.Buffer
	if code := initConfig([]string{"-port", "0", "-json"}, &out, &errOut, h.getenv); code != exitOK || errOut.Len() != 0 {
		t.Fatalf("init -json: %d %q", code, errOut.String())
	}
	got := decodeOneObject(t, "init -json", out.String())
	if got["config"] != h.homeCfg || got["home"] != true {
		t.Errorf("init -json = %v, want config %q and home true", got, h.homeCfg)
	}
	if _, ok := got["app_config"]; ok {
		t.Errorf("init -json names an app config that does not exist: %v", got)
	}

	app := newTestHome(t)
	emptyFolder(t)
	writeConfig(t, app.appCfg, 18414, "fake-app-core-key")
	out.Reset()
	errOut.Reset()
	if code := initConfig([]string{"-port", "0", "--json"}, &out, &errOut, app.getenv); code != exitOK || errOut.Len() != 0 {
		t.Fatalf("init --json beside the app's core: %d %q", code, errOut.String())
	}
	if got := decodeOneObject(t, "init --json beside the app", out.String()); got["app_config"] != app.appCfg {
		t.Errorf("init --json = %v, want app_config %q", got, app.appCfg)
	}
}

func TestInitJSONErrorsAreJSONOnStandardError(t *testing.T) {
	existing := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(existing, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name string
		args []string
		code int
		want string
		kind string
	}{
		{"existing file", []string{"--json", "-config", existing}, exitChange, existing + " already exists", "conflict"},
		{"unknown flag", []string{"--json", "-bogus"}, exitUsage, "flag provided but not defined: -bogus", "invalid_request"},
		{"port out of range", []string{"--json", "-port", "70000"}, exitUsage, "-port must be between 0 and 65535", "invalid_request"},
		{"extra argument", []string{"--json", "extra"}, exitUsage, "usage: pluxy init", "invalid_request"},
	} {
		var out, errOut bytes.Buffer
		code := initConfig(c.args, &out, &errOut, noEnv)
		if code != c.code || out.Len() != 0 {
			t.Errorf("%s: exit %d, standard output %q, want exit %d and none", c.name, code, out.String(), c.code)
		}
		var body struct {
			Error struct{ Code, Message string }
		}
		if err := json.Unmarshal(errOut.Bytes(), &body); err != nil || body.Error.Code != c.kind || !strings.Contains(body.Error.Message, c.want) {
			t.Errorf("%s: standard error %q, want an error object with code %q holding %q", c.name, errOut.String(), c.kind, c.want)
		}
	}
	var out, errOut bytes.Buffer
	if code := initConfig([]string{"-config", existing}, &out, &errOut, noEnv); code != exitChange || !strings.HasPrefix(errOut.String(), "pluxy: ") {
		t.Errorf("init without --json: %d %q, want the plain text error", code, errOut.String())
	}
}

func TestExtNewJSONPrintsFolderAndID(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "Dusk Themes")
	var out, errOut bytes.Buffer
	code := runCLI([]string{"ext", "new", dir, "--kind", "theme", "--id", "acme/dusk", "--json"}, &out, &errOut, noEnv)
	if code != exitOK || errOut.Len() != 0 {
		t.Fatalf("ext new --json: %d, standard error %q", code, errOut.String())
	}
	got := decodeOneObject(t, "ext new --json", out.String())
	if got["id"] != "acme/dusk" || got["kind"] != "theme" || got["folder"] != dir {
		t.Errorf("ext new --json = %v, want id acme/dusk, kind theme, folder %q", got, dir)
	}
	next, _ := got["next"].([]any)
	if len(next) < 2 || !strings.HasPrefix(next[0].(string), "pluxy ext dev ") || !strings.Contains(next[1].(string), "pluxy theme set acme/dusk") {
		t.Errorf("ext new --json next = %v", got["next"])
	}
	if _, err := os.Stat(filepath.Join(dir, "pluxy-extension.json")); err != nil {
		t.Errorf("ext new --json wrote no package: %v", err)
	}

	out.Reset()
	errOut.Reset()
	code = runCLI([]string{"ext", "new", dir, "--kind", "theme", "--json"}, &out, &errOut, noEnv)
	var body struct {
		Error struct{ Code, Message string }
	}
	if code != exitUsage || out.Len() != 0 || json.Unmarshal(errOut.Bytes(), &body) != nil || body.Error.Code != "invalid_request" || !strings.Contains(body.Error.Message, "is not empty") {
		t.Errorf("ext new --json into a folder that is not empty: exit %d, out %q, err %q", code, out.String(), errOut.String())
	}

	out.Reset()
	errOut.Reset()
	other := filepath.Join(t.TempDir(), "plain")
	if code := runCLI([]string{"ext", "new", other, "--kind", "theme"}, &out, &errOut, noEnv); code != exitOK || !strings.HasPrefix(out.String(), "Wrote the theme package local/plain into ") {
		t.Errorf("ext new without --json: %d %q", code, out.String())
	}
}

func TestAccountMethodsShowsEachInputsLabel(t *testing.T) {
	f := newFakeAccountCore(t)
	out, errOut, code := f.run("account", "methods")
	if code != 0 || errOut != "" {
		t.Fatalf("account methods: %d %q", code, errOut)
	}
	mustContain(t, "account methods", out,
		"inputs of test/ext triple, in the order a value is read from standard input:",
		"inputs of test/ext api_key, in the order a value is read from standard input:")
	for _, line := range []string{`(?m)^  one +First$`, `(?m)^  two \(optional\) +Second$`, `(?m)^  three +Third$`, `(?m)^  api_key \(secret\) +API key$`} {
		if !regexp.MustCompile(line).MatchString(out) {
			t.Errorf("account methods has no line matching %s:\n%s", line, out)
		}
	}
	if strings.Contains(out, "inputs of test/ext browser,") {
		t.Errorf("account methods lists a block for a method with no inputs: %q", out)
	}

	jsonOut, errOut, code := f.run("account", "methods", "--json")
	if code != 0 || errOut != "" || strings.Contains(jsonOut, "inputs of") || json.Valid([]byte(jsonOut)) == false {
		t.Errorf("account methods --json: %d %q %q, want the API's reply unchanged", code, jsonOut, errOut)
	}
}

func TestFlagHelpNamesWhatEachValueIs(t *testing.T) {
	help := func(args ...string) string {
		var out, errOut bytes.Buffer
		if code := runCLI(append(args, "-h"), &out, &errOut, noEnv); code != exitOK {
			t.Fatalf("pluxy %v -h: %d %q", args, code, errOut.String())
		}
		return out.String()
	}
	for _, c := range []struct {
		args []string
		want []string
	}{
		{[]string{"ext", "install"}, []string{"-sha256 digest", "-version release"}},
		{[]string{"ext", "try"}, []string{"-sha256 digest", "-version release"}},
		{[]string{"account", "add"}, []string{"-input name=value", "-method method", "one line each", "never taken from here"}},
		{[]string{"account", "login"}, []string{"-input name=value", "-method method", "one line each", "never taken from here"}},
		{[]string{"events"}, []string{"-type type"}},
		{[]string{"logs"}, []string{"-after unix-seconds"}},
		{[]string{"usage", "events"}, []string{"-failed true|false", "-after seq", "-before seq"}},
		{[]string{"status"}, []string{`errors go to standard error as {"error":{"code","message"}}`}},
	} {
		got := help(c.args...)
		for _, w := range c.want {
			if !strings.Contains(got, w) {
				t.Errorf("pluxy %s -h does not say %q:\n%s", strings.Join(c.args, " "), w, got)
			}
		}
		for _, bad := range []string{" value\n", " value ", " string\n"} {
			if strings.Contains(got, "-sha256"+bad) || strings.Contains(got, "-input"+bad) || strings.Contains(got, "-failed"+bad) {
				t.Errorf("pluxy %s -h still names a value by its Go type:\n%s", strings.Join(c.args, " "), got)
			}
		}
	}
	var out bytes.Buffer
	if code := initConfig([]string{"-h"}, &out, io.Discard, noEnv); code != exitOK || !strings.Contains(out.String(), "-json") {
		t.Errorf("init -h does not list -json: %q", out.String())
	}
}
