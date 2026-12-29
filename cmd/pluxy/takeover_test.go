package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/internal/manage/respond"
	"github.com/stdotwork/pluxy/management"
)

func takeOverWith(t *testing.T, dir string) (sent [][]json.RawMessage, out, errOut string, code int) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method+" "+r.URL.Path != "POST /v0/management/home/take-over" {
			http.NotFound(w, r)
			return
		}
		b, _ := io.ReadAll(r.Body)
		var req management.TakeOverRequest
		if err := json.Unmarshal(b, &req); err != nil {
			t.Errorf("request body: %v", err)
		}
		sent = append(sent, req.Accounts)
		w.Write([]byte(`{"accounts":["work"],"unlinked":false,"home_told":false}`))
	}))
	defer srv.Close()
	env := func(k string) string {
		return map[string]string{"PLUXY_URL": srv.URL, "PLUXY_MANAGEMENT_KEY": "mgmt-secret"}[k]
	}
	var o, e bytes.Buffer
	code = runCLI([]string{"home", "take-over", dir}, &o, &e, env)
	return sent, o.String(), e.String(), code
}

func TestHomeTakeOverReadsOnlyTheFolderRegularFiles(t *testing.T) {
	dir, outside := t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "work.json"), []byte(`{"id":"work"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	secret := filepath.Join(outside, "elsewhere.json")
	if err := os.WriteFile(secret, []byte(`{"id":"elsewhere"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(secret, filepath.Join(dir, "linked.json")); err != nil {
		t.Skipf("no symlinks here: %v", err)
	}
	if err := os.Mkdir(filepath.Join(dir, "folder.json"), 0o700); err != nil {
		t.Fatal(err)
	}
	sent, out, errOut, code := takeOverWith(t, dir)
	if code != 0 || len(sent) != 1 {
		t.Fatalf("code=%d requests=%d out=%q err=%q", code, len(sent), out, errOut)
	}
	mustContain(t, "take-over", out, "pluxy device add --accounts", "pluxy link switch -", "pluxy link status")
	if strings.Contains(out, "pluxy unlink") {
		t.Errorf("take-over tells another device to unlink before switching: %s", out)
	}
	if len(sent[0]) != 1 || !strings.Contains(string(sent[0][0]), `"work"`) {
		t.Fatalf("sent %s, want only work.json: a symlink or folder is not one of the backup's records", sent[0])
	}
}

func TestHomeTakeOverRefusesAFolderLargerThanARequestBeforeSending(t *testing.T) {
	dir := t.TempDir()
	half := `{"id":"x","pad":"` + strings.Repeat("a", respond.MaxBody/2) + `"}`
	for _, name := range []string{"a.json", "b.json"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(half), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	sent, out, errOut, code := takeOverWith(t, dir)
	if code == 0 || len(sent) != 0 {
		t.Fatalf("code=%d requests=%d out=%q: a folder over the request cap was sent", code, len(sent), out)
	}
	if !strings.Contains(errOut, "the most pluxy takes in one request") {
		t.Fatalf("stderr %q does not say why", errOut)
	}
}

func TestHomeTakeOverRefusesAFolderUnderTheCapWhoseRequestIsOverIt(t *testing.T) {
	dir := t.TempDir()
	record := `{"id":"x","pad":"` + strings.Repeat("a", respond.MaxBody-30) + `"}`
	if err := os.WriteFile(filepath.Join(dir, "only.json"), []byte(record), 0o600); err != nil {
		t.Fatal(err)
	}
	if len(record) > respond.MaxBody {
		t.Fatalf("the record is %d bytes, want it under the cap", len(record))
	}
	sent, out, errOut, code := takeOverWith(t, dir)
	if code == 0 || len(sent) != 0 || !strings.Contains(errOut, "the most pluxy takes in one request") {
		t.Fatalf("code=%d requests=%d out=%q err=%q: a request over the server's cap was sent", code, len(sent), out, errOut)
	}
}

func TestAccountListAndShowMarkAPendingMove(t *testing.T) {
	account := `{"id":"mine","name":"mine","source":"login","state":"active","refreshable":false,"health":{"state":"ok"},"moving":{"home":"0123456789abcdef0123456789abcdef","since":"2026-12-01T10:00:00Z"}}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v0/management/accounts":
			w.Write([]byte(`{"accounts":[` + account + `]}`))
		case "/v0/management/accounts/mine":
			w.Write([]byte(`{"account":` + account + `}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	env := func(k string) string {
		return map[string]string{"PLUXY_URL": srv.URL, "PLUXY_MANAGEMENT_KEY": "mgmt-secret"}[k]
	}
	for _, args := range [][]string{{"account", "list"}, {"account", "show", "mine"}} {
		var out, errOut bytes.Buffer
		if code := runCLI(args, &out, &errOut, env); code != 0 {
			t.Fatalf("%v: code=%d err=%q", args, code, errOut.String())
		}
		if !strings.Contains(out.String(), "moving to home, refresh paused until your home confirms") {
			t.Errorf("%v does not mark the pending move:\n%s", args, out.String())
		}
	}
}
