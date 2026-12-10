package core

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/internal/packages"
	"github.com/stdotwork/pluxy/next/management"
)

const ifMatchConfig = `{"listen":"127.0.0.1:0","client_keys":["fake-client-key-1"],"management_key":"mgmt-key"}`

func onDiskHash(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return fileHash(b)
}

func manageIf(t *testing.T, h http.Handler, method, target, body string, ifMatch ...string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, management.Prefix+target, strings.NewReader(body))
	req.RemoteAddr = "127.0.0.1:1234"
	req.Header.Set("Authorization", "Bearer mgmt-key")
	req.Header.Set("Content-Type", "application/json")
	for _, v := range ifMatch {
		req.Header.Add("If-Match", v)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestConfigReadsCarryTheFilesETag(t *testing.T) {
	h, path := startManagementCore(t, ifMatchConfig)
	want := etag(onDiskHash(t, path))
	for _, route := range []string{"/config", "/settings", "/client-keys", "/chains", "/trusted-keys"} {
		rec := manageIf(t, h, http.MethodGet, route, "")
		if rec.Code != http.StatusOK || rec.Header().Get("ETag") != want {
			t.Errorf("GET %s = %d, ETag %q; want 200 and %q", route, rec.Code, rec.Header().Get("ETag"), want)
		}
	}
}

func TestIfMatchGuardsEveryConfigWrite(t *testing.T) {
	setTestHome(t)
	cpa := filepath.Join(t.TempDir(), "config.yaml")
	writeTestFile(t, cpa, "port: 8399\napi-keys: [fake-cpa-client-key]\n")
	cpaBody, _ := json.Marshal(map[string]string{"config": cpa})
	writes := []struct{ method, route, body string }{
		{http.MethodPatch, "/settings", `{"token_count_estimate": false}`},
		{http.MethodPost, "/client-keys", `{}`},
		{http.MethodDelete, "/chains/missing", ``},
		{http.MethodPost, "/management-key/rotate", ``},
		{http.MethodPost, "/setup/apply", `{"update_check": true}`},
		{http.MethodPost, "/setup/apply", `{"update_check": false}`},
		{http.MethodPost, "/setup/import", string(cpaBody)},
		{http.MethodPost, "/setup/switch", string(cpaBody)},
	}
	for _, wr := range writes {
		t.Run(wr.method+" "+wr.route, func(t *testing.T) {
			h, path := startManagementCore(t, ifMatchConfig)
			read := manageIf(t, h, http.MethodGet, "/settings", "").Header().Get("ETag")
			if rec := manageIf(t, h, http.MethodPatch, "/settings", `{"management_allow_remote": true}`); rec.Code != http.StatusOK {
				t.Fatalf("the other writer's PATCH = %d %s", rec.Code, rec.Body)
			}
			before, _ := os.ReadFile(path)
			rec := manageIf(t, h, wr.method, wr.route, wr.body, read)
			if rec.Code != http.StatusPreconditionFailed || errorCodeOf(t, rec) != "conflict" {
				t.Fatalf("a write with a stale If-Match = %d %s, want 412 conflict", rec.Code, rec.Body)
			}
			if after, _ := os.ReadFile(path); string(after) != string(before) {
				t.Errorf("the refused write changed the file:\n%s", after)
			}
		})
	}
}

func TestIfMatchWithTheCurrentETagWrites(t *testing.T) {
	h, path := startManagementCore(t, ifMatchConfig)
	read := manageIf(t, h, http.MethodGet, "/config", "").Header().Get("ETag")
	rec := manageIf(t, h, http.MethodPatch, "/settings", `{"management_allow_remote": true}`, `W/"other"`, read)
	if rec.Code != http.StatusOK {
		t.Fatalf("PATCH with the current ETag in the list = %d %s", rec.Code, rec.Body)
	}
	if got, want := rec.Header().Get("ETag"), etag(onDiskHash(t, path)); got != want || got == read {
		t.Errorf("reply ETag = %q, want the new file's %q", got, want)
	}
	for _, tags := range [][]string{{"*"}, nil} {
		if rec := manageIf(t, h, http.MethodPatch, "/settings", `{"token_count_estimate": false}`, tags...); rec.Code != http.StatusOK {
			t.Errorf("PATCH with If-Match %q = %d %s, want 200", tags, rec.Code, rec.Body)
		}
	}
	if rec := manageIf(t, h, http.MethodPatch, "/settings", `{"token_count_estimate": true}`, ""); rec.Code != http.StatusPreconditionFailed {
		t.Errorf("PATCH with an empty If-Match = %d %s, want 412", rec.Code, rec.Body)
	}
}

func TestTrustedKeyWriteKeepsKeysOnlyInTheFile(t *testing.T) {
	h, path := startManagementCore(t, ifMatchConfig)
	onDisk := newKeyPair(t)
	edited, _ := json.Marshal(map[string]any{"listen": "127.0.0.1:0", "client_keys": []string{"fake-client-key-1"}, "management_key": "mgmt-key",
		"packages": map[string]any{"trusted_keys": []packages.TrustedKey{{Name: "on-disk", Key: onDisk.Public}}}})
	if err := os.WriteFile(path, edited, 0o600); err != nil {
		t.Fatal(err)
	}
	read := manageIf(t, h, http.MethodGet, "/config", "").Header().Get("ETag")
	added := newKeyPair(t)
	body, _ := json.Marshal(packages.TrustedKey{Name: "added", Key: added.Public})
	rec := manageIf(t, h, http.MethodPost, "/trusted-keys", string(body), read)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /trusted-keys = %d %s", rec.Code, rec.Body)
	}
	after, _ := os.ReadFile(path)
	for _, name := range []string{"on-disk", "added"} {
		if !strings.Contains(string(after), name) {
			t.Errorf("the file lost the trusted key %q:\n%s", name, after)
		}
	}
}

func TestIfMatchCountsAHandEdit(t *testing.T) {
	h, path := startManagementCore(t, ifMatchConfig)
	read := manageIf(t, h, http.MethodGet, "/config", "").Header().Get("ETag")
	edited := `{"listen":"127.0.0.1:0","client_keys":["fake-client-key-1","fake-client-key-2"],"management_key":"mgmt-key"}`
	if err := os.WriteFile(path, []byte(edited), 0o600); err != nil {
		t.Fatal(err)
	}
	rec := manageIf(t, h, http.MethodPut, "/config", `{"content": "{\"listen\":\"127.0.0.1:0\",\"client_keys\":[\"fake-client-key-1\"],\"management_key\":\"mgmt-key\"}"}`, read)
	if rec.Code != http.StatusPreconditionFailed || errorCodeOf(t, rec) != "conflict" {
		t.Fatalf("PUT /config over a hand edit = %d %s, want 412 conflict", rec.Code, rec.Body)
	}
	if after, _ := os.ReadFile(path); string(after) != edited {
		t.Errorf("the hand edit was overwritten:\n%s", after)
	}
}

func TestIfMatchParsing(t *testing.T) {
	for _, tc := range []struct {
		values []string
		tags   []string
		sent   bool
	}{
		{nil, nil, false},
		{[]string{""}, nil, true},
		{[]string{" , "}, nil, true},
		{[]string{"*"}, nil, false},
		{[]string{`"sha256:a"`}, []string{"sha256:a"}, true},
		{[]string{`"sha256:a", W/"sha256:b"`, `sha256:c`}, []string{"sha256:a", "sha256:c"}, true},
		{[]string{`W/"sha256:a"`}, nil, true},
	} {
		h := http.Header{}
		for _, v := range tc.values {
			h.Add("If-Match", v)
		}
		tags, sent := ifMatch(h)
		if sent != tc.sent || strings.Join(tags, ",") != strings.Join(tc.tags, ",") {
			t.Errorf("If-Match %q = %q, %v; want %q, %v", tc.values, tags, sent, tc.tags, tc.sent)
		}
	}
}
