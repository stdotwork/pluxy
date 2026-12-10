package core

import (
	"cmp"
	"encoding/json"
	"net/http"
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
