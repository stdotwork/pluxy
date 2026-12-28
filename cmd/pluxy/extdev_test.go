package main

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/management"
)

func TestExtDevReloadsSavesDuringInitialAndLaterInstalls(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "themes")
	newPackageIn(t, dir, "--kind", "theme")
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	var installs atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "GET /v0/management/events":
			io.WriteString(w, "data: {\"type\":\"ready\"}\n\n")
			w.(http.Flusher).Flush()
			<-r.Context().Done()
		case "POST /v0/management/packages":
			if n := installs.Add(1); n < 3 {
				if err := os.WriteFile(filepath.Join(dir, "source"), make([]byte, n), 0o600); err != nil {
					t.Error(err)
				}
			} else {
				cancel()
			}
			io.WriteString(w, `{"package":{"id":"local/themes","version":"0.1.0","trial":true}}`)
		case "GET /v0/management/packages":
			io.WriteString(w, `{"packages":[]}`)
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	x := &invocation{ctx: ctx, client: &management.Client{URL: srv.URL}, args: []string{dir}, stderr: io.Discard, stdout: io.Discard}
	if err := runExtDev(x); err != nil {
		t.Fatal(err)
	}
	if n := installs.Load(); n != 3 {
		t.Errorf("got %d install requests, want the first and one for each save", n)
	}
}
