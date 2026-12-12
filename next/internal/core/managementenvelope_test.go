package core

import (
	"cmp"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/internal/manage/respond"
	"github.com/stdotwork/pluxy/next/internal/server"
)

func TestEveryManagementErrorIsTheEnvelope(t *testing.T) {
	setTestHome(t)
	t.Setenv("PATH", t.TempDir())
	h, _ := startManagementCore(t, managementTestConfig)
	routes := h.(*server.Management).Routes()
	slices.SortStableFunc(routes, func(a, b string) int {
		return cmp.Compare(rank(changesTheKey(a)), rank(changesTheKey(b)))
	})
	failed := 0
	check := func(method, path, body string) {
		t.Helper()
		rec := manageCall(t, h, method, path, body)
		if rec.Code < 400 {
			return
		}
		failed++
		var reply struct {
			Error map[string]json.RawMessage `json:"error"`
		}
		var code, message string
		if ct := rec.Header().Get("Content-Type"); ct != "application/json" ||
			json.Unmarshal(rec.Body.Bytes(), &reply) != nil ||
			json.Unmarshal(reply.Error["code"], &code) != nil || code == "" ||
			json.Unmarshal(reply.Error["message"], &message) != nil || message == "" {
			t.Errorf("%s %s with %.20q = %d %s %q, want {\"error\":{\"code\",\"message\"}}", method, path, body, rec.Code, ct, rec.Body)
		}
	}
	if rec := manageCall(t, h, http.MethodGet, "/no-such-route", ""); rec.Code != http.StatusNotFound || errorCodeOf(t, rec) != "not_found" {
		t.Errorf("GET of an unknown route = %d %s, want 404 not_found", rec.Code, rec.Body)
	}
	if rec := manageCall(t, h, http.MethodPut, "/accounts", ""); rec.Code != http.StatusMethodNotAllowed ||
		errorCodeOf(t, rec) != "method_not_allowed" || rec.Header().Get("Allow") != "GET, HEAD, POST" {
		t.Errorf("PUT /accounts = %d, Allow %q, %s; want 405 method_not_allowed, Allow GET, HEAD, POST", rec.Code, rec.Header().Get("Allow"), rec.Body)
	}
	check(http.MethodGet, "/no-such-route", "")
	check(http.MethodPut, "/accounts", "")
	placeholder := regexp.MustCompile(`\{[a-z]+\}`)
	bodies := []string{"{", `{"zz_unknown": 1}`, "{}{}", "[]", strings.Repeat("x", respond.MaxBody+1)}
	for _, route := range routes {
		method, path, _ := strings.Cut(route, " ")
		path = placeholder.ReplaceAllString(path, "nope")
		if method == http.MethodGet {
			if strings.Contains(route, "{") {
				check(method, path, "")
			}
			continue
		}
		for _, body := range bodies {
			check(method, path, body)
		}
	}
	if failed < 200 {
		t.Fatalf("only %d of the calls failed; the bad requests no longer reach the routes' checks", failed)
	}
}

func changesTheKey(route string) bool { return strings.Contains(route, "/management-key/") }

func rank(last bool) int {
	if last {
		return 1
	}
	return 0
}

func TestEveryLinkErrorIsTheEnvelope(t *testing.T) {
	setTestHome(t)
	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(path, []byte(managementTestConfig), 0o600); err != nil {
		t.Fatal(err)
	}
	c, err := Start(Options{ConfigPath: path, SafeMode: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Stop)
	h := c.LinkHandler(c.Management())
	idle := httptest.NewRecorder()
	h.ServeHTTP(idle, httptest.NewRequest(http.MethodPut, "/v0/link/requests", nil))
	if idle.Code != http.StatusNotFound || errorCodeOf(t, idle) != "not_found" || idle.Header().Get("Allow") != "" {
		t.Errorf("PUT /v0/link/requests on a pluxy that is no home = %d %s, want 404 not_found", idle.Code, idle.Body)
	}
	if rec := manageCall(t, c.Management(), http.MethodPost, "/devices/linking", `{"seconds":60}`); rec.Code != http.StatusOK {
		t.Fatalf("POST /devices/linking = %d %s", rec.Code, rec.Body)
	}
	for _, tc := range []struct {
		method, path string
		status       int
		code, allow  string
	}{
		{http.MethodGet, "/v0/link/no-such-route", http.StatusNotFound, "not_found", ""},
		{http.MethodPut, "/v0/link/requests", http.StatusMethodNotAllowed, "method_not_allowed", "POST"},
		{http.MethodPost, "/v0/link/requests/abc", http.StatusMethodNotAllowed, "method_not_allowed", "DELETE, GET, HEAD"},
		{http.MethodPost, "/v0/link/connect", http.StatusMethodNotAllowed, "method_not_allowed", "GET, HEAD"},
		{http.MethodGet, "/v0/link/device", http.StatusMethodNotAllowed, "method_not_allowed", "DELETE"},
	} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(tc.method, tc.path, nil))
		if rec.Code != tc.status || rec.Header().Get("Content-Type") != "application/json" || errorCodeOf(t, rec) != tc.code || rec.Header().Get("Allow") != tc.allow {
			t.Errorf("%s %s = %d %s, Allow %q, %q; want %d %s, Allow %q", tc.method, tc.path, rec.Code, rec.Header().Get("Content-Type"), rec.Header().Get("Allow"), rec.Body, tc.status, tc.code, tc.allow)
		}
	}
}
