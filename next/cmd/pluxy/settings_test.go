package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/stdotwork/pluxy/next/internal/configdoc"
	"github.com/stdotwork/pluxy/next/management"
)

func schemaReply(t *testing.T) []byte {
	t.Helper()
	var out management.SettingsSchema
	for _, s := range configdoc.Settings {
		def, _ := json.Marshal(s.Default)
		out.Settings = append(out.Settings, management.Setting{Name: s.Name, Type: string(s.Kind), Unit: s.Unit, Values: s.Values,
			Min: s.Min, Max: s.Max, Default: def, Restart: s.Restart, About: s.About, YAML: s.YAMLName()})
	}
	b, err := json.Marshal(out)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

type settingsFake struct {
	mu     sync.Mutex
	bodies []string
	reply  string
}

func (f *settingsFake) serve(t *testing.T) *httptest.Server {
	schema := schemaReply(t)
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == mgmt+"/settings/schema":
			w.Write(schema)
		case r.Method == http.MethodGet && r.URL.Path == mgmt+"/settings":
			w.Write([]byte(f.reply + "\n"))
		case r.Method == http.MethodPatch && r.URL.Path == mgmt+"/settings":
			var body json.RawMessage
			json.NewDecoder(r.Body).Decode(&body)
			f.mu.Lock()
			f.bodies = append(f.bodies, string(body))
			f.mu.Unlock()
			w.Write([]byte(f.reply + "\n"))
		default:
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
}

func (f *settingsFake) sent(t *testing.T) string {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.bodies) != 1 {
		t.Fatalf("PATCH bodies %q, want one", f.bodies)
	}
	b := f.bodies[0]
	f.bodies = nil
	return b
}

const settingsReplyBody = `{"logs":{"to_file":true,"max_total_size_mb":50},"routing":{"strategy":"fill-first","max_wait_ms":30000,"request_retry":null},"trusted_proxies":["127.0.0.1"],"extensions":{"acme.io/tool":{"excluded_models":["a-*"]}},"hash":"sha256:abc"}`

func TestSettingsSet(t *testing.T) {
	f := &settingsFake{reply: settingsReplyBody}
	srv := f.serve(t)
	defer srv.Close()

	out, errOut, code := runLogs(srv, false, "settings", "set", "logs.to_file=true")
	if code != 0 || errOut != "" || !strings.Contains(out, "logs.to_file") || !strings.Contains(out, "true") {
		t.Fatalf("settings set: %d %q %q, want 0 and the new value", code, out, errOut)
	}
	if got, want := f.sent(t), `{"logs":{"to_file":true}}`; got != want {
		t.Errorf("PATCH body %s, want %s", got, want)
	}

	if _, errOut, code := runLogs(srv, false, "settings", "set", "logs.max_total_size_mb=50", "routing.strategy=fill-first", "routing.request_retry=null",
		"routing.timeouts.idle_ms=90000", "proxy_url=http://127.0.0.1:1", "trusted_proxies=127.0.0.1, 10.0.0.0/8", "drop_policy=reject"); code != 0 || errOut != "" {
		t.Fatalf("settings set with seven pairs: %d %q", code, errOut)
	}
	want := `{"drop_policy":"reject","logs":{"max_total_size_mb":50},"proxy_url":"http://127.0.0.1:1","routing":{"request_retry":null,"strategy":"fill-first","timeouts":{"idle_ms":90000}},"trusted_proxies":["127.0.0.1","10.0.0.0/8"]}`
	if got := f.sent(t); got != want {
		t.Errorf("PATCH body %s, want %s", got, want)
	}

	if _, _, code := runLogs(srv, false, "settings", "set", "routing.strategy=", "trusted_proxies=", `extensions.acme.io/tool.excluded_models=["x"]`); code != 0 {
		t.Errorf("settings set with empty values: %d", code)
	}
	if got, want := f.sent(t), `{"extensions":{"acme.io/tool":{"excluded_models":["x"]}},"routing":{"strategy":""},"trusted_proxies":[]}`; got != want {
		t.Errorf("PATCH body %s, want %s", got, want)
	}

	out, errOut, code = runLogs(srv, false, "settings", "set", "routing.strategy=fill-first", "--json")
	if code != 0 || errOut != "" || !strings.HasPrefix(out, `{"logs":`) {
		t.Errorf("settings set --json: %d %q %q, want the reply's body", code, out, errOut)
	}
	f.sent(t)

	for _, args := range [][]string{
		{"settings", "set"},
		{"settings", "set", "routing.strategy"},
		{"settings", "set", "=true"},
		{"settings", "set", "routing..strategy=x"},
		{"settings", "set", ".strategy=x"},
		{"settings", "set", "routing.strategy=a", "routing.strategy=b"},
		{"settings", "set", "routing=1", "routing.strategy=b"},
		{"settings", "set", "routing.strategy=b", "routing=1"},
	} {
		if out, errOut, code := runLogs(srv, false, args...); code != exitUsage || out != "" || errOut == "" {
			t.Errorf("%q: %d %q %q, want exit 2 and a reason", args, code, out, errOut)
		}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.bodies) != 0 {
		t.Errorf("a usage error still sent %q", f.bodies)
	}
}

func TestSettingsSetCoreRefusal(t *testing.T) {
	schema := schemaReply(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == mgmt+"/settings/schema" {
			w.Write(schema)
			return
		}
		w.WriteHeader(http.StatusBadRequest)
		w.Write([]byte(`{"error":{"code":"invalid_request","message":"there is no setting \"nope\""}}`))
	}))
	defer srv.Close()
	if out, errOut, code := runLogs(srv, false, "settings", "set", "nope=1"); code != exitUsage || out != "" || !strings.Contains(errOut, `there is no setting "nope"`) {
		t.Errorf("settings set of a name core does not take: %d %q %q, want 2 and core's reason", code, out, errOut)
	}
}

func TestSettingsListAndGet(t *testing.T) {
	f := &settingsFake{reply: settingsReplyBody}
	srv := f.serve(t)
	defer srv.Close()

	out, errOut, code := runLogs(srv, false, "settings", "list")
	if code != 0 || errOut != "" {
		t.Fatalf("settings list: %d %q %q", code, out, errOut)
	}
	for _, want := range []string{"NAME", "DEFAULT", "routing.max_wait_ms", "30000", "integer, ms", "routing.quota_refresh_ms", "1800000",
		"extensions.acme.io/tool.excluded_models", `["a-*"]`, "tls.enable", "Used after a restart."} {
		if !strings.Contains(out, want) {
			t.Errorf("settings list lacks %q:\n%s", want, out)
		}
	}

	out, _, code = runLogs(srv, false, "settings", "list", "logs")
	if code != 0 || !strings.Contains(out, "logs.to_file") || strings.Contains(out, "routing.") {
		t.Errorf("settings list logs: %d\n%s", code, out)
	}
	if _, errOut, code := runLogs(srv, false, "settings", "list", "routng"); code != exitUsage || !strings.Contains(errOut, `there is no setting "routng"`) {
		t.Errorf("settings list of an unknown group: %d %q", code, errOut)
	}

	out, errOut, code = runLogs(srv, false, "settings", "list", "--json")
	var listed struct {
		Settings []struct {
			Name    string          `json:"name"`
			Value   json.RawMessage `json:"value"`
			Default json.RawMessage `json:"default"`
		} `json:"settings"`
		Hash string `json:"hash"`
	}
	if code != 0 || errOut != "" || json.Unmarshal([]byte(out), &listed) != nil || listed.Hash != "sha256:abc" || len(listed.Settings) < 40 {
		t.Fatalf("settings list --json: %d %q %q", code, out, errOut)
	}

	if out, errOut, code := runLogs(srv, false, "settings", "get", "routing.max_wait_ms"); code != 0 || errOut != "" || out != "30000\n" {
		t.Errorf("settings get: %d %q %q", code, out, errOut)
	}
	if out, _, code := runLogs(srv, false, "settings", "get", "routing.strategy", "trusted_proxies"); code != 0 || !strings.Contains(out, "fill-first") || !strings.Contains(out, `["127.0.0.1"]`) {
		t.Errorf("settings get of two: %d %q", code, out)
	}
	if _, errOut, code := runLogs(srv, false, "settings", "get", "routing.max_wait"); code != exitUsage || !strings.Contains(errOut, "did you mean routing.max_wait_ms?") {
		t.Errorf("settings get of a misspelt name: %d %q", code, errOut)
	}
	if _, errOut, code := runLogs(srv, false, "settings", "get", "observability.logs.logging-to-file"); code != exitUsage || !strings.Contains(errOut, "it is now logs.to_file") {
		t.Errorf("settings get of an old name: %d %q", code, errOut)
	}
	if out, errOut, code := runLogs(srv, false, "settings", "get", "extensions.acme.io/tool.excluded_models"); code != 0 || errOut != "" || out != "[\"a-*\"]\n" {
		t.Errorf("settings get of an extension's setting: %d %q %q", code, out, errOut)
	}
	for _, name := range []string{"extensions.acme.io/tool.model_alias", "extensions.pluxy/openai-compatible.excluded_models"} {
		if out, errOut, code := runLogs(srv, false, "settings", "get", name); code != 0 || errOut != "" || out != "\n" {
			t.Errorf("settings get %s, which no value is set for: %d %q %q, want it empty like any setting not set", name, code, out, errOut)
		}
	}
	if out, errOut, code := runLogs(srv, false, "settings", "get", "--json", "extensions.pluxy/openai-compatible.model_alias"); code != 0 || errOut != "" || !strings.Contains(out, `"extensions.pluxy/openai-compatible.model_alias": null`) {
		t.Errorf("settings get --json of an extension's setting not set: %d %q %q", code, out, errOut)
	}
	if _, errOut, code := runLogs(srv, false, "settings", "get", "extensions.acme.io/tool.nope"); code != exitUsage || !strings.Contains(errOut, `there is no setting "extensions.acme.io/tool.nope"`) {
		t.Errorf("settings get of an extension setting that does not exist: %d %q", code, errOut)
	}
}
