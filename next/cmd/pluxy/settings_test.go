package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

func TestSettingsSet(t *testing.T) {
	var mu sync.Mutex
	var bodies []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPatch || r.URL.Path != mgmt+"/settings" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		var body json.RawMessage
		json.NewDecoder(r.Body).Decode(&body)
		mu.Lock()
		bodies = append(bodies, string(body))
		mu.Unlock()
		w.Write([]byte(`{"observability":{"logs":{"logging-to-file":true,"logs-max-total-size-mb":50}},"routing":{"strategy":"fill-first"}}` + "\n"))
	}))
	defer srv.Close()
	sent := func() string {
		mu.Lock()
		defer mu.Unlock()
		if len(bodies) != 1 {
			t.Fatalf("PATCH bodies %q, want one", bodies)
		}
		b := bodies[0]
		bodies = nil
		return b
	}

	out, errOut, code := runLogs(srv, false, "settings", "set", "observability.logs.logging-to-file=true")
	if code != 0 || errOut != "" || !strings.Contains(out, "observability.logs.logging-to-file") || !strings.Contains(out, "true") {
		t.Fatalf("settings set: %d %q %q, want 0 and the settings as pluxy settings prints them", code, out, errOut)
	}
	if got, want := sent(), `{"observability":{"logs":{"logging-to-file":true}}}`; got != want {
		t.Errorf("PATCH body %s, want %s", got, want)
	}

	if _, errOut, code := runLogs(srv, false, "settings", "set", "observability.logs.logs-max-total-size-mb=50", "routing.strategy=fill-first", "routing.retry.request-retry=null", `routing.timeouts={"first_byte":"30s"}`, "proxy-url=http://127.0.0.1:1"); code != 0 || errOut != "" {
		t.Fatalf("settings set with five pairs: %d %q", code, errOut)
	}
	want := `{"observability":{"logs":{"logs-max-total-size-mb":50}},"proxy-url":"http://127.0.0.1:1","routing":{"retry":{"request-retry":null},"strategy":"fill-first","timeouts":{"first_byte":"30s"}}}`
	if got := sent(); got != want {
		t.Errorf("PATCH body %s, want %s", got, want)
	}

	if _, _, code := runLogs(srv, false, "settings", "set", "routing.strategy="); code != 0 {
		t.Errorf("settings set with an empty value: %d", code)
	}
	if got, want := sent(), `{"routing":{"strategy":""}}`; got != want {
		t.Errorf("PATCH body %s, want %s", got, want)
	}

	out, errOut, code = runLogs(srv, false, "settings", "set", "routing.strategy=fill-first", "--json")
	if code != 0 || errOut != "" || !strings.HasPrefix(out, `{"observability":`) {
		t.Errorf("settings set --json: %d %q %q, want the reply's body", code, out, errOut)
	}
	sent()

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
	mu.Lock()
	defer mu.Unlock()
	if len(bodies) != 0 {
		t.Errorf("a usage error still sent %q", bodies)
	}
}

func TestSettingsSetCoreRefusal(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		w.Write([]byte(`{"error":{"code":"invalid_request","message":"unknown setting \"nope\""}}`))
	}))
	defer srv.Close()
	if out, errOut, code := runLogs(srv, false, "settings", "set", "nope=1"); code != exitUsage || out != "" || !strings.Contains(errOut, `unknown setting "nope"`) {
		t.Errorf("settings set of a name core does not take: %d %q %q, want 2 and core's reason", code, out, errOut)
	}
}

func TestSettingsPrintsAndSetsExtendedFields(t *testing.T) {
	var mu sync.Mutex
	var gotBody string
	reply := `{"models":{"catalogue_refresh":false},"packages":{"update_check":true,"auto_update":true},"observability":{"logs":{"logging-to-file":false,"logs-max-total-size-mb":0,"request-log":false,"error-logs-max-files":10},"usage":{"usage-statistics-enabled":true,"keep_days":30}},"trusted-proxies":["127.0.0.1","10.0.0.0/8"],"model_names":{"pluxy/claude":{"excluded_models":["claude-3-*"]}}}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == mgmt+"/settings":
			w.Write([]byte(reply + "\n"))
		case r.Method == http.MethodPatch && r.URL.Path == mgmt+"/settings":
			var body json.RawMessage
			json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			gotBody = string(body)
			mu.Unlock()
			w.Write([]byte(reply + "\n"))
		default:
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
	defer srv.Close()

	out, errOut, code := runLogs(srv, false, "settings", "set",
		"models.catalogue_refresh=false",
		"packages.update_check=true",
		"packages.auto_update=true",
		"observability.usage.keep_days=30",
		`trusted-proxies=["127.0.0.1","10.0.0.0/8"]`,
		`model_names={"pluxy/claude":{"excluded_models":["claude-3-*"]}}`,
	)
	if code != 0 || errOut != "" {
		t.Fatalf("settings set: %d %q %q", code, out, errOut)
	}
	wantBody := `{"model_names":{"pluxy/claude":{"excluded_models":["claude-3-*"]}},"models":{"catalogue_refresh":false},"observability":{"usage":{"keep_days":30}},"packages":{"auto_update":true,"update_check":true},"trusted-proxies":["127.0.0.1","10.0.0.0/8"]}`
	mu.Lock()
	body := gotBody
	mu.Unlock()
	if body != wantBody {
		t.Errorf("PATCH body = %s, want %s", body, wantBody)
	}
	for _, want := range []string{
		"models.catalogue_refresh",
		"packages.update_check",
		"packages.auto_update",
		"observability.usage.keep_days",
		"trusted-proxies[0]",
		"model_names.pluxy/claude.excluded_models[0]",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("settings set output lacks %q:\n%s", want, out)
		}
	}

	out, errOut, code = runLogs(srv, false, "settings")
	if code != 0 || errOut != "" {
		t.Fatalf("settings: %d %q %q", code, out, errOut)
	}
	for _, want := range []string{
		"models.catalogue_refresh",
		"packages.update_check",
		"packages.auto_update",
		"observability.usage.keep_days",
		"trusted-proxies[0]",
		"model_names.pluxy/claude.excluded_models[0]",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("settings output lacks %q:\n%s", want, out)
		}
	}

	out, errOut, code = runLogs(srv, false, "settings", "set", "tls.enable=true", "tls.cert=cert.pem", "tls.key=key.pem")
	if code != 0 || errOut != "" {
		t.Fatalf("settings set tls: %d %q %q", code, out, errOut)
	}
	mu.Lock()
	tlsBody := gotBody
	mu.Unlock()
	if want := `{"tls":{"cert":"cert.pem","enable":true,"key":"key.pem"}}`; tlsBody != want {
		t.Errorf("PATCH tls body = %s, want %s", tlsBody, want)
	}
}
