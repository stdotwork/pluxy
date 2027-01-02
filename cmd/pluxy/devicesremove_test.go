package main

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func removeDeviceWith(t *testing.T, reply string, args ...string) (string, string, int) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "GET /v0/management/devices":
			w.Write([]byte(`{"linking":{"open":false},"devices":[{"id":"dev1","name":"laptop"}],"requests":[],"accounts":[]}`))
		case "DELETE /v0/management/devices/dev1":
			w.Write([]byte(reply))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	env := func(k string) string {
		return map[string]string{"PLUXY_URL": srv.URL, "PLUXY_MANAGEMENT_KEY": "mgmt-secret"}[k]
	}
	var out, errOut bytes.Buffer
	code := runCLI(append([]string{"device", "remove", "laptop"}, args...), &out, &errOut, env)
	return out.String(), errOut.String(), code
}

func TestDeviceRemoveListsTheKeysToReplace(t *testing.T) {
	reply := `{"device":{"id":"dev1","name":"laptop"},"keys":[{"id":"openai-1","name":"work key","extension":"pluxy/openai-compatible","why":"an API key does not expire"}]}`
	out, errOut, code := removeDeviceWith(t, reply)
	if code != 0 || !strings.HasPrefix(out, "unlinked laptop\n") {
		t.Fatalf("code=%d out=%q err=%q", code, out, errOut)
	}
	for _, want := range []string{"openai-1", "work key", "pluxy/openai-compatible", "an API key does not expire", "pluxy account set <id> api_key=-"} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
	jsonOut, _, code := removeDeviceWith(t, reply, "--json")
	if code != 0 || !strings.Contains(jsonOut, `"keys"`) || !strings.Contains(jsonOut, `"openai-1"`) {
		t.Errorf("--json: code=%d out=%q", code, jsonOut)
	}
}

func TestDeviceRemoveWarnsWhenOfflineEvenWithoutLongLivedKeys(t *testing.T) {
	out, errOut, code := removeDeviceWith(t, `{"device":{"id":"dev1","name":"laptop","online":false},"keys":[]}`)
	if code != 0 || !strings.Contains(out, "may keep using shared accounts until it contacts this home") || errOut != "" {
		t.Fatalf("code=%d out=%q err=%q", code, out, errOut)
	}
}

func TestDeviceRemoveSaysNothingMoreWhenOnlineWithNoKeys(t *testing.T) {
	out, errOut, code := removeDeviceWith(t, `{"device":{"id":"dev1","name":"laptop","online":true},"keys":[]}`)
	if code != 0 || out != "unlinked laptop\n" || errOut != "" {
		t.Fatalf("code=%d out=%q err=%q", code, out, errOut)
	}
}
