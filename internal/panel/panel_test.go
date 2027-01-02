package panel

import (
	"bytes"
	"compress/gzip"
	"crypto/rand"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"testing/fstest"
)

var built = fstest.MapFS{
	"index.html":             {Data: []byte(`<script type="module" src="/panel/app-1a2b3c4d.js"></script>`)},
	"app-1a2b3c4d.js":        {Data: []byte(`console.log(1)`)},
	"app-1a2b3c4d.css":       {Data: []byte(`body{}`)},
	".gitkeep":               {Data: nil},
	"fonts/x-9f8e7d6c.woff2": {Data: []byte{0, 1}},
	"favicon.svg":            {Data: []byte(`<svg/>`)},
	"icon-16.png":            {Data: []byte{0x89}},
	"app-1a2b.js":            {Data: []byte(`console.log(2)`)},
	"notes.unknown":          {Data: []byte(`x`)},
}

func serve(t *testing.T, h http.Handler, method, target string, header ...string) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest(method, target, nil)
	for i := 0; i+1 < len(header); i += 2 {
		r.Header.Set(header[i], header[i+1])
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func TestServesFilesWithTheirTypesAndCaching(t *testing.T) {
	h := Handler(built, nil)
	for _, c := range []struct{ path, kind, cache string }{
		{"/panel/", "text/html; charset=utf-8", "no-cache"},
		{"/panel/index.html", "text/html; charset=utf-8", "no-cache"},
		{"/panel/app-1a2b3c4d.js", "text/javascript; charset=utf-8", "public, max-age=31536000, immutable"},
		{"/panel/app-1a2b3c4d.css", "text/css; charset=utf-8", "public, max-age=31536000, immutable"},
		{"/panel/fonts/x-9f8e7d6c.woff2", "font/woff2", "public, max-age=31536000, immutable"},
		{"/panel/favicon.svg", "image/svg+xml", "no-cache"},
		{"/panel/icon-16.png", "image/png", "no-cache"},
		{"/panel/app-1a2b.js", "text/javascript; charset=utf-8", "no-cache"},
		{"/panel/notes.unknown", "application/octet-stream", "no-cache"},
	} {
		w := serve(t, h, "GET", c.path)
		if w.Code != http.StatusOK {
			t.Errorf("GET %s: status %d", c.path, w.Code)
			continue
		}
		for k, want := range map[string]string{"Content-Type": c.kind, "Cache-Control": c.cache, "Content-Security-Policy": CSP,
			"X-Content-Type-Options": "nosniff", "Referrer-Policy": "no-referrer", "Cross-Origin-Resource-Policy": "same-origin"} {
			if got := w.Header().Get(k); got != want {
				t.Errorf("GET %s: %s = %q, want %q", c.path, k, got, want)
			}
		}
	}
}

func TestRevalidatesWithETag(t *testing.T) {
	h := Handler(built, nil)
	etag := serve(t, h, "GET", "/panel/").Header().Get("ETag")
	if etag == "" {
		t.Fatal("no ETag")
	}
	if w := serve(t, h, "GET", "/panel/", "If-None-Match", etag); w.Code != http.StatusNotModified {
		t.Errorf("If-None-Match with the current ETag: status %d, want 304", w.Code)
	}
	if w := serve(t, h, "HEAD", "/panel/app-1a2b3c4d.js"); w.Code != http.StatusOK || w.Body.Len() != 0 {
		t.Errorf("HEAD: status %d, %d body bytes", w.Code, w.Body.Len())
	}
}

func TestRefusesWhatItDoesNotServe(t *testing.T) {
	h := Handler(built, nil)
	for _, c := range []struct {
		method, path string
		code         int
	}{
		{"GET", "/panel/.gitkeep", http.StatusNotFound},
		{"GET", "/panel/missing.js", http.StatusNotFound},
		{"GET", "/panel/../panel.go", http.StatusNotFound},
		{"GET", "/panelx", http.StatusNotFound},
		{"POST", "/panel/", http.StatusMethodNotAllowed},
		{"DELETE", "/panel/app-1a2b3c4d.js", http.StatusMethodNotAllowed},
	} {
		if w := serve(t, h, c.method, c.path); w.Code != c.code {
			t.Errorf("%s %s: status %d, want %d", c.method, c.path, w.Code, c.code)
		}
	}
	if w := serve(t, h, "GET", "/panel"); w.Code != http.StatusMovedPermanently || w.Header().Get("Location") != Prefix {
		t.Errorf("GET /panel: status %d to %q, want 301 to %s", w.Code, w.Header().Get("Location"), Prefix)
	}
}

func TestNotBuiltExplains(t *testing.T) {
	h := Handler(fstest.MapFS{".gitkeep": {}}, nil)
	w := serve(t, h, "GET", "/panel/")
	if w.Code != http.StatusServiceUnavailable || !strings.Contains(w.Body.String(), "go generate ./internal/panel") {
		t.Errorf("unbuilt panel: status %d: %s", w.Code, w.Body)
	}
	if w.Header().Get("Content-Security-Policy") != CSP {
		t.Error("unbuilt panel reply lacks the CSP")
	}
	if Built(fstest.MapFS{".gitkeep": {}}) || !Built(built) {
		t.Error("Built misreports")
	}
}

var script = bytes.Repeat([]byte(`export function f(){return document.querySelector("#app")}`), 100)

var noise = func() []byte {
	b := make([]byte, 4096)
	_, _ = rand.Read(b)
	return b
}()

var sized = fstest.MapFS{
	"index.html":        {Data: []byte(`<script type="module" src="/panel/app-1a2b3c4d.js"></script>`)},
	"app-1a2b3c4d.js":   {Data: script},
	"logo-1a2b3c4d.png": {Data: noise},
}

func TestServesAGzipCopyToClientsThatAcceptIt(t *testing.T) {
	h := Handler(sized, nil)
	for _, c := range []struct {
		accept string
		zipped bool
	}{
		{"", false},
		{"gzip", true},
		{"gzip, deflate, br, zstd", true},
		{"gzip;q=0", false},
		{"gzip;q=0, br", false},
		{"identity", false},
		{"*", true},
	} {
		w := serve(t, h, "GET", "/panel/app-1a2b3c4d.js", "Accept-Encoding", c.accept)
		if w.Code != http.StatusOK || w.Header().Get("Vary") != "Accept-Encoding" {
			t.Errorf("Accept-Encoding %q: status %d, Vary %q; want 200, Accept-Encoding", c.accept, w.Code, w.Header().Get("Vary"))
		}
		if w.Header().Get("Cache-Control") != "public, max-age=31536000, immutable" || w.Header().Get("Content-Type") != "text/javascript; charset=utf-8" {
			t.Errorf("Accept-Encoding %q: Cache-Control %q, Content-Type %q changed", c.accept, w.Header().Get("Cache-Control"), w.Header().Get("Content-Type"))
		}
		body := w.Body.Bytes()
		if c.zipped {
			if w.Header().Get("Content-Encoding") != "gzip" || len(body) >= len(script) {
				t.Errorf("Accept-Encoding %q: Content-Encoding %q, %d bytes of %d; want a smaller gzip copy", c.accept, w.Header().Get("Content-Encoding"), len(body), len(script))
				continue
			}
			zr, err := gzip.NewReader(bytes.NewReader(body))
			if err != nil {
				t.Fatal(err)
			}
			body, _ = io.ReadAll(zr)
		} else if ce := w.Header().Get("Content-Encoding"); ce != "" {
			t.Errorf("Accept-Encoding %q: Content-Encoding %q, want none", c.accept, ce)
		}
		if !bytes.Equal(body, script) {
			t.Errorf("Accept-Encoding %q: the file read back differs from the file", c.accept)
		}
	}

	for _, name := range []string{"index.html", "logo-1a2b3c4d.png"} {
		w := serve(t, h, "GET", "/panel/"+name, "Accept-Encoding", "gzip")
		if w.Header().Get("Content-Encoding") != "" || w.Header().Get("Vary") != "" || !bytes.Equal(w.Body.Bytes(), sized[name].Data) {
			t.Errorf("%s: Content-Encoding %q, Vary %q; a file too small or already compressed is served as it is", name,
				w.Header().Get("Content-Encoding"), w.Header().Get("Vary"))
		}
	}
}

func TestEachFormRevalidatesWithItsOwnETag(t *testing.T) {
	checkRevalidation(t, Handler(sized, nil))
}

func TestServesPrecompressedScriptsAtTheirOriginalURL(t *testing.T) {
	var packed bytes.Buffer
	zw := gzip.NewWriter(&packed)
	zw.Name = "original.js"
	if _, err := zw.Write(script); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	const name = "app-1a2b3c4d.js"
	const url = "/panel/" + name
	assets := &countedFS{FS: fstest.MapFS{
		"index.html": sized["index.html"],
		name + ".gz": {Data: packed.Bytes()},
	}}
	h := Handler(assets, nil)
	if n := assets.opened.Load(); n != 0 {
		t.Errorf("making the handler opened %d files, want none", n)
	}
	if w := serve(t, h, "GET", url+".gz"); w.Code != http.StatusNotFound {
		t.Errorf("GET %s.gz: status %d, want 404", url, w.Code)
	}
	for _, c := range []struct {
		accept, encoding string
		want             []byte
	}{
		{"gzip", "gzip", packed.Bytes()},
		{"gzip;q=0", "", script},
	} {
		w := serve(t, h, "GET", url, "Accept-Encoding", c.accept)
		if w.Code != http.StatusOK || !bytes.Equal(w.Body.Bytes(), c.want) {
			t.Fatalf("GET %s with %s: status %d, %d bytes, want 200 and %d original bytes", url, c.accept, w.Code, w.Body.Len(), len(c.want))
		}
		for header, want := range map[string]string{
			"Content-Encoding":        c.encoding,
			"Content-Type":            "text/javascript; charset=utf-8",
			"Cache-Control":           "public, max-age=31536000, immutable",
			"Content-Security-Policy": CSP,
			"Vary":                    "Accept-Encoding",
		} {
			if got := w.Header().Get(header); got != want {
				t.Errorf("GET %s with %s: %s = %q, want %q", url, c.accept, header, got, want)
			}
		}
		w = serve(t, h, "GET", url, "Accept-Encoding", c.accept, "Range", "bytes=5-16")
		if w.Code != http.StatusPartialContent || !bytes.Equal(w.Body.Bytes(), c.want[5:17]) {
			t.Errorf("range with %s: status %d, body %q", c.accept, w.Code, w.Body.Bytes())
		}
	}
	checkRevalidation(t, h)
}

func checkRevalidation(t *testing.T, h http.Handler) {
	t.Helper()
	const js = "/panel/app-1a2b3c4d.js"
	plain := serve(t, h, "GET", js).Header().Get("ETag")
	zipped := serve(t, h, "GET", js, "Accept-Encoding", "gzip").Header().Get("ETag")
	if plain == "" || zipped == "" || plain == zipped {
		t.Fatalf("ETags %q and %q: each form needs its own", plain, zipped)
	}
	for _, c := range []struct {
		accept, tag string
		code        int
	}{
		{"", plain, http.StatusNotModified},
		{"gzip", zipped, http.StatusNotModified},
		{"gzip", plain, http.StatusOK},
		{"", zipped, http.StatusOK},
	} {
		w := serve(t, h, "GET", js, "Accept-Encoding", c.accept, "If-None-Match", c.tag)
		if w.Code != c.code || w.Header().Get("Vary") != "Accept-Encoding" {
			t.Errorf("Accept-Encoding %q, If-None-Match %s: status %d, Vary %q; want %d, Accept-Encoding", c.accept, c.tag, w.Code, w.Header().Get("Vary"), c.code)
		}
	}

	for _, c := range []struct{ accept, encoding, size string }{
		{"", "", strconv.Itoa(len(script))},
		{"gzip", "gzip", ""},
	} {
		w := serve(t, h, "HEAD", js, "Accept-Encoding", c.accept)
		if w.Code != http.StatusOK || w.Body.Len() != 0 || w.Header().Get("Content-Encoding") != c.encoding ||
			c.size != "" && w.Header().Get("Content-Length") != c.size {
			t.Errorf("HEAD with Accept-Encoding %q: status %d, %d body bytes, Content-Encoding %q, Content-Length %q; want 200, 0, %q, %q",
				c.accept, w.Code, w.Body.Len(), w.Header().Get("Content-Encoding"), w.Header().Get("Content-Length"), c.encoding, c.size)
		}
	}
}

type countedFS struct {
	fs.FS
	opened atomic.Int64
}

func (c *countedFS) Open(name string) (fs.File, error) {
	f, err := c.FS.Open(name)
	if info, statErr := fs.Stat(c.FS, name); statErr == nil && !info.IsDir() {
		c.opened.Add(1)
	}
	return f, err
}

func TestReadsNoFileUntilOneIsAskedFor(t *testing.T) {
	assets := &countedFS{FS: built}
	h := Handler(assets, nil)
	if n := assets.opened.Load(); n != 0 {
		t.Errorf("making the handler opened %d files, want none", n)
	}
	if w := serve(t, h, "GET", "/panel/"); w.Code != http.StatusOK || assets.opened.Load() == 0 {
		t.Errorf("GET /panel/: status %d with %d files opened, want 200 from the file", w.Code, assets.opened.Load())
	}
}
