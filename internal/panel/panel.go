package panel

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"errors"
	"io"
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
	"connect-src 'self'; manifest-src 'self'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'"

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
	assets fs.FS
	name   string
	kind   string
	cache  string

	once       sync.Once
	etag       string
	plain      func() ([]byte, error)
	zipped     []byte
	zippedETag string
	err        error
}

func (f *file) open() (io.ReadSeekCloser, error) {
	opened, err := f.assets.Open(f.name)
	if err != nil {
		return nil, err
	}
	body, ok := opened.(io.ReadSeekCloser)
	if !ok {
		opened.Close()
		return nil, errors.ErrUnsupported
	}
	return body, nil
}

func (f *file) decompress() ([]byte, error) {
	zr, err := gzip.NewReader(bytes.NewReader(f.zipped))
	if err != nil {
		return nil, err
	}
	defer zr.Close()
	return io.ReadAll(zr)
}

func (f *file) prepare() error {
	f.once.Do(func() {
		body, err := fs.ReadFile(f.assets, f.name)
		if err != nil {
			f.err = err
			return
		}
		sum := sha256.Sum256(body)
		tag := hex.EncodeToString(sum[:12])
		f.etag = `"` + tag + `"`
		if strings.HasSuffix(f.name, ".gz") {
			f.zipped = body
			f.plain = sync.OnceValues(f.decompress)
		} else if z, ok := gzipped.Compress(body); ok {
			f.zipped = bytes.Clone(z)
		}
		if f.zipped != nil {
			f.zippedETag = `"` + tag + `-gzip"`
		}
	})
	return f.err
}

var contentHashed = regexp.MustCompile(`-[0-9a-z]{8}\.[0-9a-z]+$`)

func Handler(assets fs.FS, pagesOrigin func(*http.Request) string) http.Handler {
	files := map[string]*file{}
	_ = fs.WalkDir(assets, ".", func(stored string, d fs.DirEntry, err error) error {
		name := strings.TrimSuffix(stored, ".gz")
		if err != nil || d.IsDir() || strings.HasPrefix(path.Base(name), ".") || strings.HasSuffix(name, ".gz") {
			return nil
		}
		kind, ok := mediatype.Of(name)
		if !ok {
			kind = "application/octet-stream"
		}
		cache := "no-cache"
		if contentHashed.MatchString(path.Base(name)) {
			cache = "public, max-age=31536000, immutable"
		}
		files[name] = &file{assets: assets, name: stored, kind: kind, cache: cache}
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
		if err := f.prepare(); err != nil {
			http.Error(w, "the panel file could not be read", http.StatusInternalServerError)
			return
		}
		etag := f.etag
		var body io.ReadSeeker
		if f.zipped != nil {
			h.Add("Vary", "Accept-Encoding")
		}
		if f.zipped != nil && gzipped.Accepted(r.Header) {
			body, etag = bytes.NewReader(f.zipped), f.zippedETag
			h.Set("Content-Encoding", "gzip")
		} else if f.plain != nil {
			plain, err := f.plain()
			if err != nil {
				http.Error(w, "the panel file could not be read", http.StatusInternalServerError)
				return
			}
			body = bytes.NewReader(plain)
		} else {
			opened, err := f.open()
			if err != nil {
				http.Error(w, "the panel file could not be read", http.StatusInternalServerError)
				return
			}
			defer opened.Close()
			body = opened
		}
		h.Set("Content-Type", f.kind)
		h.Set("ETag", etag)
		h.Set("Cache-Control", f.cache)
		http.ServeContent(w, r, "", time.Time{}, body)
	})
}
