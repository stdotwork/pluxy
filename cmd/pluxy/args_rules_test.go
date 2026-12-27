package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/internal/buildinfo"
	"github.com/stdotwork/pluxy/internal/core"
)

func TestQuotedCommandNeedsSeparateWords(t *testing.T) {
	const message = "run pluxy account list with each command word passed separately"
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"account list", "--json"}, apiError("invalid_request", message)},
		{[]string{"account list"}, "pluxy: " + message},
	} {
		var out, errOut bytes.Buffer
		code := runCLI(tc.args, &out, &errOut, noEnv)
		if code != exitUsage || out.Len() != 0 || errOut.String() != tc.want+"\n" {
			t.Errorf("%q: exit %d, out %q, err %.200q, want exit 2 and %q", tc.args, code, out.String(), errOut.String(), tc.want)
		}
	}
}

func TestDoubleDashEndsFlagParsing(t *testing.T) {
	t.Run("help", func(t *testing.T) {
		for _, args := range [][]string{{"--", "--json"}, {"--", "status", "--json"}} {
			var out, errOut bytes.Buffer
			code := runHelp(args, &out, &errOut, noEnv)
			if code != exitUsage || out.Len() != 0 {
				t.Errorf("help %v: exit %d, out %q, err %q", args, code, out.String(), errOut.String())
			}
			if !strings.HasPrefix(errOut.String(), "pluxy: ") || json.Valid(errOut.Bytes()) {
				t.Errorf("help %v: stderr %q, want plain text error, not JSON", args, errOut.String())
			}
		}
	})

	t.Run("client command", func(t *testing.T) {
		var out, errOut bytes.Buffer
		code := runCLIWithInput([]string{"status", "--", "foo", "--json"}, strings.NewReader(""), &out, &errOut, noEnv, false)
		if code != exitUsage || out.Len() != 0 {
			t.Fatalf("status -- foo --json: exit %d, out %q, err %q", code, out.String(), errOut.String())
		}
		if !strings.HasPrefix(errOut.String(), `pluxy: unexpected argument "foo"`) || json.Valid(errOut.Bytes()) {
			t.Errorf("status -- foo --json: stderr %q, want plain text unexpected argument", errOut.String())
		}
	})

	t.Run("double dash as flag value still parses later json flag", func(t *testing.T) {
		var out, errOut bytes.Buffer
		code := runCLIWithInput([]string{"status", "--key", "--", "foo", "--json"}, strings.NewReader(""), &out, &errOut, noEnv, false)
		if code != exitUsage || out.Len() != 0 {
			t.Fatalf("exit %d, out %q, err %q", code, out.String(), errOut.String())
		}
		var body struct {
			Error struct{ Code, Message string }
		}
		if err := json.Unmarshal(errOut.Bytes(), &body); err != nil || body.Error.Code != "invalid_request" {
			t.Errorf("stderr %q, want JSON invalid_request", errOut.String())
		}
	})

	t.Run("ext run", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			args []string
		}{
			{"before package", []string{"ext", "run", "--", "acme/count", "count", "--json"}},
			{"after command", []string{"ext", "run", "acme/count", "count", "--", "--json"}},
		} {
			t.Run(tc.name, func(t *testing.T) {
				c := newCommandCore(t)
				c.run = replyWith(failLine("extension_crashed", "gone"))
				_, errOut, code := runExt(c, false, tc.args...)
				if code != exitFailed {
					t.Fatalf("exit %d, stderr %q", code, errOut)
				}
				if !strings.HasPrefix(errOut, "pluxy: ") || json.Valid([]byte(errOut)) {
					t.Errorf("stderr %q, want plain text error, not JSON", errOut)
				}
			})
		}
	})

	t.Run("extension by name", func(t *testing.T) {
		c := newCommandCore(t)
		c.run = replyWith(failLine("extension_crashed", "gone"))
		_, errOut, code := runExt(c, true, "count", "--", "--json")
		if code != exitFailed {
			t.Fatalf("exit %d, stderr %q", code, errOut)
		}
		if !strings.HasPrefix(errOut, "pluxy: ") || json.Valid([]byte(errOut)) {
			t.Errorf("stderr %q, want plain text error, not JSON", errOut)
		}
		runs := c.requests()
		if len(runs) != 1 || !slices.Equal(runs[0].Args, []string{"--", "--json"}) || !runs[0].TTY {
			t.Errorf("requests = %+v, want args [-- --json] with TTY=true", runs)
		}
	})

	t.Run("init", func(t *testing.T) {
		var out, errOut bytes.Buffer
		code := initConfig([]string{"--", "--json"}, &out, &errOut, noEnv)
		if code != exitUsage || out.Len() != 0 {
			t.Fatalf("exit %d, out %q, err %q", code, out.String(), errOut.String())
		}
		if !strings.HasPrefix(errOut.String(), `pluxy: unexpected argument "--json"`) || json.Valid(errOut.Bytes()) {
			t.Errorf("stderr %q, want plain text unexpected argument", errOut.String())
		}
	})
}

func TestExtraPositionalArgumentsNameStrayWord(t *testing.T) {
	for _, tc := range []struct {
		name      string
		args      []string
		wantPlain string
		wantJSON  string
	}{
		{
			name:      "status extra",
			args:      []string{"status", "foo"},
			wantPlain: `pluxy: unexpected argument "foo"; usage: pluxy status [flags]`,
		},
		{
			name:      "account list multiple extras",
			args:      []string{"account", "list", "foo", "bar"},
			wantPlain: `pluxy: unexpected argument "foo"; usage: pluxy account list [flags]`,
		},
		{
			name:     "account list multiple extras json",
			args:     []string{"account", "list", "foo", "bar", "--json"},
			wantJSON: `unexpected argument "foo"; usage: pluxy account list [flags]`,
		},
		{
			name:      "command with required arg plus extra",
			args:      []string{"account", "remove", "acc1", "extra"},
			wantPlain: `pluxy: unexpected argument "extra"; usage: pluxy account remove <id> [flags]`,
		},
		{
			name:      "too few args keeps usage",
			args:      []string{"account", "remove"},
			wantPlain: `pluxy: usage: pluxy account remove <id> [flags]`,
		},
		{
			name:     "too few args json keeps usage",
			args:     []string{"account", "remove", "--json"},
			wantJSON: `usage: pluxy account remove <id> [flags]`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var out, errOut bytes.Buffer
			code := runCLIWithInput(tc.args, strings.NewReader(""), &out, &errOut, noEnv, false)
			if code != exitUsage || out.Len() != 0 {
				t.Fatalf("exit %d, out %q, err %q", code, out.String(), errOut.String())
			}
			if tc.wantJSON != "" {
				var body struct {
					Error struct{ Code, Message string }
				}
				if err := json.Unmarshal(errOut.Bytes(), &body); err != nil {
					t.Fatalf("stderr %q is not JSON: %v", errOut.String(), err)
				}
				if body.Error.Code != "invalid_request" || body.Error.Message != tc.wantJSON {
					t.Errorf("got %+v, want code invalid_request message %q", body.Error, tc.wantJSON)
				}
				return
			}
			if strings.TrimSpace(errOut.String()) != tc.wantPlain {
				t.Errorf("stderr = %q, want %q", strings.TrimSpace(errOut.String()), tc.wantPlain)
			}
		})
	}

	var out, errOut bytes.Buffer
	if code := initConfig([]string{"extra"}, &out, &errOut, noEnv); code != exitUsage || !strings.Contains(errOut.String(), `unexpected argument "extra"; usage: pluxy init`) {
		t.Errorf("init extra: exit %d, stderr %q", code, errOut.String())
	}
}

func TestVerboseWithJSONWritesJSONOnStderr(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"version": "1.0.0"})
	}))
	defer srv.Close()

	env := func(k string) string {
		switch k {
		case "PLUXY_URL":
			return srv.URL
		case "PLUXY_MANAGEMENT_KEY":
			return "test-key"
		}
		return ""
	}

	var out, errOut bytes.Buffer
	code := runCLIWithInput([]string{"status", "--verbose", "--json"}, strings.NewReader(""), &out, &errOut, env, false)
	if code != exitOK {
		t.Fatalf("exit %d, stderr %q", code, errOut.String())
	}
	if !json.Valid(out.Bytes()) {
		t.Fatalf("stdout is not JSON: %q", out.String())
	}
	lines := strings.Split(strings.TrimSpace(errOut.String()), "\n")
	if len(lines) != 1 {
		t.Fatalf("stderr lines = %d (%q), want 1", len(lines), errOut.String())
	}
	var got struct {
		Core map[string]string `json:"core"`
	}
	if err := json.Unmarshal([]byte(lines[0]), &got); err != nil {
		t.Fatalf("stderr %q is not JSON: %v", lines[0], err)
	}
	if got.Core["url"] != srv.URL || got.Core["url_from"] != "PLUXY_URL" || got.Core["key_from"] != "PLUXY_MANAGEMENT_KEY" {
		t.Errorf("core = %+v", got.Core)
	}
	if _, hasConfig := got.Core["config"]; hasConfig {
		t.Errorf("empty config field was not omitted: %+v", got.Core)
	}

	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.json")
	listenAddr := strings.TrimPrefix(srv.URL, "http://")
	cfgBody := `{"listen":"` + listenAddr + `","client_keys":["test-client-key"],"management_key":"$2a$10$abcdefghijklmnopqrstuuABCDEFGHIJKLMNOPQRSTUVWXYZ01234"}`
	if err := os.WriteFile(cfgPath, []byte(cfgBody), 0o600); err != nil {
		t.Fatal(err)
	}
	localKey := core.LocalKeyPath(cfgPath)
	if err := os.MkdirAll(filepath.Dir(localKey), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(localKey, []byte("local-secret\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	out.Reset()
	errOut.Reset()
	code = runCLIWithInput([]string{"status", "--verbose", "--json", "--config", cfgPath}, strings.NewReader(""), &out, &errOut, noEnv, false)
	if code != exitOK {
		t.Fatalf("config verbose json: exit %d, stderr %q", code, errOut.String())
	}
	got.Core = nil
	if err := json.Unmarshal(errOut.Bytes(), &got); err != nil {
		t.Fatalf("stderr %q is not JSON: %v", errOut.String(), err)
	}
	if got.Core["config"] != cfgPath || !strings.Contains(got.Core["url_from"], cfgPath) || !strings.HasPrefix(got.Core["key_from"], "core's local key, ") {
		t.Errorf("config core = %+v", got.Core)
	}

	out.Reset()
	errOut.Reset()
	code = runCLIWithInput([]string{"status", "--verbose"}, strings.NewReader(""), &out, &errOut, env, false)
	if code != exitOK || !strings.HasPrefix(errOut.String(), "pluxy: core at "+srv.URL) {
		t.Errorf("plain verbose: exit %d, stderr %q", code, errOut.String())
	}
}

func TestVersionJSONFlag(t *testing.T) {
	wantV, wantC, wantD := buildinfo.Get()
	neverStart := func(serveOptions) error {
		t.Fatal("serve tried to start core")
		return nil
	}

	for _, args := range [][]string{
		{"-version", "--json"},
		{"--version", "-json"},
		{"--json", "-version"},
		{"-json", "--version"},
	} {
		var out, errOut bytes.Buffer
		code := runServe(args, &out, &errOut, neverStart)
		if code != exitOK || errOut.Len() != 0 {
			t.Fatalf("%v: exit %d, out %q, err %q", args, code, out.String(), errOut.String())
		}
		var got struct {
			Version string `json:"version"`
			Commit  string `json:"commit"`
			Built   string `json:"built"`
		}
		if err := json.Unmarshal(out.Bytes(), &got); err != nil {
			t.Fatalf("%v: stdout %q is not JSON: %v", args, out.String(), err)
		}
		if got.Version != wantV || got.Commit != wantC || got.Built != wantD {
			t.Errorf("%v: got %+v, want {%q %q %q}", args, got, wantV, wantC, wantD)
		}
	}

	var out, errOut bytes.Buffer
	code := runServe([]string{"--json"}, &out, &errOut, neverStart)
	if code != exitUsage || out.Len() != 0 {
		t.Fatalf("serve --json: exit %d, out %q, err %q", code, out.String(), errOut.String())
	}
	var body struct {
		Error struct{ Code, Message string }
	}
	if err := json.Unmarshal(errOut.Bytes(), &body); err != nil || body.Error.Code != "invalid_request" ||
		!strings.Contains(body.Error.Message, "--json") || !strings.Contains(body.Error.Message, "-version") {
		t.Errorf("serve --json stderr = %q, want invalid_request naming --json and -version", errOut.String())
	}
}

func TestEmptyKeyOrURLFlagIsUsageError(t *testing.T) {
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"version": "1.0.0"})
	}))
	defer srv.Close()

	env := func(k string) string {
		switch k {
		case "PLUXY_URL":
			return srv.URL
		case "PLUXY_MANAGEMENT_KEY":
			return "env-key"
		}
		return ""
	}

	for _, tc := range []struct {
		name string
		args []string
		want string
	}{
		{"empty key", []string{"status", "--key", ""}, "--key is empty"},
		{"empty key json", []string{"status", "--key", "", "--json"}, "--key is empty"},
		{"empty url", []string{"status", "--url", ""}, "--url is empty"},
		{"empty url json", []string{"status", "--url", "", "--json"}, "--url is empty"},
	} {
		var out, errOut bytes.Buffer
		code := runCLIWithInput(tc.args, strings.NewReader(""), &out, &errOut, env, false)
		if code != exitUsage || out.Len() != 0 || !strings.Contains(errOut.String(), tc.want) {
			t.Errorf("%s: exit %d, out %q, err %q, want %q", tc.name, code, out.String(), errOut.String(), tc.want)
		}
	}
	if calls != 0 {
		t.Errorf("core received %d requests for empty flag values, want 0", calls)
	}

	cfgPath := filepath.Join(t.TempDir(), "config.json")
	listenAddr := strings.TrimPrefix(srv.URL, "http://")
	if err := os.WriteFile(cfgPath, []byte(`{"listen":"`+listenAddr+`","client_keys":["test-client-key"],"management_key":"cfg-key"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	var out, errOut bytes.Buffer
	code := runCLIWithInput([]string{"status", "--config", cfgPath}, strings.NewReader(""), &out, &errOut, func(string) string { return "" }, false)
	if code != exitOK || calls != 1 {
		t.Errorf("empty env vars should still fall back to config: exit %d, calls %d, err %q", code, calls, errOut.String())
	}
}

func TestNegativeNumericAndDurationFlagsExitUsage(t *testing.T) {
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	env := func(k string) string {
		switch k {
		case "PLUXY_URL":
			return srv.URL
		case "PLUXY_MANAGEMENT_KEY":
			return "env-key"
		}
		return ""
	}

	for _, tc := range []struct {
		name string
		args []string
		flag string
	}{
		{"logs limit", []string{"logs", "--limit", "-5"}, "--limit"},
		{"logs limit json", []string{"logs", "--limit", "-5", "--json"}, "--limit"},
		{"usage events limit", []string{"usage", "events", "--limit", "-1"}, "--limit"},
		{"devices add for", []string{"devices", "add", "--for", "-5m"}, "--for"},
	} {
		var out, errOut bytes.Buffer
		code := runCLIWithInput(tc.args, strings.NewReader(""), &out, &errOut, env, false)
		if code != exitUsage || out.Len() != 0 || !strings.Contains(errOut.String(), tc.flag) {
			t.Errorf("%s: exit %d, out %q, err %q, want exit 2 naming %s", tc.name, code, out.String(), errOut.String(), tc.flag)
		}
	}
	if calls != 0 {
		t.Errorf("core received %d requests for negative flags, want 0", calls)
	}

	neverStart := func(serveOptions) error {
		t.Fatal("serve tried to start core")
		return nil
	}
	for _, tc := range []struct {
		name string
		args []string
		flag string
	}{
		{"watch-interval negative", []string{"-watch-interval", "-5s"}, "-watch-interval"},
		{"listen-fd negative", []string{"-listen-fd", "-5"}, "-listen-fd"},
		{"listen-fd minus one", []string{"-listen-fd", "-1"}, "-listen-fd"},
		{"own-listen-fd alone", []string{"-own-listen-fd"}, "-own-listen-fd"},
	} {
		var out, errOut bytes.Buffer
		code := runServe(tc.args, &out, &errOut, neverStart)
		if code != exitUsage || out.Len() != 0 || !strings.Contains(errOut.String(), tc.flag) {
			t.Errorf("%s: exit %d, out %q, err %q, want exit 2 naming %s", tc.name, code, out.String(), errOut.String(), tc.flag)
		}
	}
}

func TestJSONReachesErrorsBeforeTheFlagIsParsed(t *testing.T) {
	for _, args := range [][]string{{"account", "bogus", "--json"}} {
		out, errOut, code := runAgainstReply(t, http.StatusOK, "{}", args...)
		var body struct {
			Error struct{ Code, Message string }
		}
		if code != exitUsage || out != "" || json.Unmarshal([]byte(errOut), &body) != nil || body.Error.Code != "invalid_request" {
			t.Errorf("%q: exit %d, stdout %q, stderr %q, want exit 2 and only the error object", args, code, out, errOut)
		}
	}
	var out, errOut bytes.Buffer
	if code := initConfig([]string{"extra", "--json"}, &out, &errOut, noEnv); code != exitUsage || !strings.HasPrefix(errOut.String(), `{"error":{"code":"invalid_request"`) {
		t.Errorf("init extra --json: exit %d, stderr %q", code, errOut.String())
	}
	out.Reset()
	errOut.Reset()
	if code := runServe([]string{"extra", "--json"}, &out, &errOut, nil); code != exitUsage || !strings.HasPrefix(errOut.String(), `{"error":{"code":"invalid_request"`) {
		t.Errorf("serve extra --json: exit %d, stderr %q", code, errOut.String())
	}
}
