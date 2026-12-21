package panel

import (
	"bytes"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"io/fs"
	"net/http"
	"path"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/stdotwork/pluxy/internal/gzipped"
	"github.com/stdotwork/pluxy/internal/mediatype"
)

//go:generate bun install --cwd ../../ui --frozen-lockfile
//go:generate bun run --cwd ../../ui build

//go:embed all:dist
var dist embed.FS

const Prefix = "/panel/"

const CSP = "default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self' data:; font-src 'self' data:; " +
	"connect-src 'self'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'"

func CSPWithPages(origin string) string {
	if origin == "" {
		return CSP
	}
	return CSP + "; frame-src " + origin + "/"
}

const NotBuilt = "This core was built without its panel. Build the panel with go generate ./internal/panel, then build core again.\n"

func Assets() fs.FS {
	sub, err := fs.Sub(dist, "dist")
	if err != nil {
		panic(err)
	}
	return sub
}

func Built(assets fs.FS) bool {
	_, err := fs.Stat(assets, "index.html")
	return err == nil
}

type file struct {
	body  []byte
	etag  string
	kind  string
	cache string
	gzip  *gzipCopy
}

type gzipCopy struct {
	once sync.Once
	body []byte
	etag string
}

func (f file) gzipped() ([]byte, string) {
	if f.gzip == nil {
		return nil, ""
	}
	f.gzip.once.Do(func() {
		if z, ok := gzipped.Compress(f.body); ok {
			f.gzip.body, f.gzip.etag = z, strings.TrimSuffix(f.etag, `"`)+`-gzip"`
		}
	})
	return f.gzip.body, f.gzip.etag
}

var contentHashed = regexp.MustCompile(`-[0-9a-z]{8}\.[0-9a-z]+$`)

func Handler(assets fs.FS, pagesOrigin func(*http.Request) string) http.Handler {
	files := map[string]file{}
	_ = fs.WalkDir(assets, ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || strings.HasPrefix(path.Base(name), ".") {
			return nil
		}
		body, err := fs.ReadFile(assets, name)
		if err != nil {
			return nil
		}
		kind, ok := mediatype.Of(name)
		if !ok {
			kind = "application/octet-stream"
		}
		sum := sha256.Sum256(body)
		cache := "no-cache"
		if contentHashed.MatchString(path.Base(name)) {
			cache = "public, max-age=31536000, immutable"
		}
		f := file{body: body, etag: `"` + hex.EncodeToString(sum[:12]) + `"`, kind: kind, cache: cache}
		if len(body) >= gzipped.MinSize {
			f.gzip = &gzipCopy{}
		}
		files[name] = f
		return nil
	})
	_, built := files["index.html"]

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if r.URL.Path == strings.TrimSuffix(Prefix, "/") {
			http.Redirect(w, r, Prefix, http.StatusMovedPermanently)
			return
		}
		h := w.Header()
		origin := ""
		if pagesOrigin != nil {
			origin = pagesOrigin(r)
		}
		h.Set("Content-Security-Policy", CSPWithPages(origin))
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Cross-Origin-Resource-Policy", "same-origin")
		if !built {
			h.Set("Cache-Control", "no-store")
			http.Error(w, NotBuilt, http.StatusServiceUnavailable)
			return
		}
		name, ok := strings.CutPrefix(r.URL.Path, Prefix)
		if !ok {
			http.NotFound(w, r)
			return
		}
		if name == "" {
			name = "index.html"
		}
		f, ok := files[name]
		if !ok {
			http.NotFound(w, r)
			return
		}
		body, etag := f.body, f.etag
		if zipped, zippedETag := f.gzipped(); zipped != nil {
			h.Add("Vary", "Accept-Encoding")
			if gzipped.Accepted(r.Header) {
				body, etag = zipped, zippedETag
				h.Set("Content-Encoding", "gzip")
			}
		}
		h.Set("Content-Type", f.kind)
		h.Set("ETag", etag)
		h.Set("Cache-Control", f.cache)
		http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(body))
	})
}
