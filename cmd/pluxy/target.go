package main

import (
	"cmp"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/stdotwork/pluxy/internal/core"
	"github.com/stdotwork/pluxy/internal/home"
	"github.com/stdotwork/pluxy/internal/httptransport"
	"github.com/stdotwork/pluxy/internal/private"
	"github.com/stdotwork/pluxy/internal/server"
	"github.com/stdotwork/pluxy/management"
	"github.com/stdotwork/pluxy/sdk/bounded"
)

type target struct {
	url, key         string
	http             *http.Client
	urlFrom, keyFrom string
	config           string
	configFrom       configSource
	noKey            string
	notStarted       bool
}

type noConfigError struct {
	path string
	msg  string
}

func (e noConfigError) Error() string { return e.msg }

type configSource int

const (
	fromFlag configSource = iota + 1
	fromHome
	fromApp
)

const fromConfig = "config"

const fromLocal = "local"

type where struct {
	command          commandWords
	configFlag       string
	urlFlag, keyFlag string
	urlSet, keySet   bool
	getenv           func(string) string
	local            bool
	useApp           bool
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return !errors.Is(err, fs.ErrNotExist)
}

func defaultConfig(getenv func(string) string) (path string, src configSource, err error) {
	p, err := home.Config(getenv)
	return p, fromHome, err
}

const (
	maxFolderConfig = 1 << 20
	schemeWait      = 2 * time.Second
)

func ignoredFolderConfig(used string) string {
	link, err := os.Lstat(home.ConfigName)
	if err != nil || !link.Mode().IsRegular() || link.Size() > maxFolderConfig {
		return ""
	}
	if u, err := os.Stat(used); err == nil && os.SameFile(link, u) {
		return ""
	}
	f, err := openNoFollow(home.ConfigName)
	if err != nil {
		return ""
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil || !fi.Mode().IsRegular() || !os.SameFile(link, fi) {
		return ""
	}
	b, err := bounded.ReadAll(f, maxFolderConfig)
	if err != nil || !server.HasConfigKey(b) {
		return ""
	}
	return absPath(home.ConfigName)
}

func findCore(w where) (target, error) {
	if w.urlSet && w.urlFlag == "" {
		return target{}, usageError{"--url is empty: give core's address, or leave --url out to use PLUXY_URL or the config"}
	}
	if w.keySet && w.keyFlag == "" {
		return target{}, usageError{"--key is empty: give the management key, or leave --key out to use PLUXY_MANAGEMENT_KEY or the config"}
	}
	t := target{http: &http.Client{Transport: httptransport.Default, Timeout: 2 * time.Minute}}
	t.url, t.urlFrom = firstSet(w.urlFlag, "--url", w.getenv("PLUXY_URL"), "PLUXY_URL")
	t.key, t.keyFrom = firstSet(w.keyFlag, "--key", w.getenv("PLUXY_MANAGEMENT_KEY"), "PLUXY_MANAGEMENT_KEY")
	if t.url != "" {
		u, err := url.Parse(t.url)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return target{}, usageError{fmt.Sprintf("--url %q must start with http:// or https://, such as http://127.0.0.1:7589", t.url)}
		}
	}
	needURL := t.url == "" && !w.local
	if !needURL && t.key != "" {
		return t, nil
	}
	path, src, err := pickConfig(w)
	if err != nil {
		if needURL || w.local {
			return t, err
		}
		return t, nil
	}
	t.config, t.configFrom = path, src
	cfg, err := server.LoadConfig(path)
	if err != nil {
		switch {
		case !needURL && !w.local:
			return t, nil
		case errors.Is(err, os.ErrNotExist) && w.local:
			return t, notFoundError{fmt.Sprintf("no management key: none was given with --key or PLUXY_MANAGEMENT_KEY, and there is no config file at %s. Check the --config path, or pass --key", path)}
		case errors.Is(err, os.ErrNotExist):
			return t, noConfigError{path, fmt.Sprintf("no config file at %s. Check the --config path, run pluxy init -config %s, or pass --url and --key", path, path)}
		}
		return t, core.ScrubConfigError(path, err)
	}
	if needURL {
		_, port, err := net.SplitHostPort(cfg.Listen)
		if err != nil {
			return t, fmt.Errorf("config %s: listen %q: %w", path, cfg.Listen, err)
		}
		if port == "0" {
			return t, fmt.Errorf("config %s listens on port 0, a port core picks at start: pass --url with the address core printed", path)
		}
		if t.url, err = server.LocalURL(cfg.Listen, cfg.TLS.Enable); err != nil {
			return t, err
		}
		t.urlFrom = fromConfig
	}
	if t.key == "" {
		dial := t.url
		if dial == "" {
			dial, _ = server.LocalURL(cfg.Listen, cfg.TLS.Enable)
		}
		t.useConfigKey(path, cfg.ManagementKey, dial)
	}
	if !needURL {
		return t, nil
	}
	if cfg.TLS.Cert != "" {
		if pool, err := x509.SystemCertPool(); err == nil {
			cert := cfg.TLS.Cert
			if !filepath.IsAbs(cert) {
				cert = filepath.Join(filepath.Dir(path), cert)
			}
			if pem, err := private.ReadFile(cert); err == nil && pool.AppendCertsFromPEM(pem) {
				tr := &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool}}
				if lt, ok := t.http.Transport.(*localKeyTransport); ok {
					lt.base = tr
				} else {
					t.http.Transport = tr
				}
				t.url = t.servedURL()
			}
		}
	}
	return t, nil
}

func (t target) servedURL() string {
	scheme, address, _ := strings.Cut(t.url, "://")
	if !onThisComputer(t.url) {
		return t.url
	}
	ask := &http.Client{Transport: t.http.Transport, Timeout: schemeWait}
	resp, err := ask.Get(t.url + "/healthz")
	if err == nil {
		resp.Body.Close()
	}
	switch {
	case errors.Is(err, http.ErrSchemeMismatch) && coreAnswersPlain(ask, address, t.config):
		return "http://" + address
	case err == nil && scheme == "http" && resp.StatusCode == http.StatusBadRequest:
		return "https://" + address
	}
	return t.url
}

func coreAnswersPlain(ask *http.Client, address, config string) bool {
	key, err := readLocalKey(core.LocalKeyPath(config))
	if err != nil {
		return false
	}
	r, err := http.NewRequest(http.MethodGet, "http://"+address+"/healthz", nil)
	if err != nil {
		return false
	}
	proven := core.AskForLocalProof(r)
	resp, err := ask.Do(r)
	if err != nil {
		return false
	}
	resp.Body.Close()
	return proven(resp, key)
}

func (t *target) useConfigKey(config, stored, dial string) {
	hashed := server.IsKeyHash(stored)
	if !onThisComputer(dial) {
		which := "its management_key"
		if hashed {
			which = "core's local key beside it, as the config keeps only a hash of the key"
		}
		var b strings.Builder
		fmt.Fprintf(&b, "no management key for the core at %s: pluxy sends a key from the config %s (here %s) only to a core on this computer, "+
			"at a loopback address, localhost or an IP address of this computer",
			cmp.Or(dial, "the address its listen names"), absPath(config), which)
		if name, byIP := hostName(dial); name != "" {
			fmt.Fprintf(&b, "; %s is a name, which pluxy does not look up. For a core on this computer, pass --url with its IP address, such as %s", name, byIP)
		}
		b.WriteString(". For a core on another computer, give its key with --key or PLUXY_MANAGEMENT_KEY (pluxy key rotate-management --show-key on core's computer makes one)")
		t.noKey = b.String()
		return
	}
	if hashed {
		t.useLocalKey(config)
		return
	}
	t.key, t.keyFrom = stored, fromConfig
	t.http.Transport = withoutProxy(t.http.Transport)
}

func hostName(rawURL string) (name, byIP string) {
	u, err := url.Parse(rawURL)
	if err != nil || u.Hostname() == "" {
		return "", ""
	}
	if _, err := netip.ParseAddr(u.Hostname()); err == nil {
		return "", ""
	}
	name, port := u.Hostname(), u.Port()
	u.User = nil
	u.Host = "127.0.0.1"
	if port != "" {
		u.Host = net.JoinHostPort("127.0.0.1", port)
	}
	return name, u.String()
}

func (t *target) useLocalKey(config string) {
	path := core.LocalKeyPath(config)
	key, err := readLocalKey(path)
	var refused refusedKeyFile
	switch {
	case errors.As(err, &refused):
		t.noKey = fmt.Sprintf("no management key for the core of %s: its config keeps only a hash of the key, and core's local key, %s, is refused: %s. "+
			"Core writes that file at each start, readable and writable by your user only: remove it and %s, "+
			"or give a key with --key or PLUXY_MANAGEMENT_KEY (pluxy key rotate-management --show-key on core's computer makes one)",
			absPath(config), path, refused.why, t.restartHint(config))
		return
	case err != nil:
		t.notStarted = errors.Is(err, fs.ErrNotExist)
		t.noKey = fmt.Sprintf("no management key for the core of %s: its config keeps only a hash of the key, and core's local key, %s, is not there (%v). "+
			"Core is not running on this config, or has not started since this version of pluxy: %s, "+
			"or give a key with --key or PLUXY_MANAGEMENT_KEY (pluxy key rotate-management --show-key on core's computer makes one)",
			absPath(config), path, localKeyProblem(err), t.startHint(config))
		return
	}
	t.key, t.keyFrom = key, fromLocal
	t.http.Transport = &localKeyTransport{base: withoutProxy(t.http.Transport), path: path, first: key}
}

func withoutProxy(rt http.RoundTripper) http.RoundTripper {
	if rt == nil {
		rt = http.DefaultTransport
	}
	tr, ok := rt.(*http.Transport)
	if !ok {
		return rt
	}
	tr = tr.Clone()
	tr.Proxy = nil
	return tr
}

func (t target) startHint(config string) string {
	if t.configFrom == fromApp {
		return "start the desktop app, which runs it (or, without the app: pluxy serve -config " + quoteArg(config) + ")"
	}
	return "start it (pluxy serve -config " + quoteArg(config) + ")"
}

func (t target) restartHint(config string) string {
	if t.configFrom == fromApp {
		return "restart the desktop app, which runs that core (or, without the app: pluxy serve -config " + quoteArg(config) + ")"
	}
	return "start core again (pluxy serve -config " + quoteArg(config) + ")"
}

func (t target) usingAppNotice() string {
	return fmt.Sprintf("using the desktop app's pluxy at %s (%s), as this terminal's pluxy home has no config; pass --config, --url or PLUXY_URL to call another", dash(t.url), t.config)
}

func (t target) missingKey() error {
	if t.key == "" && t.noKey != "" {
		return notFoundError{t.noKey}
	}
	return nil
}

func localKeyProblem(err error) string {
	if errors.Is(err, fs.ErrNotExist) {
		return "no such file"
	}
	return err.Error()
}

const maxLocalKey = 256

type refusedKeyFile struct{ why string }

func (r refusedKeyFile) Error() string { return r.why }

func readLocalKey(path string) (string, error) {
	link, err := os.Lstat(path)
	switch {
	case err != nil:
		return "", err
	case link.Mode()&fs.ModeSymlink != 0:
		return "", refusedKeyFile{"it is a symbolic link"}
	case !link.Mode().IsRegular():
		return "", refusedKeyFile{"it is not a regular file"}
	}
	f, err := openNoFollow(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return "", err
	}
	if !fi.Mode().IsRegular() || !os.SameFile(link, fi) {
		return "", refusedKeyFile{"it was replaced while it was being read"}
	}
	if why := notPrivate(fi); why != "" {
		return "", refusedKeyFile{why}
	}
	b, err := bounded.ReadAll(f, maxLocalKey)
	if errors.Is(err, bounded.ErrTooLarge) {
		return "", refusedKeyFile{fmt.Sprintf("it is larger than %d bytes", maxLocalKey)}
	}
	if err != nil {
		return "", err
	}
	key := strings.TrimSpace(string(b))
	if key == "" {
		return "", errors.New("the file is empty")
	}
	return key, nil
}

type localKeyTransport struct {
	base  http.RoundTripper
	path  string
	first string
	mu    sync.Mutex
	key   string
}

func (l *localKeyTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	base := l.base
	if req.Header.Get("Authorization") != "Bearer "+l.first {
		return base.RoundTrip(req)
	}
	l.mu.Lock()
	sent := cmp.Or(l.key, l.first)
	l.mu.Unlock()
	resp, err := base.RoundTrip(withKey(req, sent))
	if err != nil || resp.StatusCode != http.StatusUnauthorized || req.Body != nil && req.GetBody == nil {
		return resp, err
	}
	fresh, ferr := readLocalKey(l.path)
	if ferr != nil || fresh == sent {
		return resp, err
	}
	retry := withKey(req, fresh)
	if req.GetBody != nil {
		body, berr := req.GetBody()
		if berr != nil {
			return resp, err
		}
		retry.Body = body
	}
	resp.Body.Close()
	l.mu.Lock()
	l.key = fresh
	l.mu.Unlock()
	return base.RoundTrip(retry)
}

func withKey(req *http.Request, key string) *http.Request {
	r := req.Clone(req.Context())
	r.Header.Set("Authorization", "Bearer "+key)
	return r
}

func firstSet(a, aName, b, bName string) (string, string) {
	switch {
	case a != "":
		return a, aName
	case b != "":
		return b, bName
	}
	return "", ""
}

func pickConfig(w where) (string, configSource, error) {
	if w.configFlag != "" {
		return w.configFlag, fromFlag, nil
	}
	path, src, err := defaultConfig(w.getenv)
	if err == nil && exists(path) {
		return path, src, nil
	}
	other := "--url and --key"
	if w.local {
		other = "--key"
	}
	app, aerr := home.AppCoreConfig(w.getenv)
	if err == nil && w.useApp && !w.local && aerr == nil && w.getenv(home.Env) == "" && exists(app) {
		return app, fromApp, nil
	}
	if err == nil && !w.local && aerr == nil && exists(app) {
		msg := fmt.Sprintf("no core to call: pluxy's home for this terminal, %s, has no pluxy (it holds no %s). "+
			"The desktop app runs a pluxy of its own; to call it, run: %s. "+
			"To start that pluxy while the app does not run it: pluxy serve -config %s. "+
			"To make a separate pluxy in this terminal's home instead: pluxy init; or pass --config <file>, or %s",
			filepath.Dir(path), filepath.Base(path), withConfig(w.command, app), quoteArg(app), other)
		if ignored := ignoredFolderConfig(path); ignored != "" {
			msg += fmt.Sprintf(". %s, in this folder, is not used unless you pass --config config.json", ignored)
		}
		return "", 0, noConfigError{path, msg}
	}
	var b strings.Builder
	if w.local {
		b.WriteString("no management key: none was given with --key or PLUXY_MANAGEMENT_KEY, and ")
	} else {
		b.WriteString("no core to call: ")
	}
	if err != nil {
		fmt.Fprintf(&b, "pluxy's home cannot be found (%v)", err)
	} else {
		fmt.Fprintf(&b, "there is no config in pluxy's home, %s", path)
		if w.getenv(home.Env) != "" {
			fmt.Fprintf(&b, " (from %s)", home.Env)
		}
	}
	if ignored := ignoredFolderConfig(path); ignored != "" {
		fmt.Fprintf(&b, "; %s, in this folder, is not used unless you pass --config config.json", ignored)
	}
	if aerr != nil || !exists(app) {
		if w.local {
			fmt.Fprintf(&b, ". Start pluxy with pluxy serve, which writes its first config in pluxy's home (pluxy init writes it without starting), or pass --config <file>, or %s", other)
		} else {
			fmt.Fprintf(&b, ". pluxy setup starts pluxy on this computer and sets it up; or start it with pluxy serve, which writes its first config in pluxy's home (pluxy init writes it without starting), or pass --config <file>, or %s", other)
		}
	} else {
		fmt.Fprintf(&b, ". The desktop app keeps its own core's config at %s: pass --config %s to use that core "+
			"(to start it while the app does not run it: pluxy serve -config %s). "+
			"To make a new, separate pluxy in pluxy's home, run pluxy init; or pass --config <file>, or %s", app, quoteArg(app), quoteArg(app), other)
	}
	if w.local {
		return "", 0, notFoundError{b.String()}
	}
	return "", 0, noConfigError{path, b.String()}
}

type commandWords struct {
	words string
	args  []string
}

func commandLine(cmd *command, pos []string) commandWords {
	if cmd.words == "link switch" || cmd.words == "link" && slices.ContainsFunc(pos, func(arg string) bool {
		return strings.Contains(arg, management.JoinCodePrefix)
	}) {
		return commandWords{words: cmd.words, args: []string{"-"}}
	}
	fixed := pos
	if cmd.verbatimAfter > 0 && len(pos) > cmd.verbatimAfter {
		fixed = pos[:cmd.verbatimAfter]
	}
	args := make([]string, 0, len(pos)+1)
	if slices.ContainsFunc(fixed, func(a string) bool { return strings.HasPrefix(a, "-") }) {
		args = append(args, "--")
	}
	return commandWords{words: cmd.words, args: append(args, pos...)}
}

func withConfig(command commandWords, config string) string {
	if command.words == "" {
		return "the same command with --config " + quoteArg(config)
	}
	line := "pluxy " + command.words + " --config " + quoteArg(config)
	for _, a := range command.args {
		line += " " + quoteArg(a)
	}
	return line
}

func quoteArg(s string) string {
	if strings.ContainsAny(s, " \t") {
		return `"` + s + `"`
	}
	return s
}

func (t target) startCommand() string {
	if t.config == "" || t.configFrom == fromHome {
		return "pluxy start"
	}
	return "pluxy start --config " + quoteArg(t.config)
}

func (t target) configName() string {
	switch t.configFrom {
	case fromHome:
		return t.config + " (pluxy's home)"
	case fromApp:
		return t.config + " (the desktop app's core)"
	}
	return t.config + " (--config)"
}

type verboseCore struct {
	URL     string `json:"url,omitempty"`
	URLFrom string `json:"url_from,omitempty"`
	KeyFrom string `json:"key_from,omitempty"`
	Config  string `json:"config,omitempty"`
}

func (t target) fromLabel(name string) string {
	switch name {
	case fromConfig:
		return t.configName()
	case fromLocal:
		return "core's local key, " + core.LocalKeyPath(t.config)
	}
	return name
}

func (t target) describeJSON() []byte {
	b, _ := json.Marshal(struct {
		Core verboseCore `json:"core"`
	}{Core: verboseCore{
		URL:     t.url,
		URLFrom: t.fromLabel(t.urlFrom),
		KeyFrom: t.fromLabel(t.keyFrom),
		Config:  t.config,
	}})
	return b
}

func (t target) describe() string {
	var b strings.Builder
	fmt.Fprintf(&b, "core at %s", dash(t.url))
	switch {
	case t.urlFrom == t.keyFrom && t.urlFrom != "":
		fmt.Fprintf(&b, ", its address and management key from %s", t.fromLabel(t.urlFrom))
	default:
		if t.urlFrom != "" {
			fmt.Fprintf(&b, ", its address from %s", t.fromLabel(t.urlFrom))
		}
		if t.keyFrom != "" {
			fmt.Fprintf(&b, ", its management key from %s", t.fromLabel(t.keyFrom))
		} else {
			b.WriteString(", with no management key")
		}
	}
	if t.configFrom == fromHome && (t.urlFrom == fromConfig || t.keyFrom == fromConfig || t.keyFrom == fromLocal) {
		if ignored := ignoredFolderConfig(t.config); ignored != "" {
			fmt.Fprintf(&b, "; %s, in this folder, was not read: pass --config config.json to use it", ignored)
		}
	}
	return b.String()
}
