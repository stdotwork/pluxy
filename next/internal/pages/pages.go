package pages

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"os"
	"path"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// it goes into the policy, so nothing that could end a source expression.
var hostHeader = regexp.MustCompile(`^[A-Za-z0-9.:\[\]-]{1,255}$`)

type Folder struct {
	Dir   string
	Files map[string]string
}

const maxFile = 32 << 20

const errorCSP = "sandbox; default-src 'none'"

type Lookup func(id, fp string) (Folder, bool)

func FingerprintKey(fingerprint string) string {
	k := strings.TrimPrefix(fingerprint, "sha256:")
	if len(k) > 16 {
		k = k[:16]
	}
	return k
}

func Path(id, fingerprint, file string) string {
	return "/" + id + "/" + FingerprintKey(fingerprint) + "/" + file
}

var types = map[string]string{
	".html":  "text/html; charset=utf-8",
	".js":    "text/javascript; charset=utf-8",
	".mjs":   "text/javascript; charset=utf-8",
	".css":   "text/css; charset=utf-8",
	".json":  "application/json",
	".svg":   "image/svg+xml",
	".png":   "image/png",
	".jpg":   "image/jpeg",
	".jpeg":  "image/jpeg",
	".gif":   "image/gif",
	".webp":  "image/webp",
	".ico":   "image/x-icon",
	".woff":  "font/woff",
	".woff2": "font/woff2",
	".txt":   "text/plain; charset=utf-8",
}

func CSP(folder string) string {
	return "sandbox allow-scripts; default-src 'none'; script-src " + folder + "; style-src " + folder +
		"; img-src " + folder + " data: blob:; font-src " + folder + " data:; media-src " + folder +
		" data: blob:; connect-src 'none'; frame-src 'none'; worker-src 'none'; manifest-src 'none'; " +
		"form-action 'none'; base-uri 'none'"
}

func Handler(lookup Lookup) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", errorCSP)
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Cache-Control", "no-store")
		if !hostHeader.MatchString(r.Host) {
			http.NotFound(w, r)
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			h.Set("Allow", "GET, HEAD")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		parts := strings.SplitN(strings.TrimPrefix(r.URL.Path, "/"), "/", 4)
		if len(parts) != 4 || parts[3] == "" {
			http.NotFound(w, r)
			return
		}
		id, fp, file := parts[0]+"/"+parts[1], parts[2], parts[3]
		kind, ok := types[strings.ToLower(path.Ext(file))]
		if !ok || !fs.ValidPath(file) {
			http.NotFound(w, r)
			return
		}
		folder, ok := lookup(id, fp)
		if !ok {
			http.NotFound(w, r)
			return
		}
		want, ok := folder.Files[file]
		if !ok {
			http.NotFound(w, r)
			return
		}
		body, ok := read(folder.Dir, file, want)
		if !ok {
			http.NotFound(w, r)
			return
		}
		dir := "/" + id + "/" + fp + "/"
		h.Set("Content-Security-Policy", CSP(origin(r)+dir))
		// A sandboxed page has an opaque origin, and browsers fetch its module scripts and fonts
		// with CORS.
		h.Set("Access-Control-Allow-Origin", "*")
		h.Set("Content-Type", kind)
		h.Set("Cache-Control", "no-cache")
		h.Set("ETag", `"`+want[:32]+`"`)
		http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(body))
	})
}

func read(dir, file, want string) ([]byte, bool) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, false
	}
	defer root.Close()
	f, err := root.Open(file)
	if err != nil {
		return nil, false
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxFile {
		return nil, false
	}
	body, err := io.ReadAll(io.LimitReader(f, maxFile+1))
	if err != nil || len(body) > maxFile {
		return nil, false
	}
	sum := sha256.Sum256(body)
	return body, hex.EncodeToString(sum[:]) == want
}

func origin(r *http.Request) string {
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	return scheme + "://" + r.Host
}

func hostOnly(hostport string) string {
	host := hostport
	if h, _, err := net.SplitHostPort(hostport); err == nil {
		host = h
	}
	return strings.TrimSuffix(strings.Trim(strings.ToLower(host), "[]"), ".")
}

func SameSite(a, b string) bool {
	x, y := hostOnly(a), hostOnly(b)
	if x == y {
		return true
	}
	if net.ParseIP(x) != nil || net.ParseIP(y) != nil {
		return false
	}
	tail := func(h string) string {
		parts := strings.Split(h, ".")
		if len(parts) > 2 {
			parts = parts[len(parts)-2:]
		}
		return strings.Join(parts, ".")
	}
	return tail(x) == tail(y)
}

func Origin(configured, panelHost string, port int) (string, error) {
	host := hostOnly(panelHost)
	if configured != "" {
		u, err := url.Parse(configured)
		if err != nil {
			return "", err
		}
		if SameSite(u.Hostname(), host) {
			return "", fmt.Errorf("extension_pages.url %s is on the panel's own site (%s): choose a host name under another domain", configured, host)
		}
		return configured, nil
	}
	var other string
	switch host {
	case "127.0.0.1", "::1":
		other = "localhost"
	case "localhost":
		other = "127.0.0.1"
	default:
		return "", errors.New("extension pages need extension_pages.url in core's config when core is reached by a name other than 127.0.0.1 or localhost")
	}
	return (&url.URL{Scheme: "http", Host: net.JoinHostPort(other, strconv.Itoa(port))}).String(), nil
}
