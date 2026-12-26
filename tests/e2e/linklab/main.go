package main

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/stdotwork/pluxy/extensions/codex/codextest"
	"github.com/stdotwork/pluxy/internal/testenv"
	mgmt "github.com/stdotwork/pluxy/management"
)

const (
	startTimeout = 30 * time.Second
	stopTimeout  = 10 * time.Second
	linkTimeout  = 60 * time.Second
	accountID    = "chatgpt"
)

func main() {
	prepare := flag.String("prepare", "", "only build core and the codex extension into this folder, then exit")
	bin := flag.String("bin", "", "use the programs a -prepare run built in this folder instead of building them")
	devices := flag.Int("devices", 2, "how many device cores to link to your home")
	without := flag.String("without-codex", "", "device numbers (1 is device-1), comma separated, that get no codex extension")
	flag.Parse()
	var err error
	if *prepare != "" {
		err = prepareOnly(*prepare)
	} else {
		err = serve(*bin, *devices, *without)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "linklab:", err)
		os.Exit(1)
	}
}

func prepareOnly(dir string) error {
	dir, err := filepath.Abs(dir)
	if err != nil {
		return err
	}
	root, err := moduleRoot()
	if err != nil {
		return err
	}
	if err := build(root, dir); err != nil {
		return err
	}
	out, err := json.Marshal(map[string]string{"bin": dir})
	if err != nil {
		return err
	}
	_, err = os.Stdout.Write(append(out, '\n'))
	return err
}

func serve(bin string, devices int, without string) error {
	if devices < 1 {
		return errors.New("-devices takes 1 or more")
	}
	skip := map[int]bool{}
	for _, f := range strings.FieldsFunc(without, func(r rune) bool { return r == ',' || r == ' ' }) {
		n, err := strconv.Atoi(f)
		if err != nil || n < 1 || n > devices {
			return fmt.Errorf("-without-codex: %q is not a device number from 1 to %d", f, devices)
		}
		skip[n] = true
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	dir, err := os.MkdirTemp("", "pluxy-linklab-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	if bin == "" {
		root, err := moduleRoot()
		if err != nil {
			return err
		}
		bin = filepath.Join(dir, "bin")
		if err := build(root, bin); err != nil {
			return err
		}
	}

	fake := codextest.Start()
	defer fake.Close()

	lab := &lab{fake: fake, bin: bin, dir: dir}
	defer lab.stopAll()
	home, err := lab.newCore("home", true, lab.freeListen())
	if err != nil {
		return err
	}
	if err := home.start(); err != nil {
		return err
	}
	var devs []*core
	for i := 1; i <= devices; i++ {
		d, err := lab.newCore(fmt.Sprintf("device-%d", i), !skip[i], "127.0.0.1:0")
		if err != nil {
			return err
		}
		if err := d.start(); err != nil {
			return err
		}
		devs = append(devs, d)
	}

	if err := lab.signIn(ctx, home); err != nil {
		return err
	}
	if err := lab.link(ctx, home, devs); err != nil {
		return err
	}

	control, closeControl, err := lab.serveControl(home)
	if err != nil {
		return err
	}
	defer closeControl()

	list := []any{}
	for _, d := range devs {
		list = append(list, d.info())
	}
	out, err := json.Marshal(map[string]any{"fake": fake.URL, "control": control, "home": home.info(), "devices": list})
	if err != nil {
		return err
	}
	if _, err := os.Stdout.Write(append(out, '\n')); err != nil {
		return err
	}

	stdinDone := make(chan struct{})
	go func() {
		_, _ = io.Copy(io.Discard, os.Stdin)
		close(stdinDone)
	}()
	select {
	case <-stdinDone:
	case <-ctx.Done():
	}
	return nil
}

func moduleRoot() (string, error) {
	out, err := exec.Command("go", "env", "GOMOD").Output()
	if err != nil {
		return "", fmt.Errorf("go env GOMOD: %w", err)
	}
	mod := strings.TrimSpace(string(out))
	if mod == "" || mod == os.DevNull {
		return "", errors.New("run linklab from the repository root: go run ./tests/e2e/linklab")
	}
	return filepath.Dir(mod), nil
}

func build(root, dir string) error {
	if err := os.MkdirAll(filepath.Join(dir, "codex"), 0o755); err != nil {
		return err
	}
	for _, b := range []struct{ out, pkg string }{
		{"pluxy", "./cmd/pluxy"},
		{filepath.Join("codex", "pluxy-codex"), "./extensions/codex"},
	} {
		cmd := exec.Command("go", "build", "-buildvcs=false", "-o", filepath.Join(dir, testenv.Exe(b.out)), b.pkg)
		cmd.Dir = root
		cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr
		if err := cmd.Run(); err != nil {
			return fmt.Errorf("building %s: %w", b.pkg, err)
		}
	}
	manifest, err := os.ReadFile(filepath.Join(root, "extensions", "codex", "pluxy-extension.json"))
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "codex", "pluxy-extension.json"), manifest, 0o644)
}

type lab struct {
	fake  *codextest.Server
	bin   string
	dir   string
	cores []*core
}

func (l *lab) freeListen() string {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "127.0.0.1:0"
	}
	defer ln.Close()
	return ln.Addr().String()
}

func (l *lab) stopAll() {
	for _, c := range slices.Backward(l.cores) {
		c.stop()
	}
}

type core struct {
	name      string
	key       string
	clientKey string
	cfg       string
	env       []string
	bin       string
	codex     bool

	mu   sync.Mutex
	cmd  *exec.Cmd
	done chan struct{}
	base string
}

func (l *lab) newCore(name string, withCodex bool, listen string) (*core, error) {
	dir := filepath.Join(l.dir, name)
	home := filepath.Join(dir, "home")
	if err := os.MkdirAll(home, 0o700); err != nil {
		return nil, err
	}
	key, err := randomKey()
	if err != nil {
		return nil, err
	}
	clientKey, err := randomKey()
	if err != nil {
		return nil, err
	}
	cfg := map[string]any{
		"listen":          listen,
		"client_keys":     []string{clientKey},
		"management_key":  key,
		"credentials_dir": filepath.Join(dir, "credentials"),
	}
	if withCodex {
		cfg["extension"] = map[string]any{
			"manifest": filepath.Join(l.bin, "codex", "pluxy-extension.json"),
			"accounts": []any{},
		}
	}
	b, err := json.Marshal(cfg)
	if err != nil {
		return nil, err
	}
	path := filepath.Join(dir, "config.json")
	if err := os.WriteFile(path, b, 0o600); err != nil {
		return nil, err
	}
	env := slices.DeleteFunc(os.Environ(), func(kv string) bool {
		k, _, _ := strings.Cut(kv, "=")
		k = strings.ToUpper(k)
		return k == "HOME" || k == "CODEX_HOME" || k == "CLAUDE_CONFIG_DIR" || k == "USERPROFILE" || k == "APPDATA" || k == "LOCALAPPDATA" ||
			k == "PLUXY_HOME" || strings.HasPrefix(k, "XDG_")
	})
	env = append(env,
		"HOME="+home, "USERPROFILE="+home,
		"APPDATA="+filepath.Join(home, "AppData", "Roaming"), "LOCALAPPDATA="+filepath.Join(home, "AppData", "Local"),
		"XDG_CONFIG_HOME="+filepath.Join(home, ".config"), "XDG_DATA_HOME="+filepath.Join(home, ".local", "share"),
		"XDG_STATE_HOME="+filepath.Join(home, ".local", "state"), "XDG_CACHE_HOME="+filepath.Join(home, ".cache"),
		"CODEX_HOME="+filepath.Join(home, ".codex"), "CLAUDE_CONFIG_DIR="+filepath.Join(home, ".claude"),
		"PLUXY_TEST_LOGIN_HOSTS=1")
	c := &core{name: name, key: key, clientKey: clientKey, cfg: path, env: env, bin: filepath.Join(l.bin, testenv.Exe("pluxy")), codex: withCodex}
	l.cores = append(l.cores, c)
	return c, nil
}

func (c *core) start() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	cmd := exec.Command(c.bin, "-config", c.cfg)
	cmd.Env = c.env
	testenv.Interruptible(cmd)
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	listening, done := make(chan string, 1), make(chan struct{})
	go func() {
		sc := bufio.NewScanner(stderr)
		sc.Buffer(make([]byte, 64<<10), 1<<20)
		for sc.Scan() {
			line := sc.Text()
			fmt.Fprintf(os.Stderr, "%s: %s\n", c.name, line)
			if addr, ok := strings.CutPrefix(line, "pluxy: listening on "); ok {
				select {
				case listening <- addr:
				default:
				}
			}
		}
		_, _ = io.Copy(io.Discard, stderr)
		_ = cmd.Wait()
		close(done)
	}()
	c.cmd, c.done = cmd, done
	select {
	case c.base = <-listening:
		return nil
	case <-done:
		return fmt.Errorf("%s exited before listening", c.name)
	case <-time.After(startTimeout):
		return fmt.Errorf("%s did not listen within %s", c.name, startTimeout)
	}
}

func (c *core) stop() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.cmd == nil {
		return
	}
	_ = testenv.Interrupt(c.cmd.Process)
	select {
	case <-c.done:
	case <-time.After(stopTimeout):
		_ = c.cmd.Process.Kill()
		<-c.done
	}
	c.cmd = nil
}

func (c *core) pid() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.cmd == nil {
		return 0
	}
	return c.cmd.Process.Pid
}

func (c *core) client() *mgmt.Client {
	c.mu.Lock()
	defer c.mu.Unlock()
	return &mgmt.Client{URL: c.base, Key: c.key, Name: "linklab"}
}

func (c *core) info() map[string]any {
	c.mu.Lock()
	base := c.base
	c.mu.Unlock()
	return map[string]any{"name": c.name, "base": base, "management_key": c.key, "client_key": c.clientKey, "config": c.cfg, "pid": c.pid()}
}

func (l *lab) signIn(ctx context.Context, home *core) error {
	var login struct {
		Login struct {
			ID     string `json:"id"`
			State  string `json:"state"`
			Prompt *struct {
				UserCode string `json:"user_code"`
			} `json:"prompt"`
			Error *struct{ Message string } `json:"error"`
		} `json:"login"`
	}
	settings := map[string]any{"base_url": l.fake.URL + "/backend-api/codex", "auth_base_url": l.fake.URL}
	c := home.client()
	if _, err := c.Call(ctx, http.MethodPost, "/accounts", nil, map[string]any{"id": accountID, "method": "device", "settings": settings}, &login); err != nil {
		return fmt.Errorf("starting the Codex sign-in: %w", err)
	}
	if login.Login.Prompt == nil || login.Login.Prompt.UserCode == "" {
		return fmt.Errorf("the sign-in gave no device code: %+v", login.Login)
	}
	l.fake.ApproveDevice(login.Login.Prompt.UserCode)
	return poll(ctx, linkTimeout, "the Codex sign-in to finish", func() (bool, error) {
		if _, err := c.Call(ctx, http.MethodGet, "/logins/"+login.Login.ID, nil, nil, &login); err != nil {
			return false, err
		}
		switch login.Login.State {
		case "done":
			return true, nil
		case "pending":
			return false, nil
		}
		msg := ""
		if login.Login.Error != nil {
			msg = login.Login.Error.Message
		}
		return false, fmt.Errorf("the Codex sign-in ended %s: %s", login.Login.State, msg)
	})
}

func (l *lab) link(ctx context.Context, home *core, devs []*core) error {
	hc := home.client()
	if _, err := hc.Call(ctx, http.MethodPost, "/devices/linking", nil, map[string]any{}, nil); err != nil {
		return fmt.Errorf("opening linking: %w", err)
	}
	for _, d := range devs {
		if _, err := d.client().Call(ctx, http.MethodPost, "/link", nil, mgmt.LinkToHomeRequest{Address: home.base, Name: d.name}, nil); err != nil {
			return fmt.Errorf("%s asking to link: %w", d.name, err)
		}
		err := poll(ctx, linkTimeout, d.name+"'s request to reach your home", func() (bool, error) {
			var list mgmt.DevicesReply
			if _, err := hc.Call(ctx, http.MethodGet, "/devices", nil, nil, &list); err != nil {
				return false, err
			}
			for _, r := range list.Requests {
				if r.Name == d.name {
					_, err := hc.Call(ctx, http.MethodPost, "/devices/requests/"+r.ID+"/approve", nil, nil, nil)
					return err == nil, err
				}
			}
			return false, nil
		})
		if err != nil {
			return err
		}
	}
	return poll(ctx, linkTimeout, "every device online and listing the lent account", func() (bool, error) {
		var list mgmt.DevicesReply
		if _, err := hc.Call(ctx, http.MethodGet, "/devices", nil, nil, &list); err != nil {
			return false, err
		}
		online := 0
		for _, d := range list.Devices {
			if d.Online {
				online++
			}
		}
		if online < len(devs) {
			return false, nil
		}
		for _, d := range devs {
			var link mgmt.LinkStatus
			if _, err := d.client().Call(ctx, http.MethodGet, "/link", nil, nil, &link); err != nil {
				return false, err
			}
			if link.Connection != mgmt.ConnectionOnline {
				return false, nil
			}
			if !d.codex {
				continue
			}
			var accounts struct {
				Accounts []mgmt.Account `json:"accounts"`
			}
			if _, err := d.client().Call(ctx, http.MethodGet, "/accounts", nil, nil, &accounts); err != nil {
				return false, err
			}
			if !slices.ContainsFunc(accounts.Accounts, func(a mgmt.Account) bool { return a.ID == accountID && a.Source == "home" }) {
				return false, nil
			}
		}
		return true, nil
	})
}

func (l *lab) serveControl(home *core) (string, func(), error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", nil, err
	}
	reply := func(w http.ResponseWriter, status int, v any) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(v)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /refuse", func(w http.ResponseWriter, r *http.Request) {
		tok := l.fake.LatestAccessToken()
		if tok == "" {
			reply(w, http.StatusConflict, map[string]string{"error": "no access token was issued yet"})
			return
		}
		l.fake.RefuseToken(tok)
		reply(w, http.StatusOK, map[string]string{"refused": codextest.Fingerprint(tok)})
	})
	mux.HandleFunc("POST /ttl", func(w http.ResponseWriter, r *http.Request) {
		n, err := strconv.Atoi(r.URL.Query().Get("seconds"))
		if err != nil || n < 0 {
			reply(w, http.StatusBadRequest, map[string]string{"error": "seconds must be 0 or more"})
			return
		}
		l.fake.SetAccessTTL(time.Duration(n) * time.Second)
		reply(w, http.StatusOK, map[string]int{"seconds": n})
	})
	mux.HandleFunc("GET /log", func(w http.ResponseWriter, r *http.Request) {
		reply(w, http.StatusOK, map[string]any{"refresh_calls": l.fake.RefreshCalls(), "requests": l.fake.Log()})
	})
	mux.HandleFunc("POST /home/stop", func(w http.ResponseWriter, r *http.Request) {
		home.stop()
		reply(w, http.StatusOK, map[string]any{"stopped": true})
	})
	mux.HandleFunc("POST /home/start", func(w http.ResponseWriter, r *http.Request) {
		if home.pid() != 0 {
			reply(w, http.StatusConflict, map[string]string{"error": "your home is running"})
			return
		}
		if err := home.start(); err != nil {
			reply(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		reply(w, http.StatusOK, home.info())
	})
	srv := &http.Server{Handler: mux}
	go func() { _ = srv.Serve(ln) }()
	return "http://" + ln.Addr().String(), func() { _ = srv.Close() }, nil
}

func poll(ctx context.Context, d time.Duration, what string, ok func() (bool, error)) error {
	deadline := time.Now().Add(d)
	for {
		done, err := ok()
		if err != nil {
			return err
		}
		if done {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("not within %s: %s", d, what)
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("interrupted waiting for %s", what)
		case <-time.After(200 * time.Millisecond):
		}
	}
}

func randomKey() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}
