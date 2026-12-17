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

const dialAsTailscaled = "SERVERTEST_DIAL_AS_TAILSCALED"

func init() {
	if addr := os.Getenv(dialAsTailscaled); addr != "" {
		os.Exit(callAsTailscaled(addr))
	}
}

func callAsTailscaled(addr string) int {
	c, err := net.Dial("tcp", addr)
	if err != nil {
		return 2
	}
	defer c.Close()
	fmt.Fprintf(c, "GET %s/ping HTTP/1.1\r\nHost: %s\r\nAuthorization: Bearer right-key\r\nConnection: close\r\n\r\n", ManagementPrefix, addr)
	res, err := http.ReadResponse(bufio.NewReader(c), nil)
	if err != nil {
		return 3
	}
	body, _ := io.ReadAll(res.Body)
	fmt.Printf("%d %s", res.StatusCode, body)
	return 0
}

func TestACallFromAUserspaceTailscaledIsNotFromThisMachine(t *testing.T) {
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
	for _, c := range []struct {
		name string
		args []string
		want string
	}{
		{"tailscaled", []string{"--state=mem:", "--tun=userspace-networking"}, "403"},
		{"tailscaled", []string{"--tun", "userspace-networking", "--socket=" + filepath.Join(dir, "sock")}, "403"},
		{"tailscaled", []string{"--tun=userspace-networking", "--tun=tailscale0"}, "204"},
		{"tailscaled", nil, "204"},
		{"tailscale", []string{"--tun=userspace-networking"}, "204"},
	} {
		prog := filepath.Join(dir, c.name)
		os.Remove(prog)
		if err := os.Symlink(exe, prog); err != nil {
			t.Fatal(err)
		}
		forgetDaemons()
		cmd := exec.CommandContext(context.Background(), prog, c.args...)
		cmd.Env = append(os.Environ(), dialAsTailscaled+"="+ln.Addr().String())
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("%s %v: %v %s", c.name, c.args, err, out)
		}
		if got, _, _ := strings.Cut(string(out), " "); got != c.want {
			t.Errorf("a call from %s %v: %s, want %s", c.name, c.args, out, c.want)
		}
	}
}

func TestHeldByUserspaceTailscale(t *testing.T) {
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
	for _, c := range []struct {
		name  string
		table string
		procs []proc
		want  bool
	}{
		{"tailscaled in userspace networking holds the other end", row(os.Getuid(), "777"), []proc{{"100", "tailscaled", userspace, []string{"12", "777"}, false}}, true},
		{"a tailscaled with a TUN device holds it", row(os.Getuid(), "777"), []proc{{"100", "tailscaled", []string{"/usr/sbin/tailscaled"}, []string{"777"}, false}}, false},
		{"another program holds it", row(os.Getuid(), "777"), []proc{{"100", "tailscaled", userspace, []string{"12"}, false}, {"101", "curl", []string{"curl"}, []string{"777"}, false}}, false},
		{"no such connection", "", []proc{{"100", "tailscaled", userspace, []string{"777"}, false}}, false},
		{"no tailscaled", row(os.Getuid(), "777"), []proc{{"101", "curl", []string{"curl", "--tun=userspace-networking"}, []string{"777"}, false}}, false},
		{"tailscaled's open files hidden, the connection its user's", row(os.Getuid(), "777"), []proc{{"100", "tailscaled", userspace, []string{"777"}, true}}, true},
		{"tailscaled's open files hidden, the connection another user's", row(os.Getuid()+1, "777"), []proc{{"100", "tailscaled", userspace, []string{"777"}, true}}, false},
	} {
		if c.procs[0].hidden && os.Geteuid() == 0 {
			t.Logf("%s: skipped, root reads every process's open files", c.name)
			continue
		}
		root := t.TempDir()
		if err := os.MkdirAll(filepath.Join(root, "net"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, "net", "tcp"), []byte(header+c.table), 0o644); err != nil {
			t.Fatal(err)
		}
		for _, p := range c.procs {
			fds := filepath.Join(root, p.pid, "fd")
			if err := os.MkdirAll(fds, 0o755); err != nil {
				t.Fatal(err)
			}
			os.WriteFile(filepath.Join(root, p.pid, "comm"), []byte(p.comm+"\n"), 0o644)
			os.WriteFile(filepath.Join(root, p.pid, "cmdline"), []byte(strings.Join(p.args, "\x00")+"\x00"), 0o644)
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
		procRoot = root
		got := heldByUserspaceTailscale(peer, local)
		procRoot = "/proc"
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
	if heldByUserspaceTailscale(peer, local) {
		t.Fatal("a connection tailscaled does not hold counts as its")
	}
	if err := os.RemoveAll(filepath.Join(root, "100")); err != nil {
		t.Fatal(err)
	}
	daemon("200", "777")
	if !heldByUserspaceTailscale(peer, local) {
		t.Error("the connection of a tailscaled started after the last look, while the one seen then is gone: not counted as its")
	}
}

func TestAsksUserspaceNetworking(t *testing.T) {
	for _, c := range []struct {
		args []string
		want bool
	}{
		{[]string{"--tun=userspace-networking"}, true},
		{[]string{"-tun=userspace-networking"}, true},
		{[]string{"--state", "/var/lib/tailscale/tailscaled.state", "--tun", "userspace-networking"}, true},
		{[]string{"-tun", "userspace-networking", "--socks5-server=localhost:1055"}, true},
		{[]string{"--tun=userspace-networking", "--tun=tailscale0"}, false},
		{[]string{"--tun=tailscale0"}, false},
		{[]string{"--", "--tun=userspace-networking"}, false},
		{[]string{"--tunnel=userspace-networking"}, false},
		{[]string{"--tun"}, false},
		{nil, false},
	} {
		if got := asksUserspaceNetworking(c.args); got != c.want {
			t.Errorf("%q: %v, want %v", c.args, got, c.want)
		}
	}
}
