package tailscaletest

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/internal/private"
)

const StateEnv = "FAKE_TAILSCALE_STATE"

type Fail struct {
	Stdout string `json:"stdout,omitempty"`
	Stderr string `json:"stderr"`
	Exit   int    `json:"exit"`
}

type TCP struct {
	HTTP       bool   `json:"HTTP,omitempty"`
	HTTPS      bool   `json:"HTTPS,omitempty"`
	TCPForward string `json:"TCPForward,omitempty"`
}

type Handler struct {
	Proxy string `json:"Proxy,omitempty"`
	Path  string `json:"Path,omitempty"`
}

type Web struct {
	Handlers map[string]Handler `json:"Handlers"`
}

type ServeConfig struct {
	TCP         map[string]TCP         `json:"TCP,omitempty"`
	Web         map[string]Web         `json:"Web,omitempty"`
	AllowFunnel map[string]bool        `json:"AllowFunnel,omitempty"`
	Foreground  map[string]ServeConfig `json:"Foreground,omitempty"`
}

type Node struct {
	ID             string   `json:"ID,omitempty"`
	HostName       string   `json:"HostName"`
	DNSName        string   `json:"DNSName"`
	OS             string   `json:"OS"`
	TailscaleIPs   []string `json:"TailscaleIPs"`
	Online         bool     `json:"Online"`
	ExitNodeOption bool     `json:"ExitNodeOption,omitempty"`
}

type Tailnet struct {
	Name            string `json:"Name"`
	MagicDNSSuffix  string `json:"MagicDNSSuffix"`
	MagicDNSEnabled bool   `json:"MagicDNSEnabled"`
}

type Status struct {
	Version        string          `json:"Version"`
	BackendState   string          `json:"BackendState"`
	TUN            bool            `json:"TUN"`
	AuthURL        string          `json:"AuthURL"`
	Self           *Node           `json:"Self,omitempty"`
	CertDomains    []string        `json:"CertDomains"`
	CurrentTailnet *Tailnet        `json:"CurrentTailnet"`
	Peer           map[string]Node `json:"Peer,omitempty"`
}

type State struct {
	Status              *Status     `json:"status,omitempty"`
	StatusPadding       int         `json:"status_padding,omitempty"`
	StatusFail          *Fail       `json:"status_fail,omitempty"`
	StatusExit          int         `json:"status_exit,omitempty"`
	Serve               ServeConfig `json:"serve"`
	ServeFail           *Fail       `json:"serve_fail,omitempty"`
	WriteFail           *Fail       `json:"write_fail,omitempty"`
	RemoveFail          *Fail       `json:"remove_fail,omitempty"`
	ReadsFailAfterWrite *Fail       `json:"reads_fail_after_write,omitempty"`
	HangMillis          int         `json:"hang_ms,omitempty"`
}

func Running(host, tailnet string, https bool) *Status {
	dns := host + "." + tailnet + "."
	s := &Status{
		Version:        "1.104.7-fake",
		BackendState:   "Running",
		TUN:            true,
		Self:           &Node{ID: "fake-" + host + "." + tailnet, HostName: host, DNSName: dns, OS: "linux", TailscaleIPs: []string{"100.64.0.1", "fd7a:115c:a1e0::1"}, Online: true},
		CurrentTailnet: &Tailnet{Name: tailnet, MagicDNSSuffix: tailnet, MagicDNSEnabled: true},
		Peer:           map[string]Node{},
	}
	if https {
		s.CertDomains = []string{host + "." + tailnet}
	}
	return s
}

func (s *Status) WithPeer(host, os string, online bool, ips ...string) *Status {
	suffix := "tail.example"
	if s.CurrentTailnet != nil {
		suffix = s.CurrentTailnet.MagicDNSSuffix
	}
	s.Peer["nodekey:"+host] = Node{HostName: host, DNSName: host + "." + suffix + ".", OS: os, TailscaleIPs: ips, Online: online}
	return s
}

type Fake struct {
	Program string
	State   string
	t       testing.TB
}

func MainIfRunAsFake() {
	if os.Getenv(StateEnv) != "" {
		Main()
	}
}

func New(t testing.TB, st State) *Fake {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	f := NewAt(t, self, st)
	t.Setenv(StateEnv, f.State)
	return f
}

func NewAt(t testing.TB, program string, st State) *Fake {
	t.Helper()
	dir := t.TempDir()
	name := "tailscale"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	f := &Fake{Program: filepath.Join(dir, name), State: filepath.Join(dir, "state.json"), t: t}
	if err := place(program, f.Program); err != nil {
		t.Fatal(err)
	}
	f.Set(st)
	return f
}

func place(from, to string) error {
	if runtime.GOOS != "windows" {
		return os.Symlink(from, to)
	}
	b, err := os.ReadFile(from)
	if err != nil {
		return err
	}
	return os.WriteFile(to, b, 0o700)
}

func (f *Fake) Set(st State) {
	f.t.Helper()
	if err := Save(f.State, st); err != nil {
		f.t.Fatal(err)
	}
}

func (f *Fake) Get() State {
	f.t.Helper()
	st, err := Load(f.State)
	if err != nil {
		f.t.Fatal(err)
	}
	return st
}

func (f *Fake) Calls() [][]string {
	f.t.Helper()
	calls, err := Calls(f.State)
	if err != nil {
		f.t.Fatal(err)
	}
	return calls
}

func Save(path string, st State) error {
	b, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func Load(path string) (State, error) {
	var st State
	b, err := private.ReadFile(path)
	if err != nil {
		return st, err
	}
	return st, json.Unmarshal(b, &st)
}

func Calls(path string) ([][]string, error) {
	f, err := os.Open(path + ".calls")
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var out [][]string
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		var args []string
		if err := json.Unmarshal(sc.Bytes(), &args); err != nil {
			return nil, err
		}
		out = append(out, args)
	}
	return out, sc.Err()
}

func Main() {
	os.Exit(Run(os.Args[1:], os.Getenv(StateEnv), os.Stdout, os.Stderr))
}

func Run(args []string, statePath string, stdout, stderr io.Writer) int {
	if statePath == "" {
		fmt.Fprintln(stderr, "fake tailscale: "+StateEnv+" is not set")
		return 2
	}
	if b, err := json.Marshal(args); err == nil {
		if f, err := os.OpenFile(statePath+".calls", os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600); err == nil {
			_, _ = f.Write(append(b, '\n'))
			_ = f.Close()
		}
	}
	st, err := Load(statePath)
	if err != nil {
		fmt.Fprintln(stderr, "fake tailscale:", err)
		return 2
	}
	if st.HangMillis > 0 {
		time.Sleep(time.Duration(st.HangMillis) * time.Millisecond)
	}
	fail := func(f *Fail) int {
		if f.Stdout != "" {
			fmt.Fprintln(stdout, f.Stdout)
		}
		if f.Stderr != "" || f.Stdout == "" {
			fmt.Fprintln(stderr, f.Stderr)
		}
		return max(f.Exit, 1)
	}
	switch {
	case len(args) == 2 && args[0] == "status" && args[1] == "--json":
		if st.StatusFail != nil {
			return fail(st.StatusFail)
		}
		if st.StatusPadding > 0 {
			_, _ = io.WriteString(stdout, strings.Repeat(" ", st.StatusPadding))
		}
		if code := printJSON(stdout, st.Status); code != 0 {
			return code
		}
		return st.StatusExit
	case len(args) == 3 && args[0] == "serve" && args[1] == "status" && args[2] == "--json":
		if st.ServeFail != nil {
			return fail(st.ServeFail)
		}
		return printJSON(stdout, st.Serve)
	case len(args) > 0 && args[0] == "serve":
		if st.WriteFail != nil {
			return fail(st.WriteFail)
		}
		if st.RemoveFail != nil && args[len(args)-1] == "off" {
			return fail(st.RemoveFail)
		}
		code := serve(&st, args[1:], stdout, stderr)
		if code == 0 {
			if st.ReadsFailAfterWrite != nil {
				st.ServeFail, st.ReadsFailAfterWrite = st.ReadsFailAfterWrite, nil
			}
			if err := Save(statePath, st); err != nil {
				fmt.Fprintln(stderr, "fake tailscale:", err)
				return 2
			}
		}
		return code
	}
	fmt.Fprintf(stderr, "fake tailscale: unknown command %q\n", strings.Join(args, " "))
	return 2
}

func printJSON(w io.Writer, v any) int {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return 2
	}
	_, _ = w.Write(append(b, '\n'))
	return 0
}

func dnsName(st *State) string {
	if st.Status == nil || st.Status.Self == nil {
		return ""
	}
	return strings.TrimSuffix(st.Status.Self.DNSName, ".")
}

func serve(st *State, args []string, stdout, stderr io.Writer) int {
	var scheme, port, path, target string
	bg, off := false, false
	for _, a := range args {
		switch {
		case a == "--bg":
			bg = true
		case strings.HasPrefix(a, "--http="):
			scheme, port = "http", strings.TrimPrefix(a, "--http=")
		case strings.HasPrefix(a, "--https="):
			scheme, port = "https", strings.TrimPrefix(a, "--https=")
		case strings.HasPrefix(a, "--set-path="):
			path = strings.TrimPrefix(a, "--set-path=")
		case a == "off":
			off = true
		case strings.HasPrefix(a, "-"):
			fmt.Fprintf(stderr, "fake tailscale: flag %s is not faked\n", a)
			return 2
		default:
			target = a
		}
	}
	if _, err := strconv.Atoi(port); err != nil || scheme == "" {
		fmt.Fprintln(stderr, "error: a --http or --https port is needed")
		return 1
	}
	key := dnsName(st) + ":" + port
	if off {
		web, ok := st.Serve.Web[key]
		if !ok {
			fmt.Fprintln(stderr, "error: failed to remove web serve: handler does not exist")
			return 1
		}
		if path == "" {
			web.Handlers = nil
		} else {
			if _, ok := web.Handlers[path]; !ok {
				fmt.Fprintln(stderr, "error: failed to remove web serve: handler does not exist")
				return 1
			}
			delete(web.Handlers, path)
		}
		if len(web.Handlers) == 0 {
			delete(st.Serve.Web, key)
			delete(st.Serve.TCP, port)
		} else {
			st.Serve.Web[key] = web
		}
		return 0
	}
	if !bg {
		fmt.Fprintln(stderr, "fake tailscale: only --bg serving is faked")
		return 2
	}
	if !proxiesToLoopback(target) {
		fmt.Fprintln(stderr, "error: failed apply web serve: only localhost or 127.0.0.1 proxies are currently supported")
		return 1
	}
	if scheme == "https" && (st.Status == nil || len(st.Status.CertDomains) == 0) {
		fmt.Fprintln(stderr, "error enabling https feature: HTTPS is not enabled for this tailnet")
		return 1
	}
	if path == "" {
		path = "/"
	}
	if st.Serve.TCP == nil {
		st.Serve.TCP = map[string]TCP{}
	}
	if st.Serve.Web == nil {
		st.Serve.Web = map[string]Web{}
	}
	st.Serve.TCP[port] = TCP{HTTP: scheme == "http", HTTPS: scheme == "https"}
	web := st.Serve.Web[key]
	if web.Handlers == nil {
		web.Handlers = map[string]Handler{}
	}
	web.Handlers[path] = Handler{Proxy: target}
	st.Serve.Web[key] = web
	fmt.Fprintf(stdout, "Available within your tailnet:\n\n%s://%s/\n|-- proxy %s\n\nServe started and running in the background.\n", scheme, key, target)
	return 0
}

func proxiesToLoopback(target string) bool {
	if _, err := strconv.Atoi(target); err == nil {
		return true
	}
	if !strings.Contains(target, "://") {
		target = "http://" + target
	}
	u, err := url.Parse(target)
	return err == nil && (u.Hostname() == "localhost" || u.Hostname() == "127.0.0.1")
}
