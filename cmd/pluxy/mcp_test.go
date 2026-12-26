package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func mcpFakeCore(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer k" {
			w.WriteHeader(http.StatusUnauthorized)
			w.Write([]byte(`{"error":{"code":"unauthorized","message":"invalid management key"}}`))
			return
		}
		switch r.Method + " " + r.URL.Path {
		case "GET /v0/management/glance":
			w.Write([]byte(`{"needs_you":0,"pools":[]}`))
		case "GET /v0/management/accounts":
			w.Write([]byte(`{"accounts":[]}`))
		case "POST /v0/management/setup/clients/nope/connect":
			w.WriteHeader(http.StatusNotFound)
			w.Write([]byte(`{"error":{"code":"not_found","message":"no coding tool nope"}}`))
		default:
			w.WriteHeader(http.StatusInternalServerError)
			w.Write([]byte(`{"error":{"code":"failed","message":"no route ` + r.Method + ` ` + r.URL.Path + `"}}`))
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func mcpRun(t *testing.T, env map[string]string, args []string, lines ...string) string {
	t.Helper()
	var out, errOut strings.Builder
	code := runMCP(args, strings.NewReader(strings.Join(lines, "\n")+"\n"), &out, &errOut, func(k string) string { return env[k] })
	if code != exitOK || errOut.Len() != 0 {
		t.Fatalf("pluxy mcp: exit %d, stderr %q", code, errOut.String())
	}
	return out.String()
}

const mcpStatusCall = `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"status","arguments":{}}}`

func TestMCPFindsCore(t *testing.T) {
	srv := mcpFakeCore(t)
	home := t.TempDir()
	for name, c := range map[string]struct {
		env  map[string]string
		args []string
	}{
		"flags":       {map[string]string{"PLUXY_HOME": home}, []string{"--url", srv.URL, "--key", "k"}},
		"environment": {map[string]string{"PLUXY_HOME": home, "PLUXY_URL": srv.URL, "PLUXY_MANAGEMENT_KEY": "k"}, nil},
	} {
		if got := mcpRun(t, c.env, c.args, mcpStatusCall); !strings.Contains(got, `\"needs_you\":0`) || !strings.Contains(got, `"isError":false`) {
			t.Errorf("%s: %s", name, got)
		}
	}
}

func TestMCPToolFailureIsAToolError(t *testing.T) {
	srv := mcpFakeCore(t)
	env := map[string]string{"PLUXY_HOME": t.TempDir()}
	got := mcpRun(t, env, []string{"--url", srv.URL, "--key", "wrong"}, mcpStatusCall)
	if !strings.Contains(got, `"isError":true`) || !strings.Contains(got, "pluxy glance failed (exit 4): invalid management key") {
		t.Errorf("a refused key: %s", got)
	}
	got = mcpRun(t, env, []string{"--allow-changes", "--url", srv.URL, "--key", "k"}, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"set_client_model","arguments":{"tool":"nope","model":"m"}}}`)
	if !strings.Contains(got, "pluxy tool connect nope --model m failed (exit 5): no coding tool nope") {
		t.Errorf("a tool core does not know: %s", got)
	}
}

func TestMCPFlags(t *testing.T) {
	var out, errOut strings.Builder
	if code := runMCP([]string{"-h"}, strings.NewReader(""), &out, &errOut, func(string) string { return "" }); code != exitOK || !strings.Contains(out.String(), "--url") {
		t.Errorf("-h: exit %d, %q", code, out.String())
	}
	if code := runMCP([]string{"extra"}, strings.NewReader(""), &out, &errOut, func(string) string { return "" }); code != exitUsage {
		t.Errorf("an argument: exit %d", code)
	}
	out.Reset()
	if code := runMCP([]string{"--url", "http://127.0.0.1:1"}, strings.NewReader(""), &out, &errOut, func(string) string { return "" }); code != exitOK || out.Len() != 0 {
		t.Errorf("closed input should end the server quietly: exit %d, %q", code, out.String())
	}
}

func TestMCPReadOnlyByDefault(t *testing.T) {
	for _, flags := range [][]string{nil, {"--allow-changes"}} {
		got := mcpRun(t, nil, flags, `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`)
		for _, name := range []string{"set_client_model", "pin_session", "unpin_session", "pause_account"} {
			if strings.Contains(got, `"name":"`+name+`"`) != (len(flags) > 0) {
				t.Errorf("%v: %s", flags, name)
			}
		}
	}
}
