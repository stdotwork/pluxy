package corpus

import (
	"bufio"
	"cmp"
	crand "crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/stdotwork/pluxy/sdk/wirecase"
)

type Core struct {
	URL  string
	stop func()
	logs *logBuffer
}

func (c *Core) Stop() { c.stop() }

func (c *Core) Logs() string { return c.logs.String() }

type Provider struct {
	NewCore        func(upstreamURL string, models, keys []string) (extension string, accounts []any)
	CatalogModels  bool
	Aside          func(r *http.Request) (Reply, bool)
	Proto          *ProtoSchema
	TestLoginHosts bool
	PlatformAt     []string
}

var Providers = map[string]Provider{
	"openai-compatible": {
		NewCore: func(upstreamURL string, models, keys []string) (string, []any) {
			var accounts []any
			for i, k := range keys {
				id := "corpus"
				if i > 0 {
					id = fmt.Sprintf("corpus-%d", i+1)
				}
				acct := map[string]any{
					"id":         id,
					"settings":   map[string]any{"base_url": upstreamURL + "/v1"},
					"credential": map[string]any{"kind": "api_key", "api_key": k},
				}
				if len(models) > 0 {
					acct["models"] = models
				}
				accounts = append(accounts, acct)
			}
			return "openai-compatible", accounts
		},
	},
	"openai-responses": {
		NewCore: func(upstreamURL string, models, keys []string) (string, []any) {
			var accounts []any
			for i, k := range keys {
				id := "corpus"
				if i > 0 {
					id = fmt.Sprintf("corpus-%d", i+1)
				}
				acct := map[string]any{
					"id":         id,
					"settings":   map[string]any{"base_url": upstreamURL + "/v1", "wire_api": "responses"},
					"credential": map[string]any{"kind": "api_key", "api_key": k},
				}
				if len(models) > 0 {
					acct["models"] = models
				}
				accounts = append(accounts, acct)
			}
			return "openai-compatible", accounts
		},
	},
	"codex": {
		NewCore: func(upstreamURL string, models, keys []string) (string, []any) {
			var accounts []any
			for i, k := range keys {
				id := "corpus"
				if i > 0 {
					id = fmt.Sprintf("corpus-%d", i+1)
				}
				acct := map[string]any{
					"id":         id,
					"settings":   map[string]any{"base_url": upstreamURL + "/v1"},
					"credential": map[string]any{"kind": "api_key", "api_key": k},
				}
				if len(models) > 0 {
					acct["models"] = models
				}
				accounts = append(accounts, acct)
			}
			return "codex", accounts
		},
	},
	"codex-ws": {
		NewCore: func(upstreamURL string, models, keys []string) (string, []any) {
			var accounts []any
			for i, k := range keys {
				id := "corpus"
				if i > 0 {
					id = fmt.Sprintf("corpus-%d", i+1)
				}
				acct := map[string]any{
					"id":         id,
					"settings":   map[string]any{"base_url": upstreamURL + "/v1", "websockets": true},
					"credential": map[string]any{"kind": "api_key", "api_key": k},
				}
				if len(models) > 0 {
					acct["models"] = models
				}
				accounts = append(accounts, acct)
			}
			return "codex", accounts
		},
	},
	"codex-oauth": {
		CatalogModels: true,
		NewCore: func(upstreamURL string, models, keys []string) (string, []any) {
			var accounts []any
			for i, k := range keys {
				id := "corpus"
				if i > 0 {
					id = fmt.Sprintf("corpus-%d", i+1)
				}
				t := corpusTokens(k)
				acct := map[string]any{
					"id":       id,
					"settings": map[string]any{"base_url": upstreamURL + "/backend-api/codex"},
					"credential": map[string]any{"kind": "oauth", "access_token": t.access, "refresh_token": t.refresh,
						"expires_at": corpusTokenExpiry, "data": map[string]any{"id_token": t.id, "account_id": t.accountID}},
				}
				if len(models) > 0 {
					acct["models"] = models
				}
				accounts = append(accounts, acct)
			}
			return "codex", accounts
		},
	},
	"codex-siwc": {
		CatalogModels: true,
		PlatformAt:    []string{"upstream[*].headers.User-Agent"},
		NewCore: func(upstreamURL string, models, keys []string) (string, []any) {
			var accounts []any
			for i, k := range keys {
				id := "corpus"
				if i > 0 {
					id = fmt.Sprintf("corpus-%d", i+1)
				}
				s := corpusSIWCTokens(k)
				acct := map[string]any{
					"id":       id,
					"settings": map[string]any{"base_url": upstreamURL + "/v1"},
					"credential": map[string]any{"kind": "oauth", "access_token": s.access, "refresh_token": s.refresh,
						"expires_at": corpusTokenExpiry, "data": map[string]any{"siwc": true, "client_id": corpusSIWCClientID,
							"device_id": corpusSIWCDeviceID, "scope": corpusSIWCScope, "id_token": s.id}},
				}
				if len(models) > 0 {
					acct["models"] = models
				}
				accounts = append(accounts, acct)
			}
			return "codex", accounts
		},
	},
	"anthropic": {
		NewCore: func(upstreamURL string, models, keys []string) (string, []any) {
			var accounts []any
			for i, k := range keys {
				id := "corpus"
				if i > 0 {
					id = fmt.Sprintf("corpus-%d", i+1)
				}
				acct := map[string]any{
					"id":         id,
					"settings":   map[string]any{"base_url": upstreamURL + "/v1", "wire_api": "messages"},
					"credential": map[string]any{"kind": "api_key", "api_key": k},
				}
				if len(models) > 0 {
					acct["models"] = models
				}
				accounts = append(accounts, acct)
			}
			return "openai-compatible", accounts
		},
	},
	"claude": {
		NewCore: func(upstreamURL string, models, keys []string) (string, []any) {
			var accounts []any
			for i, k := range keys {
				id := "corpus"
				if i > 0 {
					id = fmt.Sprintf("corpus-%d", i+1)
				}
				acct := map[string]any{
					"id":         id,
					"settings":   map[string]any{"base_url": upstreamURL},
					"credential": map[string]any{"kind": "api_key", "api_key": k},
				}
				if len(models) > 0 {
					acct["models"] = models
				}
				accounts = append(accounts, acct)
			}
			return "claude", accounts
		},
		Aside: anthropicListUnreadable,
	},
	"claude-oauth": {
		CatalogModels: true,
		NewCore: func(upstreamURL string, models, keys []string) (string, []any) {
			var accounts []any
			for i, k := range keys {
				id := "corpus"
				if i > 0 {
					id = fmt.Sprintf("corpus-%d", i+1)
				}
				acct := map[string]any{
					"id":       id,
					"settings": map[string]any{"base_url": upstreamURL},
					"credential": map[string]any{"kind": "oauth", "access_token": k, "refresh_token": k + "-refresh",
						"expires_at": corpusTokenExpiry},
				}
				if len(models) > 0 {
					acct["models"] = models
				}
				accounts = append(accounts, acct)
			}
			return "claude", accounts
		},
		Aside: anthropicListUnreadable,
	},
	"gemini": {
		NewCore: func(upstreamURL string, models, keys []string) (string, []any) {
			var accounts []any
			for i, k := range keys {
				id := "corpus"
				if i > 0 {
					id = fmt.Sprintf("corpus-%d", i+1)
				}
				acct := map[string]any{
					"id":         id,
					"settings":   map[string]any{"base_url": upstreamURL + "/v1beta", "wire_api": "gemini"},
					"credential": map[string]any{"kind": "api_key", "api_key": k},
				}
				if len(models) > 0 {
					acct["models"] = models
				}
				accounts = append(accounts, acct)
			}
			return "openai-compatible", accounts
		},
	},
	"gemini-api-key": {
		NewCore: func(upstreamURL string, models, keys []string) (string, []any) {
			var accounts []any
			for i, k := range keys {
				id := "corpus"
				if i > 0 {
					id = fmt.Sprintf("corpus-%d", i+1)
				}
				acct := map[string]any{
					"id":         id,
					"settings":   map[string]any{"base_url": upstreamURL},
					"credential": map[string]any{"kind": "api_key", "api_key": k},
				}
				if len(models) > 0 {
					acct["models"] = models
				}
				accounts = append(accounts, acct)
			}
			return "gemini", accounts
		},
	},
	"interactions": {
		NewCore: func(upstreamURL string, models, keys []string) (string, []any) {
			var accounts []any
			for i, k := range keys {
				id := "corpus"
				if i > 0 {
					id = fmt.Sprintf("corpus-%d", i+1)
				}
				acct := map[string]any{
					"id":         id,
					"settings":   map[string]any{"base_url": upstreamURL, "interactions": true},
					"credential": map[string]any{"kind": "api_key", "api_key": k},
				}
				if len(models) > 0 {
					acct["models"] = models
				}
				accounts = append(accounts, acct)
			}
			return "gemini", accounts
		},
	},
	"vertex-api-key": {
		NewCore: func(upstreamURL string, models, keys []string) (string, []any) {
			var accounts []any
			for i, k := range keys {
				id := "corpus"
				if i > 0 {
					id = fmt.Sprintf("corpus-%d", i+1)
				}
				acct := map[string]any{
					"id":         id,
					"settings":   map[string]any{"base_url": upstreamURL, "vertex": map[string]any{}},
					"credential": map[string]any{"kind": "api_key", "api_key": k},
				}
				if len(models) > 0 {
					acct["models"] = models
				}
				accounts = append(accounts, acct)
			}
			return "gemini", accounts
		},
	},
	"vertex": {
		CatalogModels:  true,
		TestLoginHosts: true,
		NewCore: func(upstreamURL string, models, keys []string) (string, []any) {
			var accounts []any
			for i := range keys {
				id := "corpus"
				if i > 0 {
					id = fmt.Sprintf("corpus-%d", i+1)
				}
				acct := map[string]any{
					"id":       id,
					"settings": map[string]any{"base_url": upstreamURL, "vertex": map[string]any{"project": corpusVertexProject}},
					"credential": map[string]any{"kind": "service_account", "data": map[string]any{
						"client_email": corpusServiceAccountEmail(i), "private_key": corpusRSA(), "token_uri": upstreamURL + "/token"}},
				}
				if len(models) > 0 {
					acct["models"] = models
				}
				accounts = append(accounts, acct)
			}
			return "gemini", accounts
		},
	},
	"kimi": {
		CatalogModels: true,
		PlatformAt:    []string{"upstream[*].headers.X-Msh-Device-Model"},
		NewCore: func(upstreamURL string, models, keys []string) (string, []any) {
			var accounts []any
			for i, k := range keys {
				id := "corpus"
				if i > 0 {
					id = fmt.Sprintf("corpus-%d", i+1)
				}
				acct := map[string]any{
					"id":       id,
					"settings": map[string]any{"base_url": upstreamURL + "/coding"},
					"credential": map[string]any{"kind": "oauth", "access_token": k, "refresh_token": k + "-refresh",
						"expires_at": corpusTokenExpiry, "data": map[string]any{"device_id": corpusKimiDeviceID}},
				}
				if len(models) > 0 {
					acct["models"] = models
				}
				accounts = append(accounts, acct)
			}
			return "kimi", accounts
		},
	},
	"antigravity": {
		CatalogModels: true,
		NewCore: func(upstreamURL string, models, keys []string) (string, []any) {
			var accounts []any
			for i, k := range keys {
				id := "corpus"
				if i > 0 {
					id = fmt.Sprintf("corpus-%d", i+1)
				}
				acct := map[string]any{
					"id":       id,
					"settings": map[string]any{"base_url": upstreamURL},
					"credential": map[string]any{"kind": "oauth", "access_token": k, "refresh_token": k + "-refresh",
						"expires_at": corpusTokenExpiry, "data": map[string]any{"project_id": corpusAntigravityProject}},
				}
				if len(models) > 0 {
					acct["models"] = models
				}
				accounts = append(accounts, acct)
			}
			return "antigravity", accounts
		},
		Aside: func(r *http.Request) (Reply, bool) {
			if r.URL.Path != "/v1internal:fetchAvailableModels" {
				return Reply{}, false
			}
			return Reply{Status: http.StatusOK, Headers: map[string]string{"Content-Type": "application/json"},
				Body: json.RawMessage(`{"models":{` +
					`"gemini-3.8-flash-high":{"displayName":"Gemini 3.8 Flash (High)","maxTokens":1048576,"maxOutputTokens":65536,"supportsThinking":true},` +
					`"claude-sonnet-5-5-high":{"displayName":"Claude Sonnet 5.5 (High)"},` +
					`"tab_flash_lite_preview":{"isInternal":true}}}`)}, true
		},
	},
	"meta": {
		CatalogModels: true,
		NewCore: func(upstreamURL string, models, keys []string) (string, []any) {
			var accounts []any
			for i, k := range keys {
				id := "corpus"
				if i > 0 {
					id = fmt.Sprintf("corpus-%d", i+1)
				}
				acct := map[string]any{
					"id":         id,
					"settings":   map[string]any{"base_url": upstreamURL + "/v1", "mint_url": upstreamURL + "/muse-code/key"},
					"credential": map[string]any{"kind": "oauth", "access_token": k, "refresh_token": "dca:" + k},
				}
				if len(models) > 0 {
					acct["models"] = models
				}
				accounts = append(accounts, acct)
			}
			return "meta", accounts
		},
	},
	"devin": {
		CatalogModels: true,
		PlatformAt:    []string{"upstream[*].body.1.5"},
		NewCore: func(upstreamURL string, models, keys []string) (string, []any) {
			var accounts []any
			for i, k := range keys {
				id := "corpus"
				if i > 0 {
					id = fmt.Sprintf("corpus-%d", i+1)
				}
				acct := map[string]any{
					"id":         id,
					"settings":   map[string]any{"base_url": upstreamURL},
					"credential": map[string]any{"kind": "api_key", "api_key": k},
				}
				if len(models) > 0 {
					acct["models"] = models
				}
				accounts = append(accounts, acct)
			}
			return "devin", accounts
		},
		Proto: &ProtoSchema{
			Messages: []string{"1", "3", "3.6", "3.10", "8", "10", "15"},
			Repeated: []string{"3", "3.6", "3.10", "10"},
		},
	},
	"meta-api-key": {
		NewCore: func(upstreamURL string, models, keys []string) (string, []any) {
			var accounts []any
			for i, k := range keys {
				id := "corpus"
				if i > 0 {
					id = fmt.Sprintf("corpus-%d", i+1)
				}
				acct := map[string]any{
					"id":         id,
					"settings":   map[string]any{"base_url": upstreamURL + "/v1"},
					"credential": map[string]any{"kind": "api_key", "api_key": k},
				}
				if len(models) > 0 {
					acct["models"] = models
				}
				accounts = append(accounts, acct)
			}
			return "meta", accounts
		},
	},
	"xai-cli": {
		CatalogModels: true,
		NewCore: func(upstreamURL string, models, keys []string) (string, []any) {
			var accounts []any
			for i, k := range keys {
				id := "corpus"
				if i > 0 {
					id = fmt.Sprintf("corpus-%d", i+1)
				}
				acct := map[string]any{
					"id":         id,
					"settings":   map[string]any{"base_url": upstreamURL + "/v1"},
					"credential": map[string]any{"kind": "oauth", "access_token": k, "refresh_token": "refresh-" + k},
				}
				if len(models) > 0 {
					acct["models"] = models
				}
				accounts = append(accounts, acct)
			}
			return "xai", accounts
		},
	},
	"xai": {
		NewCore: func(upstreamURL string, models, keys []string) (string, []any) {
			var accounts []any
			for i, k := range keys {
				id := "corpus"
				if i > 0 {
					id = fmt.Sprintf("corpus-%d", i+1)
				}
				acct := map[string]any{
					"id":         id,
					"settings":   map[string]any{"base_url": upstreamURL + "/v1"},
					"credential": map[string]any{"kind": "api_key", "api_key": k},
				}
				if len(models) > 0 {
					acct["models"] = models
				}
				accounts = append(accounts, acct)
			}
			return "xai", accounts
		},
	},
}

var NewCoreExtensions = map[string]string{
	"openai-compatible": "./extensions/openai-compatible",
	"codex":             "./extensions/codex",
	"devin":             "./extensions/devin",
	"claude":            "./extensions/claude",
	"gemini":            "./extensions/gemini",
	"kimi":              "./extensions/kimi",
	"meta":              "./extensions/meta",
	"antigravity":       "./extensions/antigravity",
	"xai":               "./extensions/xai",
}

func BuildNewCore(moduleRoot, dir string) error {
	builds := map[string]string{"pluxy": "./cmd/pluxy"}
	for name, pkg := range NewCoreExtensions {
		builds[name] = pkg
	}
	for out, pkg := range builds {
		program := programName(out)
		cmd := exec.Command("go", "build", "-buildvcs=false", "-o", filepath.Join(dir, exe(program)), pkg)
		cmd.Dir = moduleRoot
		if b, err := cmd.CombinedOutput(); err != nil {
			return fmt.Errorf("building %s: %v\n%s", pkg, err, b)
		}
		if out == "pluxy" {
			continue
		}
		manifest := map[string]any{
			"manifest_version": 0,
			"id":               "pluxy/" + out,
			"version":          "0.0.0-corpus",
			"protocol":         []int{0},
			"programs":         map[string]string{runtime.GOOS + "/" + runtime.GOARCH: exe(program)},
		}
		b, _ := json.Marshal(manifest)
		if err := os.WriteFile(filepath.Join(dir, out+".pluxy-extension.json"), b, 0o644); err != nil {
			return err
		}
	}
	return nil
}

func programName(ext string) string {
	if ext == "claude" || ext == "codex" {
		return "pluxy-" + ext
	}
	return ext
}

func exe(name string) string {
	if runtime.GOOS == "windows" {
		return name + ".exe"
	}
	return name
}

const accountKey = "636f727075732d6163636f756e742d6b65792d666f722d7075626c69632d6964"

const unusedManagementKey = "corpus-unused-management-key"

func StartNewCore(binDir, workDir, provider, upstreamURL string, models, keys []string, extra map[string]json.RawMessage, over *CoreOverride, managementKey string) (*Core, error) {
	p, ok := Providers[provider]
	if !ok || p.NewCore == nil {
		return nil, fmt.Errorf("no new-core setup for provider %q", provider)
	}
	ext, accounts := p.NewCore(upstreamURL, models, keys)
	if over != nil {
		for i, a := range accounts {
			if m, ok := a.(map[string]any); ok {
				Merge(m, roundTrip(over.Account))
				if i < len(over.Accounts) {
					Merge(m, roundTrip(over.Accounts[i]))
				}
			}
		}
	}
	cfg := map[string]any{
		"listen":      "127.0.0.1:0",
		"client_keys": []string{ClientKey},
		"extension": map[string]any{
			"manifest": filepath.Join(binDir, ext+".pluxy-extension.json"),
			"accounts": accounts,
		},
	}
	cfg["management_key"] = cmp.Or(managementKey, unusedManagementKey)
	for k, v := range extra {
		cfg[k] = v
	}
	if over != nil {
		Merge(cfg, roundTrip(over.Config))
	}
	path := filepath.Join(workDir, "config.json")
	b, _ := json.Marshal(cfg)
	if err := os.WriteFile(path, b, 0o600); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Join(workDir, "state"), 0o700); err != nil {
		return nil, err
	}
	if err := os.WriteFile(filepath.Join(workDir, "state", "account-key"), []byte(accountKey+"\n"), 0o600); err != nil {
		return nil, err
	}
	cmd := exec.Command(filepath.Join(binDir, exe("pluxy")), "-config", path)
	cmd.Dir = workDir
	cmd.Env = isolatedEnv(workDir)
	if managementKey != "" || p.TestLoginHosts {
		cmd.Env = append(cmd.Env, "PLUXY_TEST_LOGIN_HOSTS=1")
	}
	return startProcess(cmd, regexp.MustCompile(`pluxy: listening on (http://\S+)`), "")
}

func roundTrip(m map[string]any) map[string]any {
	if m == nil {
		return nil
	}
	b, _ := json.Marshal(m)
	var out map[string]any
	_ = json.Unmarshal(b, &out)
	return out
}

func isolatedEnv(dir string) []string {
	home := filepath.Join(dir, "home")
	_ = os.MkdirAll(home, 0o700)
	env := []string{
		"PATH=" + os.Getenv("PATH"),
		"TZ=UTC",
		"HOME=" + home,
		"XDG_CONFIG_HOME=" + filepath.Join(home, ".config"),
		"XDG_DATA_HOME=" + filepath.Join(home, ".local", "share"),
		"XDG_CACHE_HOME=" + filepath.Join(home, ".cache"),
		"TMPDIR=" + dir,
		"HTTP_PROXY=http://127.0.0.1:9",
		"HTTPS_PROXY=http://127.0.0.1:9",
		"NO_PROXY=127.0.0.1,localhost",
	}
	if runtime.GOOS == "windows" {
		env = append(env,
			"SystemRoot="+os.Getenv("SystemRoot"),
			"USERPROFILE="+home,
			"APPDATA="+filepath.Join(home, "AppData", "Roaming"),
			"LOCALAPPDATA="+filepath.Join(home, "AppData", "Local"),
			"TEMP="+dir,
			"TMP="+dir,
		)
	}
	return env
}

func startProcess(cmd *exec.Cmd, ready *regexp.Regexp, url string) (*Core, error) {
	logs := &logBuffer{}
	pr, pw := io.Pipe()
	cmd.Stdout, cmd.Stderr = pw, pw
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	exited := make(chan struct{})
	go func() {
		_ = cmd.Wait()
		pw.Close()
		close(exited)
	}()
	found := make(chan string, 1)
	go func() {
		sc := bufio.NewScanner(pr)
		sc.Buffer(make([]byte, 64<<10), 1<<20)
		for sc.Scan() {
			line := sc.Text()
			logs.add(line)
			if m := ready.FindStringSubmatch(line); m != nil {
				select {
				case found <- m[1]:
				default:
				}
			}
		}
		_, _ = io.Copy(io.Discard, pr)
	}()
	var once sync.Once
	stop := func() {
		once.Do(func() {
			if cmd.Process != nil && cmd.Process.Signal(os.Interrupt) != nil {
				_ = cmd.Process.Kill()
			}
			select {
			case <-exited:
			case <-time.After(10 * time.Second):
				_ = cmd.Process.Kill()
				<-exited
			}
		})
	}
	select {
	case m := <-found:
		if url == "" {
			url = m
		}
		if !strings.HasPrefix(url, "http") {
			url = "http://" + url
		}
		if err := waitListening(url, exited); err != nil {
			stop()
			return nil, fmt.Errorf("%w\n%s", err, logs)
		}
		return &Core{URL: url, stop: stop, logs: logs}, nil
	case <-exited:
		return nil, fmt.Errorf("core exited before it was ready:\n%s", logs)
	case <-time.After(60 * time.Second):
		stop()
		return nil, fmt.Errorf("core was not ready after 60s:\n%s", logs)
	}
}

func waitListening(url string, exited <-chan struct{}) error {
	host, ok := wirecase.CutScheme(url, "http")
	if !ok {
		host, _ = wirecase.CutScheme(url, "https")
	}
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		select {
		case <-exited:
			return errors.New("core exited")
		default:
		}
		c, err := net.DialTimeout("tcp", host, time.Second)
		if err == nil {
			c.Close()
			return nil
		}
		time.Sleep(50 * time.Millisecond)
	}
	return fmt.Errorf("nothing listening on %s", host)
}

type logBuffer struct {
	mu    sync.Mutex
	lines []string
}

func (l *logBuffer) add(s string) {
	l.mu.Lock()
	l.lines = append(l.lines, s)
	l.mu.Unlock()
}

func (l *logBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return strings.Join(l.lines, "\n")
}

const corpusTokenExpiry = 4102444800

const corpusAntigravityProject = "corpus-project-0001"

type fakeTokens struct {
	access, id, refresh, accountID, email string
}

func corpusJWT(claims map[string]any) string {
	h := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"none","typ":"JWT"}`))
	b, _ := json.Marshal(claims)
	return h + "." + base64.RawURLEncoding.EncodeToString(b) + ".Zx8Kp3Qa"
}

func corpusTokens(key string) fakeTokens {
	jwt := corpusJWT
	t := fakeTokens{accountID: "acct-" + key, email: key + "@example.invalid", refresh: "rt-Wd4Fj7Ug2-" + key}
	t.access = jwt(map[string]any{"exp": corpusTokenExpiry, "sub": "corpus|" + key})
	t.id = jwt(map[string]any{"exp": corpusTokenExpiry, "email": t.email,
		"https://api.openai.com/auth": map[string]any{"chatgpt_account_id": t.accountID, "chatgpt_plan_type": "plus"}})
	return t
}

const (
	corpusSIWCClientID = "corpus-siwc-client"
	corpusSIWCDeviceID = "7f0a3c52-5b1e-4c8d-9a64-2d1e8b6f3a90"
	corpusSIWCScope    = "openid profile email offline_access resource.invoke chatgpt.tokens.use.direct"
)

func corpusSIWCTokens(key string) fakeTokens {
	t := corpusTokens(key)
	t.refresh = "rt-Yh6Bn1Ve5-" + key
	t.access = corpusJWT(map[string]any{"exp": corpusTokenExpiry, "sub": "corpus-siwc|" + key})
	t.id = corpusJWT(map[string]any{"exp": corpusTokenExpiry, "email": t.email,
		"https://api.openai.com/auth": map[string]any{"chatgpt_account_id": t.accountID, "chatgpt_plan_type": "plus"}})
	return t
}

const corpusVertexProject = "corpus-project"

var (
	corpusRSAOnce sync.Once
	corpusRSAKey  string
)

func corpusRSA() string {
	corpusRSAOnce.Do(func() {
		k, err := rsa.GenerateKey(crand.Reader, 2048)
		if err != nil {
			panic(err)
		}
		der, _ := x509.MarshalPKCS8PrivateKey(k)
		corpusRSAKey = string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}))
	})
	return corpusRSAKey
}

func corpusServiceAccountEmail(i int) string {
	return fmt.Sprintf("corpus-%d@%s.iam.gserviceaccount.com", i+1, corpusVertexProject)
}

const corpusKimiDeviceID = "corpus-device-0001"

func anthropicListUnreadable(r *http.Request) (Reply, bool) {
	if r.Method != http.MethodGet || r.URL.Path != "/v1/models" {
		return Reply{}, false
	}
	return Reply{Status: http.StatusServiceUnavailable, Headers: map[string]string{"Content-Type": "application/json"},
		Body: json.RawMessage(`{"type":"error","error":{"type":"api_error","message":"corpus: the model list is not recorded"}}`)}, true
}
