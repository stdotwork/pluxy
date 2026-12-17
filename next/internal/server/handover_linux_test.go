//go:build linux

package server

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"math/rand/v2"
	"net"
	"net/http"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const (
	dialAsTailscaled  = "SERVERTEST_DIAL_AS_TAILSCALED"
	halfCloseAfter    = "SERVERTEST_HALF_CLOSE"
	idleAsTailscaled  = "SERVERTEST_IDLE_AS_TAILSCALED"
	resetAsTailscaled = "SERVERTEST_RESET_AS_TAILSCALED"
	resetAttempts     = 500
)

func init() {
	if addr := os.Getenv(dialAsTailscaled); addr != "" {
		os.Exit(callAsTailscaled(addr, os.Getenv(halfCloseAfter) != ""))
	}
	if addr := os.Getenv(resetAsTailscaled); addr != "" {
		os.Exit(postAndResetAsTailscaled(addr))
	}
	if os.Getenv(idleAsTailscaled) != "" {
		io.Copy(io.Discard, os.Stdin)
		os.Exit(0)
	}
}

func callAsTailscaled(addr string, halfClose bool) int {
	if _, err := bufio.NewReader(os.Stdin).ReadString('\n'); err != nil {
		return 2
	}
	c, err := net.Dial("tcp", addr)
	if err != nil {
		return 2
	}
	defer c.Close()
	fmt.Fprintf(c, "GET %s/ping HTTP/1.1\r\nHost: %s\r\nAuthorization: Bearer right-key\r\nConnection: close\r\n\r\n", ManagementPrefix, addr)
	if halfClose {
		if err := c.(*net.TCPConn).CloseWrite(); err != nil {
			return 4
		}
	}
	res, err := http.ReadResponse(bufio.NewReader(c), nil)
	if err != nil {
		return 3
	}
	body, _ := io.ReadAll(res.Body)
	fmt.Printf("%d %s", res.StatusCode, body)
	return 0
}

func postAndResetAsTailscaled(addr string) int {
	if _, err := bufio.NewReader(os.Stdin).ReadString('\n'); err != nil {
		return 2
	}
	for range resetAttempts {
		c, err := net.Dial("tcp", addr)
		if err != nil {
			return 2
		}
		fmt.Fprintf(c, "POST %s/ping HTTP/1.1\r\nHost: %s\r\nAuthorization: Bearer right-key\r\nContent-Length: 0\r\n\r\n", ManagementPrefix, addr)
		time.Sleep(rand.N(3 * time.Millisecond))
		c.(*net.TCPConn).SetLinger(0)
		c.Close()
	}
	return 0
}

func TestACallTailscaledResetsMidCheckIsNotFromThisMachine(t *testing.T) {
	cfg := &Config{ManagementKey: "right-key"}
	m := NewManagement(func() *Config { return cfg }, nil, nil)
	var arrived, ran atomic.Int64
	m.Handle("POST /ping", func(w http.ResponseWriter, r *http.Request) { ran.Add(1) })
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	h := WithClientIP(func() *Config { return cfg }, m)
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		arrived.Add(1)
		h.ServeHTTP(w, r)
	}), ConnContext: ConnContext, ReadHeaderTimeout: 10 * time.Second}
	go srv.Serve(ln)

	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(context.Background(), exe)
	cmd.Env = append(os.Environ(), resetAsTailscaled+"="+ln.Addr().String())
	start, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	pid := filepath.Join(root, fmt.Sprint(cmd.Process.Pid))
	for _, err := range []error{
		os.Symlink("/proc/net", filepath.Join(root, "net")),
		os.Mkdir(pid, 0o755),
		os.WriteFile(filepath.Join(pid, "comm"), []byte("tailscaled\n"), 0o644),
		os.WriteFile(filepath.Join(pid, "cmdline"), []byte("tailscaled\x00--tun=userspace-networking\x00"), 0o644),
		os.Symlink(fmt.Sprintf("/proc/%d/fd", cmd.Process.Pid), filepath.Join(pid, "fd")),
	} {
		if err != nil {
			t.Fatal(err)
		}
	}
	procRoot = root
	t.Cleanup(func() { procRoot = "/proc" })
	fmt.Fprintln(start)
	if err := cmd.Wait(); err != nil {
		t.Fatalf("the fake tailscaled: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := srv.Shutdown(ctx); err != nil {
		t.Fatal(err)
	}
	if arrived.Load() == 0 {
		t.Fatalf("none of %d calls reached core before tailscaled reset it", resetAttempts)
	}
	if n := ran.Load(); n != 0 {
		t.Errorf("of %d calls from tailscaled that reset the connection 0-3 ms after sending, %d reached core and %d ran as from this machine, want none", resetAttempts, arrived.Load(), n)
	}
}

func TestACallFromTailscaledIsNotFromThisMachine(t *testing.T) {
	cfg := &Config{ManagementKey: "right-key"}
	m := NewManagement(func() *Config { return cfg }, nil, nil)
	m.Handle("GET /ping", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusNoContent) })
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: WithClientIP(func() *Config { return cfg }, m), ConnContext: ConnContext, ReadHeaderTimeout: 10 * time.Second}
	go srv.Serve(ln)
	t.Cleanup(func() { srv.Close() })

	t.Cleanup(func() { procRoot = "/proc" })
	call := func(name string, args []string, halfClose bool) string {
		t.Helper()
		env := []string{dialAsTailscaled + "=" + ln.Addr().String()}
		if halfClose {
			env = append(env, halfCloseAfter+"=1")
		}
		cmd, stdin := startNamed(t, name, args, env)
		var out strings.Builder
		cmd.Stdout = &out
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		fakeProc(t, cmd.Process.Pid, name, args)
		fmt.Fprintln(stdin)
		if err := cmd.Wait(); err != nil {
			t.Fatalf("%s %v: %v %s", name, args, err, out.String())
		}
		code, _, _ := strings.Cut(out.String(), " ")
		return code
	}
	for _, c := range []struct {
		name string
		args []string
		want string
	}{
		{"tailscaled", []string{"--state=mem:", "--tun=userspace-networking"}, "403"},
		{"tailscaled", []string{"--tun", "userspace-networking", "--socket=" + filepath.Join(t.TempDir(), "sock")}, "403"},
		{"tailscaled", []string{"--tun=tailscale0,userspace-networking"}, "403"},
		{"tailscaled", []string{"--tun=userspace-networking", "--tun=tailscale0"}, "403"},
		{"tailscaled", nil, "403"},
		{"tailscale", []string{"--tun=userspace-networking"}, "204"},
	} {
		if got := call(c.name, c.args, false); got != c.want {
			t.Errorf("a call from %s %v: %s, want %s", c.name, c.args, got, c.want)
		}
	}

	got := map[string]int{}
	for range 20 {
		got[call("tailscaled", []string{"--tun=userspace-networking"}, true)]++
	}
	if got["403"] != 20 {
		t.Errorf("20 calls from tailscaled that shut down writing after the request: %v, want 403 every time", got)
	}

	idle, stdin := startNamed(t, "tailscaled", []string{"--tun=userspace-networking"}, []string{idleAsTailscaled + "=1"})
	if err := idle.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { stdin.Close(); idle.Wait() })
	fakeProc(t, idle.Process.Pid, "tailscaled", []string{"--tun=userspace-networking"})
	got = map[string]int{}
	for range 20 {
		forgetDaemons()
		c, err := net.Dial("tcp", ln.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		fmt.Fprintf(c, "GET %s/ping HTTP/1.1\r\nHost: x\r\nAuthorization: Bearer right-key\r\nConnection: close\r\n\r\n", ManagementPrefix)
		if err := c.(*net.TCPConn).CloseWrite(); err != nil {
			t.Fatal(err)
		}
		res, err := http.ReadResponse(bufio.NewReader(c), nil)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		c.Close()
		got[fmt.Sprint(res.StatusCode)]++
	}
	if got["204"] != 20 {
		t.Errorf("20 calls from this test, which shuts down writing after the request, while a userspace tailscaled runs: %v, want 204 every time", got)
	}
}

type openFiles int

const (
	listed openFiles = iota
	hidden
	unreadable
)

func TestHeldByTailscale(t *testing.T) {
	peer := netip.MustParseAddrPort("127.0.0.1:40000")
	local := netip.MustParseAddrPort("127.0.0.1:8318")
	const header = "  sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode\n"
	row := func(uid int, inode string) string {
		return fmt.Sprintf("   1: 0100007F:9C40 0100007F:207E 01 00000000:00000000 00:00000000 00000000 %5d        0 %s 1 0000000000000000 20 4 30 10 -1\n", uid, inode)
	}
	type proc struct {
		pid, comm string
		args      []string
		sockets   []string
		files     openFiles
	}
	userspace := []string{"/usr/sbin/tailscaled", "--tun=userspace-networking"}
	tun := []string{"/usr/sbin/tailscaled", "--tun=tailscale0"}
	plain := []string{"/usr/sbin/tailscaled"}
	synology := []string{"usr/syno/"}
	crostini := []string{"opt/google/cros-containers/bin/garcon"}
	me, other := os.Getuid(), os.Getuid()+1
	for _, c := range []struct {
		name   string
		table  string
		procs  []proc
		distro []string
		want   bool
	}{
		{"tailscaled in userspace networking holds the other end", row(me, "777"), []proc{{"100", "tailscaled", userspace, []string{"12", "777"}, listed}}, nil, true},
		{"a tailscaled with a TUN device holds it", row(me, "777"), []proc{{"100", "tailscaled", tun, []string{"777"}, listed}}, nil, true},
		{"a tailscaled with no flags holds it", row(me, "777"), []proc{{"100", "tailscaled", plain, []string{"777"}, listed}}, nil, true},
		{"another program holds it", row(me, "777"), []proc{{"100", "tailscaled", userspace, []string{"12"}, listed}, {"101", "curl", []string{"curl"}, []string{"777"}, listed}}, nil, false},
		{"no such connection while a userspace tailscaled runs", "", []proc{{"100", "tailscaled", userspace, []string{"777"}, listed}}, nil, true},
		{"no such connection while a TUN tailscaled whose open files core reads runs", "", []proc{{"100", "tailscaled", tun, []string{"777"}, listed}}, nil, true},
		{"no such connection, no tailscaled", "", []proc{{"101", "curl", []string{"curl"}, nil, listed}}, nil, false},
		{"no tailscaled", row(me, "777"), []proc{{"101", "curl", []string{"curl", "--tun=userspace-networking"}, []string{"777"}, listed}}, nil, false},
		{"tailscaled's open files hidden, the connection its user's", row(me, "777"), []proc{{"100", "tailscaled", userspace, []string{"777"}, hidden}}, nil, true},
		{"tailscaled's open files hidden, the connection another user's", row(other, "777"), []proc{{"100", "tailscaled", userspace, []string{"777"}, hidden}}, nil, false},
		{"TUN tailscaled's open files hidden, the connection its user's", row(me, "777"), []proc{{"100", "tailscaled", tun, []string{"777"}, hidden}}, nil, false},
		{"TUN tailscaled's open files hidden, no such connection", "", []proc{{"100", "tailscaled", tun, []string{"777"}, hidden}}, nil, false},
		{"hidden TUN tailscaled of the connection's user, beside a userspace one that does not hold it", row(me, "777"), []proc{{"100", "tailscaled", tun, []string{"777"}, hidden}, {"101", "tailscaled", userspace, []string{"12"}, listed}}, nil, false},
		{"hidden, a TUN device tried before userspace networking", row(me, "777"), []proc{{"100", "tailscaled", []string{"tailscaled", "--tun=tailscale0,userspace-networking"}, []string{"777"}, hidden}}, nil, true},
		{"hidden, no flags, on Synology", row(me, "777"), []proc{{"100", "tailscaled", plain, []string{"777"}, hidden}}, synology, true},
		{"hidden, no flags, in ChromeOS's Linux container", row(me, "777"), []proc{{"100", "tailscaled", plain, []string{"777"}, hidden}}, crostini, true},
		{"hidden, no flags, elsewhere", row(me, "777"), []proc{{"100", "tailscaled", plain, []string{"777"}, hidden}}, nil, false},
		{"tailscaled's open files listed but not readable, the connection its user's", row(me, "777"), []proc{{"100", "tailscaled", userspace, []string{"777"}, unreadable}}, nil, true},
		{"tailscaled's open files listed but not readable, the connection another user's", row(other, "777"), []proc{{"100", "tailscaled", userspace, []string{"777"}, unreadable}}, nil, false},
		{"TUN tailscaled's open files listed but not readable, no such connection", "", []proc{{"100", "tailscaled", tun, []string{"777"}, unreadable}}, nil, false},
	} {
		if c.procs[0].files != listed && os.Geteuid() == 0 {
			t.Logf("%s: skipped, root reads every process's open files", c.name)
			continue
		}
		root := t.TempDir()
		if err := os.MkdirAll(filepath.Join(root, "proc", "net"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, "proc", "net", "tcp"), []byte(header+c.table), 0o644); err != nil {
			t.Fatal(err)
		}
		for _, p := range c.procs {
			fds := filepath.Join(root, "proc", p.pid, "fd")
			if err := os.MkdirAll(fds, 0o755); err != nil {
				t.Fatal(err)
			}
			os.WriteFile(filepath.Join(root, "proc", p.pid, "comm"), []byte(p.comm+"\n"), 0o644)
			os.WriteFile(filepath.Join(root, "proc", p.pid, "cmdline"), []byte(strings.Join(p.args, "\x00")+"\x00"), 0o644)
			for i, inode := range p.sockets {
				if err := os.Symlink("socket:["+inode+"]", filepath.Join(fds, fmt.Sprint(i+3))); err != nil {
					t.Fatal(err)
				}
			}
			if p.files != listed {
				os.Chmod(fds, map[openFiles]os.FileMode{hidden: 0, unreadable: 0o444}[p.files])
				t.Cleanup(func() { os.Chmod(fds, 0o755) })
			}
		}
		for _, f := range c.distro {
			path := filepath.Join(root, "host", f)
			if strings.HasSuffix(f, "/") {
				if err := os.MkdirAll(path, 0o755); err != nil {
					t.Fatal(err)
				}
				continue
			}
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, nil, 0o755); err != nil {
				t.Fatal(err)
			}
		}
		procRoot, distroRoot = filepath.Join(root, "proc"), filepath.Join(root, "host")
		got := handOverOf(peer, local).passedOn
		procRoot, distroRoot = "/proc", "/"
		if got != c.want {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}

func startNamed(t *testing.T, name string, args, env []string) (*exec.Cmd, io.WriteCloser) {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(context.Background(), exe, args...)
	cmd.Env = append(os.Environ(), env...)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	return cmd, stdin
}

func fakeProc(t *testing.T, pid int, name string, args []string) {
	t.Helper()
	root := t.TempDir()
	dir := filepath.Join(root, fmt.Sprint(pid))
	cmdline := strings.Join(append([]string{name}, args...), "\x00") + "\x00"
	for _, err := range []error{
		os.Symlink("/proc/net", filepath.Join(root, "net")),
		os.Mkdir(dir, 0o755),
		os.WriteFile(filepath.Join(dir, "comm"), []byte(name+"\n"), 0o644),
		os.WriteFile(filepath.Join(dir, "cmdline"), []byte(cmdline), 0o644),
		os.Symlink(fmt.Sprintf("/proc/%d/fd", pid), filepath.Join(dir, "fd")),
	} {
		if err != nil {
			t.Fatal(err)
		}
	}
	procRoot = root
	forgetDaemons()
}

func forgetDaemons() {
	daemons.Lock()
	daemons.at = time.Time{}
	daemons.Unlock()
}

func TestARestartedTailscaledIsFoundAtOnce(t *testing.T) {
	t.Cleanup(func() { procRoot = "/proc" })
	for _, first := range []struct {
		name   string
		tun    string
		hidden bool
	}{
		{"a userspace tailscaled whose open files core reads", "userspace-networking", false},
		{"a TUN tailscaled whose open files core cannot read", "tailscale0", true},
	} {
		if first.hidden && os.Geteuid() == 0 {
			t.Logf("%s: skipped, root reads every process's open files", first.name)
			continue
		}
		root := t.TempDir()
		write := func(path, content string) {
			t.Helper()
			if err := os.MkdirAll(filepath.Dir(filepath.Join(root, path)), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(root, path), []byte(content), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		write("net/tcp", "  sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode\n"+
			fmt.Sprintf("   1: 0100007F:9C40 0100007F:207E 01 00000000:00000000 00:00000000 00000000 %5d        0 777 1 0000000000000000 20 4 30 10 -1\n", os.Getuid()))
		daemon := func(pid, tun string, sockets ...string) {
			write(pid+"/comm", "tailscaled\n")
			write(pid+"/cmdline", "tailscaled\x00--tun="+tun+"\x00")
			if err := os.MkdirAll(filepath.Join(root, pid, "fd"), 0o755); err != nil {
				t.Fatal(err)
			}
			for i, inode := range sockets {
				if err := os.Symlink("socket:["+inode+"]", filepath.Join(root, pid, "fd", fmt.Sprint(i+3))); err != nil {
					t.Fatal(err)
				}
			}
		}
		procRoot = root
		peer, local := netip.MustParseAddrPort("127.0.0.1:40000"), netip.MustParseAddrPort("127.0.0.1:8318")

		daemon("100", first.tun, "12")
		if first.hidden {
			os.Chmod(filepath.Join(root, "100", "fd"), 0)
		}
		if handOverOf(peer, local).passedOn {
			t.Errorf("%s: a connection it does not hold counts as passed on", first.name)
		}
		os.Chmod(filepath.Join(root, "100", "fd"), 0o755)
		if err := os.RemoveAll(filepath.Join(root, "100")); err != nil {
			t.Fatal(err)
		}
		daemon("200", "userspace-networking", "777")
		if !handOverOf(peer, local).passedOn {
			t.Errorf("%s, then gone, and a userspace tailscaled started after the last look: its connection not counted as passed on", first.name)
		}
	}
}

func TestATailscaledWhoseOpenFilesCannotBeListedHoldsEveryConnection(t *testing.T) {
	root := t.TempDir()
	for path, content := range map[string]string{
		"net/tcp": "  sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode\n" +
			fmt.Sprintf("   1: 0100007F:9C40 0100007F:207E 01 00000000:00000000 00:00000000 00000000 %5d        0 777 1 0000000000000000 20 4 30 10 -1\n", os.Getuid()),
		"100/comm":    "tailscaled\n",
		"100/cmdline": "tailscaled\x00--tun=userspace-networking\x00",
		"100/fd":      "not a folder",
	} {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(root, path)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, path), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	procRoot = root
	t.Cleanup(func() { procRoot = "/proc" })
	if !handOverOf(netip.MustParseAddrPort("127.0.0.1:40000"), netip.MustParseAddrPort("127.0.0.1:8318")).passedOn {
		t.Error("a call while a tailscaled runs whose open files core could not list (not for lack of permission): counted as from this machine")
	}
}

func TestRunsUserspaceNetworking(t *testing.T) {
	distroRoot = t.TempDir()
	t.Cleanup(func() { distroRoot = "/" })
	for _, c := range []struct {
		args []string
		want bool
	}{
		{[]string{"--tun=userspace-networking"}, true},
		{[]string{"-tun=userspace-networking"}, true},
		{[]string{"--state", "/var/lib/tailscale/tailscaled.state", "--tun", "userspace-networking"}, true},
		{[]string{"-tun", "userspace-networking", "--socks5-server=localhost:1055"}, true},
		{[]string{"--tun=tailscale0,userspace-networking"}, true},
		{[]string{"--tun=userspace-networking,tailscale0"}, true},
		{[]string{"--tun=userspace-networking", "--tun=tailscale0"}, false},
		{[]string{"--tun=tailscale0"}, false},
		{[]string{"--tun=userspace-networking-x"}, false},
		{[]string{"--", "--tun=userspace-networking"}, false},
		{[]string{"--tunnel=userspace-networking"}, false},
		{[]string{"--tun"}, false},
		{nil, false},
	} {
		if got := runsUserspaceNetworking(c.args); got != c.want {
			t.Errorf("%q: %v, want %v", c.args, got, c.want)
		}
	}
}
