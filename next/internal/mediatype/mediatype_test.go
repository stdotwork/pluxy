package mediatype

import "testing"

func TestOf(t *testing.T) {
	for name, want := range map[string]string{
		"index.html":           "text/html; charset=utf-8",
		"assets/index-ab12.js": "text/javascript; charset=utf-8",
		"page.MJS":             "text/javascript; charset=utf-8",
		"theme.CSS":            "text/css; charset=utf-8",
		"favicon.svg":          "image/svg+xml",
		"icon-16.png":          "image/png",
		"photo.JPEG":           "image/jpeg",
		"fonts/x.woff2":        "font/woff2",
		"notes.txt":            "text/plain; charset=utf-8",
	} {
		if got, ok := Of(name); !ok || got != want {
			t.Errorf("Of(%q) = %q, %v; want %q", name, got, ok, want)
		}
	}
	for _, name := range []string{"run.exe", "page.htm", "Makefile", "archive.tar.gz", "x.html.bak", ""} {
		if got, ok := Of(name); ok {
			t.Errorf("Of(%q) = %q; want no type", name, got)
		}
	}
}
