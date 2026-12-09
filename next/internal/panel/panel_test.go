package panel

import (
	"net/http"
	"net/http/httptest"
	"strings"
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

func TestAssetsAlwaysOpen(t *testing.T) {
	_ = Assets()
}
