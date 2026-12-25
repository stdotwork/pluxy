package e2e

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	mgmt "github.com/stdotwork/pluxy/management"
)

const panelCSP = "default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self' data:; font-src 'self' data:; " +
	"connect-src 'self'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'; frame-src http://localhost:"

func isPanelCSP(csp string) bool {
	port, ok := strings.CutPrefix(csp, panelCSP)
	port, slash := strings.CutSuffix(port, "/")
	return ok && slash && regexp.MustCompile(`^[0-9]+$`).MatchString(port)
}

func needPanel(t *testing.T) {
	t.Helper()
	if _, err := os.Stat(filepath.Join("..", "..", "internal", "panel", "dist", "index.html")); err == nil {
		return
	}
	if os.Getenv("PLUXY_REQUIRE_PANEL") != "" {
		t.Fatal("the panel is not built: run go generate ./internal/panel")
	}
	t.Skip("the panel is not built: run go generate ./internal/panel")
}

func get(t *testing.T, method, url string) (*http.Response, string) {
	t.Helper()
	req, err := http.NewRequest(method, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp, string(b)
}

func TestTheRootAddressOpensThePanel(t *testing.T) {
	t.Parallel()
	base := startCore(t, answeringUpstream(t), func(cfg map[string]any) { cfg["management_key"] = managementKeyHash })

	for _, method := range []string{"GET", "HEAD"} {
		resp, _ := get(t, method, base+"/")
		if resp.StatusCode != http.StatusFound || resp.Header.Get("Location") != "/panel/" {
			t.Errorf("%s /: status %d, Location %q; want 302 to /panel/", method, resp.StatusCode, resp.Header.Get("Location"))
		}
	}
	if resp, _ := get(t, "GET", base+"/?x=1"); resp.StatusCode != http.StatusFound || resp.Header.Get("Location") != "/panel/" {
		t.Errorf("GET /?x=1: status %d, Location %q; want 302 to /panel/", resp.StatusCode, resp.Header.Get("Location"))
	}
	if resp, _ := get(t, "POST", base+"/"); resp.StatusCode != http.StatusNotFound {
		t.Errorf("POST /: status %d, want 404 as before", resp.StatusCode)
	}
	if resp, _ := get(t, "GET", base+"/nothing-here"); resp.StatusCode != http.StatusNotFound {
		t.Errorf("GET /nothing-here: status %d, want 404", resp.StatusCode)
	}
}

func TestPanelIsServedWithTheManagementAPI(t *testing.T) {
	t.Parallel()
	needPanel(t)
	base := startCore(t, answeringUpstream(t), func(cfg map[string]any) { cfg["management_key"] = managementKeyHash })

	resp, _ := get(t, "GET", base+"/panel")
	if resp.StatusCode != http.StatusMovedPermanently || resp.Header.Get("Location") != "/panel/" {
		t.Fatalf("GET /panel: status %d, Location %q; want 301 to /panel/", resp.StatusCode, resp.Header.Get("Location"))
	}

	resp, page := get(t, "GET", base+"/panel/")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /panel/: status %d: %s", resp.StatusCode, page)
	}
	if csp := resp.Header.Get("Content-Security-Policy"); !isPanelCSP(csp) {
		t.Errorf("GET /panel/: Content-Security-Policy = %q, want %q<pages port>/", csp, panelCSP)
	}
	for h, want := range map[string]string{
		"Content-Type":           "text/html; charset=utf-8",
		"X-Content-Type-Options": "nosniff",
		"Referrer-Policy":        "no-referrer",
		"Cache-Control":          "no-cache",
	} {
		if got := resp.Header.Get(h); got != want {
			t.Errorf("GET /panel/: %s = %q, want %q", h, got, want)
		}
	}

	assets := regexp.MustCompile(`(?:src|href)="(/panel/[^"]+)"`).FindAllStringSubmatch(page, -1)
	var js, css, font, icon bool
	fonts := regexp.MustCompile(`url\("?(/panel/[^")]+)"?\)`)
	for i := 0; i < len(assets); i++ {
		m := assets[i]
		resp, body := get(t, "GET", base+m[1])
		if resp.StatusCode != http.StatusOK {
			t.Errorf("GET %s: status %d", m[1], resp.StatusCode)
			continue
		}
		if !isPanelCSP(resp.Header.Get("Content-Security-Policy")) || resp.Header.Get("X-Content-Type-Options") != "nosniff" {
			t.Errorf("GET %s: missing the panel's security headers: %v", m[1], resp.Header)
		}
		if got := resp.Header.Get("Cache-Control"); got != "public, max-age=31536000, immutable" {
			t.Errorf("GET %s: Cache-Control %q; the page must load only content-hashed names, which are cached for a year", m[1], got)
		}
		switch ct := resp.Header.Get("Content-Type"); {
		case strings.HasSuffix(m[1], ".js"):
			js = ct == "text/javascript; charset=utf-8"
		case strings.HasSuffix(m[1], ".css"):
			css = ct == "text/css; charset=utf-8"
			assets = append(assets, fonts.FindAllStringSubmatch(body, -1)...)
		case strings.HasSuffix(m[1], ".woff2"):
			font = ct == "font/woff2"
		case strings.HasSuffix(m[1], ".svg"):
			icon = ct == "image/svg+xml" && strings.Contains(page, `<link rel="icon" href="`+m[1]+`"`)
		}
		if strings.Contains(body, managementKey) {
			t.Errorf("GET %s: the asset holds the management key", m[1])
		}
	}
	if !js || !css {
		t.Errorf("the page loads no script (%v) or no stylesheet (%v) served with its type: %s", js, css, page)
	}
	if !font {
		t.Error("the stylesheet loads no font file served as font/woff2")
	}
	if !icon {
		t.Errorf("the page links no SVG icon served as image/svg+xml: %s", page)
	}

	if resp, _ := get(t, "POST", base+"/panel/"); resp.StatusCode != http.StatusMethodNotAllowed {
		t.Errorf("POST /panel/: status %d, want 405", resp.StatusCode)
	}
	if resp, _ := get(t, "GET", base+"/panel/missing.js"); resp.StatusCode != http.StatusNotFound {
		t.Errorf("GET /panel/missing.js: status %d, want 404", resp.StatusCode)
	}
	if resp, _ := get(t, "GET", base+"/panelx"); resp.StatusCode != http.StatusNotFound {
		t.Errorf("GET /panelx: status %d, want 404", resp.StatusCode)
	}
}

func gzipGet(t *testing.T, url, acceptEncoding string) (*http.Response, []byte) {
	t.Helper()
	req, err := http.NewRequest("GET", url, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+managementKey)
	if acceptEncoding != "" {
		req.Header.Set("Accept-Encoding", acceptEncoding)
	}
	resp, err := (&http.Transport{}).RoundTrip(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp, b
}

func gunzipped(t *testing.T, what string, b []byte) []byte {
	t.Helper()
	zr, err := gzip.NewReader(bytes.NewReader(b))
	if err != nil {
		t.Fatalf("%s: not gzip: %v", what, err)
	}
	out, err := io.ReadAll(zr)
	if err != nil {
		t.Fatalf("%s: broken gzip: %v", what, err)
	}
	return out
}

func TestPanelAndManagementRepliesAreGzippedForClientsThatAcceptIt(t *testing.T) {
	t.Parallel()
	needPanel(t)
	base := startCore(t, answeringUpstream(t), func(cfg map[string]any) { cfg["management_key"] = managementKeyHash })

	_, page := get(t, "GET", base+"/panel/")
	script := regexp.MustCompile(`src="(/panel/[^"]+\.js)"`).FindStringSubmatch(page)
	if script == nil {
		t.Fatalf("the page loads no script: %s", page)
	}
	index := base + "/v0/management/"
	for _, url := range []string{base + script[1], index} {
		plainResp, plain := gzipGet(t, url, "")
		zippedResp, zipped := gzipGet(t, url, "gzip, deflate, br")
		if plainResp.StatusCode != http.StatusOK || zippedResp.StatusCode != http.StatusOK {
			t.Fatalf("GET %s: status %d without gzip, %d with", url, plainResp.StatusCode, zippedResp.StatusCode)
		}
		if ce := plainResp.Header.Get("Content-Encoding"); ce != "" {
			t.Errorf("GET %s without Accept-Encoding: Content-Encoding %q", url, ce)
		}
		if zippedResp.Header.Get("Content-Encoding") != "gzip" || zippedResp.Header.Get("Vary") != "Accept-Encoding" {
			t.Errorf("GET %s with gzip: Content-Encoding %q, Vary %q; want gzip, Accept-Encoding", url,
				zippedResp.Header.Get("Content-Encoding"), zippedResp.Header.Get("Vary"))
			continue
		}
		if len(zipped)*2 > len(plain) {
			t.Errorf("GET %s: %d gzip bytes for %d plain ones", url, len(zipped), len(plain))
		}
		if !bytes.Equal(gunzipped(t, url, zipped), plain) {
			t.Errorf("GET %s: the gzip reply does not decode to the plain one", url)
		}
	}

	var reply mgmt.IndexReply
	if _, err := (&mgmt.Client{URL: base, Key: managementKey}).Call(context.Background(), http.MethodGet, "/", nil, nil, &reply); err != nil || len(reply.Routes) == 0 {
		t.Errorf("the Go management client reads the index: %v, %d routes", err, len(reply.Routes))
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "GET", base+"/v0/management/events", nil)
	req.Header.Set("Authorization", "Bearer "+managementKey)
	req.Header.Set("Accept-Encoding", "gzip")
	resp, err := (&http.Transport{}).RoundTrip(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.Header.Get("Content-Type") != "text/event-stream" || resp.Header.Get("Content-Encoding") != "" {
		t.Errorf("GET /events with gzip: Content-Type %q, Content-Encoding %q; want an uncompressed event stream",
			resp.Header.Get("Content-Type"), resp.Header.Get("Content-Encoding"))
	}
	frame, err := bufio.NewReader(resp.Body).ReadString('\n')
	if err != nil || frame != "id: 0\n" {
		t.Errorf("GET /events with gzip: first line %q, %v; want the ready frame while the stream stays open", frame, err)
	}
}
