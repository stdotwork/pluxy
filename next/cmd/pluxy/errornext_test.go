package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

func runAgainstReply(t *testing.T, status int, body string, args ...string) (string, string, int) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	var out, errOut bytes.Buffer
	code := runCLI(args, &out, &errOut, func(k string) string {
		return map[string]string{"PLUXY_URL": srv.URL, "PLUXY_MANAGEMENT_KEY": "k"}[k]
	})
	return out.String(), errOut.String(), code
}

func apiError(code, message string) string {
	b, _ := json.Marshal(map[string]any{"error": map[string]string{"code": code, "message": message}})
	return string(b)
}

func TestAnErrorThatOnlyStatesTheProblemNamesTheCommandToRunNext(t *testing.T) {
	const (
		accounts = "pluxy account list shows the accounts"
		packages = "pluxy ext list shows the packages"
		themes   = "pluxy theme list shows the stored themes"
	)
	for _, tc := range []struct {
		args    []string
		status  int
		code    string
		message string
		want    int
		next    string
	}{
		{[]string{"account", "login", "nope"}, 404, "not_found", `no such account "nope"`, exitNotFound, accounts},
		{[]string{"account", "remove", "nope"}, 404, "not_found", `no such account "nope"`, exitNotFound, accounts},
		{[]string{"account", "refresh", "nope"}, 404, "not_found", `no such account "nope"`, exitNotFound, accounts},
		{[]string{"account", "set", "nope", "priority=1"}, 404, "not_found", `no such account "nope"`, exitNotFound, accounts},
		{[]string{"account", "enable", "nope"}, 404, "not_found", `no such account "nope"`, exitNotFound, accounts},
		{[]string{"account", "disable", "nope"}, 404, "not_found", `no such account "nope"`, exitNotFound, accounts},
		{[]string{"account", "clear", "nope"}, 404, "not_found", `no such account "nope"`, exitNotFound, accounts},
		{[]string{"account", "test", "nope"}, 404, "not_found", `no such account "nope"`, exitNotFound, accounts},
		{[]string{"account", "quota", "nope"}, 404, "not_found", `no such account "nope"`, exitNotFound, accounts},
		{[]string{"account", "models", "nope"}, 404, "not_found", `no such account "nope"`, exitNotFound, accounts},
		{[]string{"key", "show", "nope"}, 404, "not_found", "no client key has this ID", exitNotFound, "pluxy key list shows the client keys"},
		{[]string{"request", "cancel", "nope"}, 404, "not_found", "no request with this trace ID is being served", exitNotFound, "pluxy requests shows the requests being served"},
		{[]string{"logs", "request", "nope"}, 404, "not_found", "no request log has this trace ID", exitNotFound, "pluxy requests shows the trace IDs"},
		{[]string{"logs", "errors", "nope"}, 400, "invalid_request", `"nope" is not an error log's name (error-<...>.log)`, exitUsage, "pluxy logs errors shows the error logs"},
		{[]string{"ext", "keys", "remove", "nope"}, 404, "not_found", `no trusted key named "nope"`, exitNotFound, "pluxy ext keys shows the trusted keys"},
		{[]string{"ext", "keep", "a/b"}, 404, "not_found", "not found: package a/b is not installed", exitNotFound, packages},
		{[]string{"ext", "enable", "a/b"}, 404, "not_found", "not found: package a/b is not installed", exitNotFound, packages},
		{[]string{"ext", "disable", "a/b"}, 404, "not_found", "not found: package a/b is not installed", exitNotFound, packages},
		{[]string{"ext", "remove", "a/b"}, 404, "not_found", "not found: package a/b is not installed", exitNotFound, packages},
		{[]string{"ext", "rollback", "a/b"}, 404, "not_found", "not found: package a/b is not installed", exitNotFound, packages},
		{[]string{"ext", "pin", "a/b"}, 404, "not_found", "not found: package a/b is not installed", exitNotFound, packages},
		{[]string{"ext", "unpin", "a/b"}, 404, "not_found", "not found: package a/b is not installed", exitNotFound, packages},
		{[]string{"ext", "settings", "a/b"}, 404, "not_found", "the extension does not run or has no settings", exitNotFound, packages},
		{[]string{"ext", "install", "a/b"}, 404, "not_found", "a/b from the configured registries: not found: no registries are configured", exitNotFound, "pluxy ext available shows what the registries offer, or give a source"},
		{[]string{"ext", "try", "a/b"}, 404, "not_found", "a/b from the configured registries: not found: no registries are configured", exitNotFound, "pluxy ext available shows what the registries offer, or give a source"},
		{[]string{"theme", "show", "a/b"}, 404, "not_found", "no stored theme has this ID", exitNotFound, themes},
		{[]string{"theme", "remove", "a/b"}, 404, "not_found", "no stored theme has this ID", exitNotFound, themes},
		{[]string{"chain", "remove", "nope"}, 404, "not_found", `there is no chain named "nope"`, exitNotFound, "pluxy chain list shows the chains"},
		{[]string{"route", "m", "--account", "nope"}, 404, "not_found", `no account "nope"`, exitNotFound, accounts},
	} {
		name := strings.Join(tc.args, " ")
		t.Run(name, func(t *testing.T) {
			body := apiError(tc.code, tc.message)
			out, errOut, code := runAgainstReply(t, tc.status, body, tc.args...)
			if code != tc.want || out != "" {
				t.Errorf("exit %d (want %d), stdout %q", code, tc.want, out)
			}
			if want := "pluxy: " + tc.message + "; " + tc.next; !strings.Contains(errOut, want) {
				t.Errorf("stderr = %q, want it to contain %q", errOut, want)
			}
			_, jsonErr, jsonCode := runAgainstReply(t, tc.status, body, append(append([]string{}, tc.args...), "--json")...)
			if jsonCode != tc.want || strings.TrimSpace(jsonErr) != body {
				t.Errorf("--json: exit %d (want %d), stderr %q, want core's error object %q", jsonCode, tc.want, jsonErr, body)
			}
		})
	}
}

func TestAHintIsLeftOffWhenTheErrorIsNotTheOneItAnswers(t *testing.T) {
	for _, tc := range []struct {
		args    []string
		status  int
		message string
	}{
		{[]string{"chain", "set", "c", "m"}, 422, "chain c: step 1 is not a model"},
		{[]string{"account", "list"}, 404, "no such thing"},
	} {
		_, errOut, _ := runAgainstReply(t, tc.status, apiError("refused", tc.message), tc.args...)
		if strings.Contains(errOut, "shows the") {
			t.Errorf("%v: %q carries a hint that does not answer it", tc.args, errOut)
		}
	}
}

func TestExtRunOfAnUnknownCommandNamesTheCommandThatListsThem(t *testing.T) {
	c := newCommandCore(t)
	c.run = refuseWith(404, "not_found", `no package that is turned on declares the command "nosuch" in acme/a`)
	_, errOut, code := runExt(c, false, "ext", "run", "acme/a", "nosuch")
	if code != exitNotFound || !strings.Contains(errOut, `declares the command "nosuch" in acme/a; pluxy ext commands shows the commands`) {
		t.Errorf("exit %d, stderr %q", code, errOut)
	}
}

func TestAnUnknownCommandPrintsOneLineWithNearMatches(t *testing.T) {
	for _, tc := range []struct {
		name string
		want string
	}{
		{"frobnicate", `pluxy: unknown command "frobnicate"; pluxy help lists the commands` + "\n"},
		{"acount", `pluxy: unknown command "acount"; did you mean pluxy account? pluxy help lists the commands` + "\n"},
		{"statuz", `pluxy: unknown command "statuz"; did you mean pluxy status? pluxy help lists the commands` + "\n"},
	} {
		c := newCommandCore(t)
		c.run = refuseWith(404, "not_found", "no extension command "+tc.name)
		out, errOut, code := runExt(c, false, tc.name)
		if code != exitUsage || out != "" || errOut != tc.want {
			t.Errorf("%s: exit %d, stdout %q, stderr %q, want %q", tc.name, code, out, errOut, tc.want)
		}
	}
}

func TestAMissingFileArgumentExits2NamingWhatTheCommandWants(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "nope.json")
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"account", "import", missing}, missing + " does not exist: give a credential file"},
		{[]string{"usage", "import", missing}, missing + " does not exist: give a file written by pluxy usage export --format jsonl"},
		{[]string{"theme", "add", missing}, missing + " does not exist: give a theme JSON file"},
	} {
		name := strings.Join(tc.args[:2], " ")
		out, errOut, code := runAgainstReply(t, 200, `{}`, tc.args...)
		if code != exitUsage || out != "" || !strings.Contains(errOut, "pluxy: "+tc.want) || strings.Contains(errOut, "stat ") || strings.Contains(errOut, "open ") {
			t.Errorf("%s: exit %d, stdout %q, stderr %q", name, code, out, errOut)
		}
		_, jsonErr, jsonCode := runAgainstReply(t, 200, `{}`, append(append([]string{}, tc.args...), "--json")...)
		var e struct{ Error struct{ Code string } }
		if jsonCode != exitUsage || json.Unmarshal([]byte(jsonErr), &e) != nil || e.Error.Code != "invalid_request" {
			t.Errorf("%s --json: exit %d, stderr %q", name, jsonCode, jsonErr)
		}
	}
}

func TestRouteJSONOfAnUnservedModelWritesToStandardOutputOnly(t *testing.T) {
	const reply = `{"model":"nobody","order":[],"left_out":[]}`
	run, _ := routeServer(t, map[string]string{"nobody": reply})
	out, errOut, code := run("route", "nobody", "--json")
	if code != exitNotFound || errOut != "" || out != reply {
		t.Errorf("route nobody --json: exit %d (want %d), stdout %q (want %q), stderr %q (want none)", code, exitNotFound, out, reply, errOut)
	}
}
