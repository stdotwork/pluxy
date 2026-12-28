package gzipped

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"crypto/rand"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestAcceptedNegotiatesGzip(t *testing.T) {
	for _, c := range []struct {
		header []string
		want   bool
	}{
		{nil, false},
		{[]string{""}, false},
		{[]string{"gzip"}, true},
		{[]string{"gzip, deflate, br, zstd"}, true},
		{[]string{"deflate", "gzip"}, true},
		{[]string{"GZip;Q=1"}, true},
		{[]string{"x-gzip"}, true},
		{[]string{"gzip;q=0.001"}, true},
		{[]string{"gzip;q=0"}, false},
		{[]string{"gzip;q=0.000"}, false},
		{[]string{"gzip; q=0"}, false},
		{[]string{"gzip;q=nope"}, false},
		{[]string{"gzip;q=2"}, false},
		{[]string{"identity"}, false},
		{[]string{"br, zstd"}, false},
		{[]string{"*"}, true},
		{[]string{"*;q=0"}, false},
		{[]string{"gzip;q=0, *"}, false},
		{[]string{"*;q=0, gzip"}, true},
		{[]string{"gzip;q=0.5, identity"}, false},
		{[]string{"gzip, identity;q=0.5"}, true},
		{[]string{"identity;q=0, gzip;q=0.1"}, true},
	} {
		h := http.Header{}
		for _, v := range c.header {
			h.Add("Accept-Encoding", v)
		}
		if got := Accepted(h); got != c.want {
			t.Errorf("Accept-Encoding %q: Accepted = %v, want %v", c.header, got, c.want)
		}
	}
}

func gunzip(t *testing.T, b []byte) []byte {
	t.Helper()
	zr, err := gzip.NewReader(bytes.NewReader(b))
	if err != nil {
		t.Fatalf("not gzip: %v", err)
	}
	out, err := io.ReadAll(zr)
	if err != nil {
		t.Fatalf("broken gzip: %v", err)
	}
	return out
}

func TestCompressKeepsOnlyACopyThatPays(t *testing.T) {
	text := bytes.Repeat([]byte(`{"name":"account","health":"ok"},`), 100)
	z, ok := Compress(text)
	if !ok || len(z) >= len(text) || !bytes.Equal(gunzip(t, z), text) {
		t.Errorf("compressible text: ok %v, %d bytes from %d, or it does not decode to the text", ok, len(z), len(text))
	}
	if _, ok := Compress(text[:MinSize-1]); ok {
		t.Errorf("a %d byte file got a gzip copy, below the %d byte minimum", MinSize-1, MinSize)
	}
	noise := make([]byte, 8<<10)
	_, _ = rand.Read(noise)
	if _, ok := Compress(noise); ok {
		t.Error("random bytes got a gzip copy that saves nothing")
	}
}

func serveJSON(handler http.HandlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		JSON(w, r, func(w http.ResponseWriter) { handler(w, r) })
	})
}

func do(h http.Handler, method, acceptEncoding string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, "/", nil)
	if acceptEncoding != "" {
		r.Header.Set("Accept-Encoding", acceptEncoding)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func TestJSONRepliesAreGzippedForClientsThatAcceptIt(t *testing.T) {
	big := `{"accounts":[` + strings.Repeat(`{"id":"a","health":"ok"},`, 100) + `{}]}` + "\n"
	h := serveJSON(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Content-Length", fmt.Sprint(len(big)))
		w.Header().Set("ETag", `"v1"`)
		w.WriteHeader(http.StatusCreated)
		_, _ = io.WriteString(w, big[:10])
		_, _ = io.WriteString(w, big[10:])
	})

	w := do(h, "GET", "gzip, deflate, br")
	if w.Code != http.StatusCreated || w.Header().Get("Content-Encoding") != "gzip" || w.Header().Get("Vary") != "Accept-Encoding" {
		t.Fatalf("status %d, Content-Encoding %q, Vary %q; want 201, gzip, Accept-Encoding", w.Code, w.Header().Get("Content-Encoding"), w.Header().Get("Vary"))
	}
	if got := string(gunzip(t, w.Body.Bytes())); got != big {
		t.Errorf("decoded body differs from the reply: %q", got)
	}
	if w.Header().Get("Content-Length") != "" {
		t.Errorf("Content-Length %q kept on a gzip body", w.Header().Get("Content-Length"))
	}
	if got := w.Header().Get("ETag"); got != `"v1"` {
		t.Errorf("ETag %q, want the handler's \"v1\" unchanged: clients send it back in If-Match", got)
	}

	for _, c := range []struct{ method, accept, vary string }{
		{"GET", "", ""},
		{"GET", "gzip;q=0", ""},
		{"GET", "identity", ""},
		{"HEAD", "gzip", ""},
	} {
		w := do(h, c.method, c.accept)
		if w.Header().Get("Content-Encoding") != "" || w.Header().Get("Vary") != c.vary {
			t.Errorf("%s with Accept-Encoding %q: Content-Encoding %q, Vary %q; want none, %q", c.method, c.accept,
				w.Header().Get("Content-Encoding"), w.Header().Get("Vary"), c.vary)
		}
		if c.method == "GET" && w.Body.String() != big {
			t.Errorf("%s with Accept-Encoding %q: body is not the plain reply", c.method, c.accept)
		}
	}
}

func TestSmallAndOtherRepliesStayPlain(t *testing.T) {
	big := strings.Repeat("x", 4*MinSize)
	for _, c := range []struct {
		name, kind, body, encoding, vary string
		status                           int
	}{
		{"small JSON", "application/json", `{"ok":true}`, "", "Accept-Encoding", http.StatusOK},
		{"JSON with a charset", "application/json; charset=utf-8", big, "gzip", "Accept-Encoding", http.StatusOK},
		{"plain text", "text/plain; charset=utf-8", big, "", "", http.StatusOK},
		{"NDJSON", "application/x-ndjson", big, "", "", http.StatusOK},
		{"no type", "", big, "", "", http.StatusOK},
		{"no content", "application/json", "", "", "", http.StatusNoContent},
	} {
		h := serveJSON(func(w http.ResponseWriter, _ *http.Request) {
			if c.kind != "" {
				w.Header().Set("Content-Type", c.kind)
			}
			w.WriteHeader(c.status)
			_, _ = io.WriteString(w, c.body)
		})
		w := do(h, "GET", "gzip")
		if w.Code != c.status || w.Header().Get("Content-Encoding") != c.encoding || w.Header().Get("Vary") != c.vary {
			t.Errorf("%s: status %d, Content-Encoding %q, Vary %q; want %d, %q, %q", c.name, w.Code,
				w.Header().Get("Content-Encoding"), w.Header().Get("Vary"), c.status, c.encoding, c.vary)
		}
		if c.encoding == "" && w.Body.String() != c.body {
			t.Errorf("%s: body changed", c.name)
		}
	}
}

func TestAStreamIsNeitherHeldNorCompressed(t *testing.T) {
	for _, kind := range []string{"text/event-stream", "application/x-ndjson", "application/json"} {
		t.Run(kind, func(t *testing.T) {
			read := make(chan struct{})
			srv := httptest.NewServer(serveJSON(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", kind)
				w.WriteHeader(http.StatusOK)
				_, _ = io.WriteString(w, "first\n")
				if err := http.NewResponseController(w).Flush(); err != nil {
					t.Errorf("flush: %v", err)
				}
				select {
				case <-read:
				case <-time.After(10 * time.Second):
				}
				_, _ = io.WriteString(w, "second\n")
			}))
			defer srv.Close()
			req, _ := http.NewRequest("GET", srv.URL, nil)
			req.Header.Set("Accept-Encoding", "gzip")
			resp, err := srv.Client().Do(req)
			if err != nil {
				t.Fatal(err)
			}
			defer resp.Body.Close()
			if ce := resp.Header.Get("Content-Encoding"); ce != "" {
				t.Errorf("Content-Encoding %q on a reply flushed before it reached the gzip minimum", ce)
			}
			lines := make(chan string, 1)
			go func() {
				line, _ := bufio.NewReader(resp.Body).ReadString('\n')
				lines <- line
			}()
			select {
			case line := <-lines:
				if line != "first\n" {
					t.Errorf("first line %q, want %q", line, "first\n")
				}
			case <-time.After(5 * time.Second):
				t.Error("the flushed line did not reach the client while the handler still ran")
			}
			close(read)
		})
	}
}

func TestAFlushAfterCompressingStartedSendsWhatWasWritten(t *testing.T) {
	read := make(chan struct{})
	first := `[` + strings.Repeat(`{"id":"a"},`, 200)
	srv := httptest.NewServer(serveJSON(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, first)
		_ = http.NewResponseController(w).Flush()
		select {
		case <-read:
		case <-time.After(10 * time.Second):
		}
		_, _ = io.WriteString(w, `{}]`)
	}))
	defer srv.Close()
	req, _ := http.NewRequest("GET", srv.URL, nil)
	req.Header.Set("Accept-Encoding", "gzip")
	resp, err := srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.Header.Get("Content-Encoding") != "gzip" {
		t.Fatalf("Content-Encoding %q, want gzip", resp.Header.Get("Content-Encoding"))
	}
	zr, err := gzip.NewReader(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	got := make([]byte, len(first))
	done := make(chan error, 1)
	go func() { _, err := io.ReadFull(zr, got); done <- err }()
	select {
	case err := <-done:
		if err != nil || string(got) != first {
			t.Errorf("read %v: %q", err, got)
		}
	case <-time.After(5 * time.Second):
		t.Error("what was written before the flush did not reach the client while the handler still ran")
	}
	close(read)
	rest, err := io.ReadAll(zr)
	if err != nil || string(rest) != `{}]` {
		t.Errorf("rest %q, %v", rest, err)
	}
}

type brokenConnection struct{ http.ResponseWriter }

func (brokenConnection) Write([]byte) (int, error) { return 0, io.ErrClosedPipe }

func TestIndependentJSONRepliesAfterAFailedWrite(t *testing.T) {
	for i := range 8 {
		t.Run(fmt.Sprint(i), func(t *testing.T) {
			t.Parallel()
			r := httptest.NewRequest("GET", "/", nil)
			r.Header.Set("Accept-Encoding", "gzip")
			JSON(brokenConnection{httptest.NewRecorder()}, r, func(w http.ResponseWriter) {
				w.Header().Set("Content-Type", "application/json")
				if _, err := io.WriteString(w, strings.Repeat(" ", MinSize)+"{}"); err != io.ErrClosedPipe {
					t.Fatalf("writing to a broken connection: %v", err)
				}
			})
			body := fmt.Sprintf(`{"message":"%s"}`, strings.Repeat(fmt.Sprint(i), 2*MinSize))
			w := httptest.NewRecorder()
			JSON(w, r, func(w http.ResponseWriter) {
				w.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(w, body)
			})
			if got := gunzip(t, w.Body.Bytes()); string(got) != body {
				t.Error("the next connection got a different reply")
			}
		})
	}
}
