package selfupdate

import (
	"archive/tar"
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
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
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/stdotwork/pluxy/next/bounded"
	"github.com/stdotwork/pluxy/next/internal/packages"
	"github.com/stdotwork/pluxy/next/internal/private"
	"github.com/stdotwork/pluxy/next/internal/thismachine"
)

var (
	Site       = "https://github.com/stdotwork/pluxy"
	ReleaseKey = ""
)

const (
	TagPrefix       = "next-v"
	SumsName        = "SHA256SUMS"
	maxSums         = 64 << 10
	maxSignature    = 4 << 10
	maxArchive      = 1 << 30
	maxUnpacked     = 2 << 30
	maxEntries      = 100000
	CheckTimeout    = 30 * time.Second
	DownloadTimeout = 30 * time.Minute
	versionTimeout  = 30 * time.Second
)

var (
	ErrNoKey     = &RefusedError{"this build of pluxy holds no release key, so it cannot check a release's signature and installs nothing"}
	ErrNoRelease = errors.New("no pluxy release is marked latest yet")
)

type RefusedError struct{ Why string }

func (e *RefusedError) Error() string { return e.Why }

type Client struct {
	HTTP     *http.Client
	Site     string
	Key      string
	Platform string
}

func NewClient() *Client {
	return &Client{Site: Site, Key: ReleaseKey, Platform: runtime.GOOS + "/" + runtime.GOARCH}
}

func (c *Client) http() *http.Client {
	if c.HTTP != nil {
		return c.HTTP
	}
	return &http.Client{CheckRedirect: c.redirect}
}

func (c *Client) redirect(req *http.Request, via []*http.Request) error {
	if len(via) >= 10 {
		return errors.New("too many redirects")
	}
	if req.URL.Scheme != "https" && !(c.plainSite() && allowedScheme(req.URL)) {
		return fmt.Errorf("a download was redirected to %s, which is not https", req.URL.Redacted())
	}
	return nil
}

func (c *Client) plainSite() bool {
	u, err := c.site()
	return err == nil && u.Scheme == "http"
}

func allowedScheme(u *url.URL) bool {
	if u.Scheme == "https" {
		return true
	}
	if u.Scheme != "http" {
		return false
	}
	return net.ParseIP(u.Hostname()) != nil && thismachine.IsLoopback(u.Hostname())
}

func (c *Client) site() (*url.URL, error) {
	u, err := url.Parse(strings.TrimSuffix(c.Site, "/"))
	if err != nil || u.Host == "" || !allowedScheme(u) {
		return nil, fmt.Errorf("the release site %q is not an https:// address", c.Site)
	}
	return u, nil
}

func ArchiveName(version, platform string) string {
	return "pluxy-" + version + "-" + strings.ReplaceAll(platform, "/", "-") + ".tar.gz"
}

func (c *Client) Latest(ctx context.Context) (string, error) {
	site, err := c.site()
	if err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(ctx, CheckTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, site.String()+"/releases/latest", nil)
	if err != nil {
		return "", err
	}
	client := *c.http()
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("asking which release is the latest: %w", err)
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
	if resp.StatusCode < 300 || resp.StatusCode >= 400 {
		if resp.StatusCode == http.StatusNotFound {
			return "", ErrNoRelease
		}
		return "", fmt.Errorf("asking which release is the latest: %s answered %s", site.Host, resp.Status)
	}
	loc, err := resp.Location()
	if err != nil {
		return "", fmt.Errorf("asking which release is the latest: %w", err)
	}
	tag := path.Base(loc.Path)
	if path.Base(path.Dir(loc.Path)) != "tag" || !strings.HasPrefix(tag, TagPrefix) {
		return "", ErrNoRelease
	}
	v := strings.TrimPrefix(tag, TagPrefix)
	if !ReleaseVersion(v) {
		return "", fmt.Errorf("the latest release is tagged %q, which does not name a version", tag)
	}
	return v, nil
}

type Release struct {
	Version string
	Archive string
	SHA256  string
	url     string
}

func (c *Client) download(version, name string) (string, error) {
	site, err := c.site()
	if err != nil {
		return "", err
	}
	return site.String() + "/releases/download/" + TagPrefix + version + "/" + name, nil
}

func (c *Client) Release(ctx context.Context, version string) (*Release, error) {
	if c.Key == "" {
		return nil, ErrNoKey
	}
	key, err := packages.ParsePublicKey("pluxy-release", c.Key)
	if err != nil {
		return nil, fmt.Errorf("the release key built into pluxy: %w", err)
	}
	ctx, cancel := context.WithTimeout(ctx, CheckTimeout)
	defer cancel()
	sumsURL, err := c.download(version, SumsName)
	if err != nil {
		return nil, err
	}
	sums, err := c.fetch(ctx, sumsURL, maxSums)
	if err != nil {
		return nil, err
	}
	sig, err := c.fetch(ctx, sumsURL+packages.SignatureSuffix, maxSignature)
	var status *statusError
	if errors.As(err, &status) && status.code == http.StatusNotFound {
		return nil, &RefusedError{fmt.Sprintf("release %s is refused: it has no %s%s, so nothing proves it is pluxy's (%v)", version, SumsName, packages.SignatureSuffix, err)}
	}
	if err != nil {
		return nil, err
	}
	if err := packages.VerifyFile(key, sums, sig, SumsName); err != nil {
		return nil, &RefusedError{fmt.Sprintf("release %s is refused: its %s is not signed by the pluxy release key: %v", version, SumsName, err)}
	}
	name := ArchiveName(version, c.Platform)
	digest, err := findSum(sums, name)
	if errors.Is(err, errNoBuild) {
		return nil, &NoBuildError{Version: version, Platform: c.Platform}
	}
	if err != nil {
		return nil, &RefusedError{fmt.Sprintf("release %s is refused: %v", version, err)}
	}
	u, err := c.download(version, name)
	if err != nil {
		return nil, err
	}
	return &Release{Version: version, Archive: name, SHA256: digest, url: u}, nil
}

type NoBuildError struct{ Version, Platform string }

func (e *NoBuildError) Error() string {
	return fmt.Sprintf("release %s has no core download for %s", e.Version, e.Platform)
}

func findSum(sums []byte, name string) (string, error) {
	var found []string
	sc := bufio.NewScanner(bytes.NewReader(sums))
	for sc.Scan() {
		digest, file, ok := strings.Cut(sc.Text(), " ")
		if !ok {
			continue
		}
		file = strings.TrimPrefix(strings.TrimLeft(file, " "), "*")
		if file == name {
			found = append(found, strings.ToLower(digest))
		}
	}
	if err := sc.Err(); err != nil {
		return "", fmt.Errorf("its signed %s cannot be read: %w", SumsName, err)
	}
	switch {
	case len(found) == 0:
		return "", errNoBuild
	case len(found) > 1:
		return "", fmt.Errorf("its signed %s lists %s more than once", SumsName, name)
	}
	if b, err := hex.DecodeString(found[0]); err != nil || len(b) != sha256.Size {
		return "", fmt.Errorf("its signed %s lists %s with %q, which is not a SHA-256", SumsName, name, found[0])
	}
	return found[0], nil
}

var errNoBuild = errors.New("no build for this platform")

type statusError struct {
	name   string
	code   int
	status string
}

func (e *statusError) Error() string { return "downloading " + e.name + ": " + e.status }

func (c *Client) fetch(ctx context.Context, u string, limit int64) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.http().Do(req)
	if err != nil {
		return nil, fmt.Errorf("downloading %s: %w", path.Base(u), err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, &statusError{name: path.Base(u), code: resp.StatusCode, status: resp.Status}
	}
	body, err := bounded.ReadAll(resp.Body, limit)
	if err != nil {
		return nil, fmt.Errorf("downloading %s: %w", path.Base(u), err)
	}
	return body, nil
}

func (c *Client) Download(ctx context.Context, r *Release, into string) error {
	ctx, cancel := context.WithTimeout(ctx, DownloadTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, r.url, nil)
	if err != nil {
		return err
	}
	resp, err := c.http().Do(req)
	if err != nil {
		return fmt.Errorf("downloading %s: %w", r.Archive, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("downloading %s: %s", r.Archive, resp.Status)
	}
	f, err := os.OpenFile(into, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(f, h), io.LimitReader(resp.Body, maxArchive+1))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	switch {
	case err != nil:
		return fmt.Errorf("downloading %s: %w", r.Archive, err)
	case n > maxArchive:
		return fmt.Errorf("%s is larger than %d bytes", r.Archive, int64(maxArchive))
	case hex.EncodeToString(h.Sum(nil)) != r.SHA256:
		return fmt.Errorf("%s does not match the SHA-256 in the signed %s: nothing was installed", r.Archive, SumsName)
	}
	return nil
}

func Unpack(archive, version, platform, into string) error {
	f, err := private.Open(archive)
	if err != nil {
		return err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return fmt.Errorf("%s is not a gzip archive: %w", filepath.Base(archive), err)
	}
	defer gz.Close()
	top := strings.TrimSuffix(ArchiveName(version, platform), ".tar.gz")
	if err := os.Mkdir(into, 0o755); err != nil {
		return err
	}
	root, err := os.OpenRoot(into)
	if err != nil {
		return err
	}
	defer root.Close()
	tr := tar.NewReader(gz)
	var total int64
	for entries := 0; ; entries++ {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return fmt.Errorf("reading the archive: %w", err)
		}
		if entries >= maxEntries {
			return fmt.Errorf("the archive holds more than %d files", maxEntries)
		}
		name := path.Clean(h.Name)
		if name == top {
			continue
		}
		rel, ok := strings.CutPrefix(name, top+"/")
		if !ok || !fs.ValidPath(rel) {
			return fmt.Errorf("the archive holds %q, outside the folder %s", h.Name, top)
		}
		switch h.Typeflag {
		case tar.TypeDir:
			if err := root.MkdirAll(rel, 0o755); err != nil {
				return err
			}
		case tar.TypeReg:
			total += h.Size
			if h.Size < 0 || total > maxUnpacked {
				return fmt.Errorf("the archive unpacks to more than %d bytes", int64(maxUnpacked))
			}
			if dir := path.Dir(rel); dir != "." {
				if err := root.MkdirAll(dir, 0o755); err != nil {
					return err
				}
			}
			mode := fs.FileMode(0o644)
			if h.Mode&0o111 != 0 {
				mode = 0o755
			}
			out, err := root.OpenFile(rel, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
			if err != nil {
				return err
			}
			n, err := io.Copy(out, io.LimitReader(tr, h.Size))
			if cerr := out.Close(); err == nil {
				err = cerr
			}
			if err == nil && n != h.Size {
				err = io.ErrUnexpectedEOF
			}
			if err != nil {
				return fmt.Errorf("unpacking %s: %w", rel, err)
			}
		default:
			return fmt.Errorf("the archive holds %q, which is not a plain file or folder", h.Name)
		}
	}
	program := ProgramName(platform)
	if info, err := root.Stat(program); err != nil || !info.Mode().IsRegular() {
		return fmt.Errorf("the archive holds no %s", program)
	}
	if info, err := root.Stat(path.Join(BundledName, "index.json")); err != nil || !info.Mode().IsRegular() {
		return fmt.Errorf("the archive holds no %s/index.json", BundledName)
	}
	return nil
}

func ProgramName(platform string) string {
	if strings.HasPrefix(platform, "windows/") {
		return "pluxy.exe"
	}
	return "pluxy"
}

func ProgramVersion(ctx context.Context, program string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, versionTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, program, "--version")
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("%s does not run on this computer: %w", program, err)
	}
	line, _, _ := strings.Cut(strings.TrimSpace(string(out)), "\n")
	rest, ok := strings.CutPrefix(line, "pluxy ")
	if !ok {
		return "", fmt.Errorf("%s says %q, not a pluxy version", program, line)
	}
	v, _, _ := strings.Cut(rest, " ")
	return v, nil
}
