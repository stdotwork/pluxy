package main

import (
	"bytes"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/management"
)

func TestPanelOpensSignedInWithoutTheManagementKey(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || !strings.HasSuffix(r.URL.Path, "/panel/codes") {
			http.NotFound(w, r)
			return
		}
		if r.Header.Get("Authorization") != "Bearer local" {
			w.WriteHeader(http.StatusForbidden)
			io.WriteString(w, `{"error":{"code":"local_key_only","message":"no"}}`)
			return
		}
		io.WriteString(w, `{"code":"ABCDEFGHIJKLMNOP1234","expires_at":"2030-01-01T00:00:00Z"}`)
	}))
	defer srv.Close()
	was := openInBrowser
	defer func() { openInBrowser = was }()
	signedIn := srv.URL + "/panel/#sign-in=ABCDEFGHIJKLMNOP1234"
	for _, c := range []struct {
		name, key, destination string
		o                      opts
		json                   bool
		noBrowser              bool
		opens, out             string
		errContains            string
	}{
		{name: "access", key: "local", destination: "?access", opens: strings.Replace(signedIn, "#", "?access#", 1), errContains: "signed in"},
		{name: "access without local key", key: "management", destination: "?access", opens: srv.URL + "/panel/?access", errContains: "management key"},
		{name: "opens signed in", key: "local", opens: signedIn, errContains: "signed in"},
		{name: "prints the link", key: "local", o: opts{print: true}, out: signedIn + "\n"},
		{name: "no desktop", key: "local", noBrowser: true, opens: signedIn, out: signedIn + "\n", errContains: "works once"},
		{name: "another computer's key", key: "management", opens: srv.URL + "/panel/", errContains: "management key"},
		{name: "json", key: "local", json: true, out: `{"signed_in":true,"url":"` + signedIn + `"}` + "\n"},
	} {
		t.Run(c.name, func(t *testing.T) {
			var out, errOut bytes.Buffer
			opened := ""
			openInBrowser = func(_ func(string) string, link string) error {
				opened = link
				if c.noBrowser {
					return errors.New("none")
				}
				return nil
			}
			x := &invocation{ctx: t.Context(), client: &management.Client{URL: srv.URL, Key: c.key}, opts: c.o, json: c.json, stdout: &out, stderr: &errOut, getenv: noEnv}
			if err := openPanelAt(x, c.destination); err != nil {
				t.Fatal(err)
			}
			if opened != c.opens || out.String() != c.out || !strings.Contains(errOut.String(), c.errContains) {
				t.Errorf("opened %q, printed %q, said %q", opened, out.String(), errOut.String())
			}
		})
	}
}
