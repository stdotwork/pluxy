//go:build linux

package server

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const (
	dialAsTailscaled = "SERVERTEST_DIAL_AS_TAILSCALED"
	halfCloseAfter   = "SERVERTEST_HALF_CLOSE"
	idleAsTailscaled = "SERVERTEST_IDLE_AS_TAILSCALED"
)

func init() {
	if addr := os.Getenv(dialAsTailscaled); addr != "" {
		os.Exit(callAsTailscaled(addr, os.Getenv(halfCloseAfter) != ""))
	}
	if os.Getenv(idleAsTailscaled) != "" {
		io.Copy(io.Discard, os.Stdin)
		os.Exit(0)
	}
}

func callAsTailscaled(addr string, halfClose bool) int {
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

	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	call := func(name string, args []string, halfClose bool) string {
		t.Helper()
		prog := filepath.Join(dir, name)
		os.Remove(prog)
		if err := os.Symlink(exe, prog); err != nil {
			t.Fatal(err)
		}
		forgetDaemons()
		cmd := exec.CommandContext(context.Background(), prog, args...)
		cmd.Env = append(os.Environ(), dialAsTailscaled+"="+ln.Addr().String())
		if halfClose {
			cmd.Env = append(cmd.Env, halfCloseAfter+"=1")
		}
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("%s %v: %v %s", name, args, err, out)
		}
		code, _, _ := strings.Cut(string(out), " ")
		return code
	}
	for _, c := range []struct {
		name string
		args []string
		want string
	}{
		{"tailscaled", []string{"--state=mem:", "--tun=userspace-networking"}, "403"},
		{"tailscaled", []string{"--tun", "userspace-networking", "--socket=" + filepath.Join(dir, "sock")}, "403"},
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

	daemon := filepath.Join(dir, "idle", "tailscaled")
	if err := os.MkdirAll(filepath.Dir(daemon), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(exe, daemon); err != nil {
		t.Fatal(err)
	}
	idle := exec.CommandContext(context.Background(), daemon, "--tun=userspace-networking")
	idle.Env = append(os.Environ(), idleAsTailscaled+"=1")
	stdin, err := idle.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := idle.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { stdin.Close(); idle.Wait() })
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
		hidden    bool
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
		{"tailscaled in userspace networking holds the other end", row(me, "777"), []proc{{"100", "tailscaled", userspace, []string{"12", "777"}, false}}, nil, true},
		{"a tailscaled with a TUN device holds it", row(me, "777"), []proc{{"100", "tailscaled", tun, []string{"777"}, false}}, nil, true},
		{"a tailscaled with no flags holds it", row(me, "777"), []proc{{"100", "tailscaled", plain, []string{"777"}, false}}, nil, true},
		{"another program holds it", row(me, "777"), []proc{{"100", "tailscaled", userspace, []string{"12"}, false}, {"101", "curl", []string{"curl"}, []string{"777"}, false}}, nil, false},
		{"no such connection while a userspace tailscaled runs", "", []proc{{"100", "tailscaled", userspace, []string{"777"}, false}}, nil, true},
		{"no such connection while a TUN tailscaled whose open files core reads runs", "", []proc{{"100", "tailscaled", tun, []string{"777"}, false}}, nil, true},
		{"no such connection, no tailscaled", "", []proc{{"101", "curl", []string{"curl"}, nil, false}}, nil, false},
		{"no tailscaled", row(me, "777"), []proc{{"101", "curl", []string{"curl", "--tun=userspace-networking"}, []string{"777"}, false}}, nil, false},
		{"tailscaled's open files hidden, the connection its user's", row(me, "777"), []proc{{"100", "tailscaled", userspace, []string{"777"}, true}}, nil, true},
		{"tailscaled's open files hidden, the connection another user's", row(other, "777"), []proc{{"100", "tailscaled", userspace, []string{"777"}, true}}, nil, false},
		{"TUN tailscaled's open files hidden, the connection its user's", row(me, "777"), []proc{{"100", "tailscaled", tun, []string{"777"}, true}}, nil, false},
		{"TUN tailscaled's open files hidden, no such connection", "", []proc{{"100", "tailscaled", tun, []string{"777"}, true}}, nil, false},
		{"hidden TUN tailscaled of the connection's user, beside a userspace one that does not hold it", row(me, "777"), []proc{{"100", "tailscaled", tun, []string{"777"}, true}, {"101", "tailscaled", userspace, []string{"12"}, false}}, nil, false},
		{"hidden, a TUN device tried before userspace networking", row(me, "777"), []proc{{"100", "tailscaled", []string{"tailscaled", "--tun=tailscale0,userspace-networking"}, []string{"777"}, true}}, nil, true},
		{"hidden, no flags, on Synology", row(me, "777"), []proc{{"100", "tailscaled", plain, []string{"777"}, true}}, synology, true},
		{"hidden, no flags, in ChromeOS's Linux container", row(me, "777"), []proc{{"100", "tailscaled", plain, []string{"777"}, true}}, crostini, true},
		{"hidden, no flags, elsewhere", row(me, "777"), []proc{{"100", "tailscaled", plain, []string{"777"}, true}}, nil, false},
	} {
		if c.procs[0].hidden && os.Geteuid() == 0 {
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
			if p.hidden {
				os.Chmod(fds, 0)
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
		got := heldByTailscale(peer, local)
		procRoot, distroRoot = "/proc", "/"
		if got != c.want {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}

func forgetDaemons() {
	daemons.Lock()
	daemons.at = time.Time{}
	daemons.Unlock()
}

func TestARestartedTailscaledIsFoundAtOnce(t *testing.T) {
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
	daemon := func(pid string, sockets ...string) {
		write(pid+"/comm", "tailscaled\n")
		write(pid+"/cmdline", "tailscaled\x00--tun=userspace-networking\x00")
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
	t.Cleanup(func() { procRoot = "/proc" })
	peer, local := netip.MustParseAddrPort("127.0.0.1:40000"), netip.MustParseAddrPort("127.0.0.1:8318")

	daemon("100", "12")
	if heldByTailscale(peer, local) {
		t.Fatal("a connection tailscaled does not hold counts as its")
	}
	if err := os.RemoveAll(filepath.Join(root, "100")); err != nil {
		t.Fatal(err)
	}
	daemon("200", "777")
	if !heldByTailscale(peer, local) {
		t.Error("the connection of a tailscaled started after the last look, while the one seen then is gone: not counted as its")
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

func TestATailscaledStartedAfterALookWithNoneIsFoundSoon(t *testing.T) {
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
	procRoot = root
	t.Cleanup(func() { procRoot = "/proc" })
	peer, local := netip.MustParseAddrPort("127.0.0.1:40000"), netip.MustParseAddrPort("127.0.0.1:8318")

	forgetDaemons()
	if heldByTailscale(peer, local) {
		t.Fatal("held by a tailscaled while none runs")
	}
	write("100/comm", "tailscaled\n")
	write("100/cmdline", "tailscaled\x00--tun=userspace-networking\x00")
	if err := os.MkdirAll(filepath.Join(root, "100", "fd"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("socket:[777]", filepath.Join(root, "100", "fd", "3")); err != nil {
		t.Fatal(err)
	}
	daemons.Lock()
	daemons.at = daemons.at.Add(-noDaemonsReused)
	daemons.Unlock()
	if !heldByTailscale(peer, local) {
		t.Errorf("a tailscaled started %v after a look that found none: not seen", noDaemonsReused)
	}
}
