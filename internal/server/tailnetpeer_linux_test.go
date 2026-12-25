//go:build linux

package server

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/internal/testenv"
)

type fakeLocalAPI struct {
	mu      sync.Mutex
	devices map[string]string
	asked   atomic.Int64
	reply   func(w http.ResponseWriter, addr string) bool
}

func (f *fakeLocalAPI) name(conn net.Conn, device string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.devices[conn.LocalAddr().String()] = device
}

func (f *fakeLocalAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.asked.Add(1)
	if r.Host != "local-tailscaled.sock" || r.URL.Path != "/localapi/v0/whois" || r.FormValue("proto") != "tcp" {
		http.Error(w, "invalid localapi request", http.StatusForbidden)
		return
	}
	addr := r.FormValue("addr")
	if f.reply != nil && f.reply(w, addr) {
		return
	}
	f.mu.Lock()
	device, ok := f.devices[addr]
	f.mu.Unlock()
	if !ok {
		http.Error(w, "no match for IP:port", http.StatusNotFound)
		return
	}
	json.NewEncoder(w).Encode(map[string]any{
		"Node":        map[string]any{"Name": "device.tail.lab.", "Addresses": []string{"fd7a:115c:a1e0::9/128", device + "/32"}},
		"UserProfile": map[string]any{"LoginName": "someone@example.com"},
	})
}

type tailnetRig struct {
	t      *testing.T
	api    *fakeLocalAPI
	addr   string
	shown  chan string
	here   chan bool
	daemon string
	sock   string
	apiLn  net.Listener
}

func newTailnetRig(t *testing.T, listenedByTailscaled bool) *tailnetRig {
	t.Helper()
	return newTailnetRigWith(t, listenedByTailscaled, &Config{ManagementKey: "right-key", ManagementAllowRemote: true})
}

func newTailnetRigWith(t *testing.T, listenedByTailscaled bool, cfg *Config) *tailnetRig {
	t.Helper()
	sock := filepath.Join(testenv.Dir(t), "tailscaled.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	api := &fakeLocalAPI{devices: map[string]string{}}
	apiSrv := &http.Server{Handler: api, ReadHeaderTimeout: 10 * time.Second}
	go apiSrv.Serve(ln)
	t.Cleanup(func() { apiSrv.Close() })

	pid := fmt.Sprint(os.Getpid())
	if !listenedByTailscaled {
		pid = "1"
	}
	root := t.TempDir()
	for _, err := range []error{
		os.Symlink("/proc/net", filepath.Join(root, "net")),
		os.Mkdir(filepath.Join(root, pid), 0o755),
		os.WriteFile(filepath.Join(root, pid, "comm"), []byte("tailscaled\n"), 0o644),
		os.WriteFile(filepath.Join(root, pid, "cmdline"), []byte("/usr/sbin/tailscaled\x00--tun=userspace-networking\x00--socket\x00"+sock+"\x00"), 0o644),
		os.Symlink(fmt.Sprintf("/proc/%d/fd", os.Getpid()), filepath.Join(root, pid, "fd")),
	} {
		if err != nil {
			t.Fatal(err)
		}
	}
	procRoot = root
	forgetDaemons()
	t.Cleanup(func() { procRoot = "/proc"; forgetDaemons() })
	quietUntil := func(at time.Time) { whois.Lock(); whois.quietUntil = at; whois.Unlock() }
	quietUntil(time.Time{})
	t.Cleanup(func() { quietUntil(time.Time{}) })

	rig := &tailnetRig{t: t, api: api, shown: make(chan string, 1), here: make(chan bool, 1), daemon: pid, sock: sock, apiLn: ln}
	m := NewManagement(func() *Config { return cfg }, nil, nil)
	m.Handle("GET /ping", func(w http.ResponseWriter, r *http.Request) {
		rig.shown <- ClientIP(r).String()
		rig.here <- FromThisMachine(r)
		w.WriteHeader(http.StatusNoContent)
	})
	tcp, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: WithClientIP(func() *Config { return cfg }, m), ConnContext: ConnContext, ReadHeaderTimeout: 10 * time.Second}
	go srv.Serve(tcp)
	t.Cleanup(func() { srv.Close() })
	rig.addr = tcp.Addr().String()
	return rig
}

type tailnetCall struct {
	code       int
	retryAfter string
	shown      string
	body       string
}

func (rig *tailnetRig) call(device, key string, headers ...string) tailnetCall {
	rig.t.Helper()
	c, err := net.Dial("tcp4", rig.addr)
	if err != nil {
		rig.t.Fatal(err)
	}
	defer c.Close()
	if device != "" {
		rig.api.name(c, device)
	}
	return rig.send(c, key, headers...)
}

func (rig *tailnetRig) send(c net.Conn, key string, headers ...string) tailnetCall {
	rig.t.Helper()
	fmt.Fprintf(c, "GET %s/ping HTTP/1.1\r\nHost: x\r\nAuthorization: Bearer %s\r\n", ManagementPrefix, key)
	for _, h := range headers {
		fmt.Fprintf(c, "%s\r\n", h)
	}
	fmt.Fprint(c, "\r\n")
	res, err := http.ReadResponse(bufio.NewReader(c), nil)
	if err != nil {
		rig.t.Fatal(err)
	}
	body, _ := io.ReadAll(res.Body)
	res.Body.Close()
	got := tailnetCall{code: res.StatusCode, retryAfter: res.Header.Get("Retry-After"), body: string(body)}
	if res.StatusCode == http.StatusNoContent {
		got.shown = <-rig.shown
		if <-rig.here {
			rig.t.Errorf("a call tailscaled passed on counted as from this machine")
		}
	}
	return got
}

func TestEachTailnetDeviceTailscaledPassesOnHasItsOwnCount(t *testing.T) {
	rig := newTailnetRig(t, true)
	if got := rig.call("100.64.0.2", "right-key"); got.code != http.StatusNoContent || got.shown != "100.64.0.2" {
		t.Errorf("device 100.64.0.2 with the right key: %d, shown at %s; want 204 at 100.64.0.2", got.code, got.shown)
	}
	for i := range lockoutFailures {
		if got := rig.call("100.64.0.2", anotherWrongKey()); got.code != http.StatusUnauthorized {
			t.Fatalf("wrong key %d from 100.64.0.2: %d, want 401", i+1, got.code)
		}
	}
	if got := rig.call("100.64.0.2", "right-key"); got.code != http.StatusForbidden || got.retryAfter != "1800" {
		t.Errorf("device 100.64.0.2 after %d wrong keys, with the right key: %d, Retry-After %q; want 403 and 1800", lockoutFailures, got.code, got.retryAfter)
	}
	if got := rig.call("100.64.0.4", "right-key"); got.code != http.StatusNoContent || got.shown != "100.64.0.4" {
		t.Errorf("device 100.64.0.4 while 100.64.0.2 is blocked: %d, shown at %s; want 204 at 100.64.0.4", got.code, got.shown)
	}

	c, err := net.Dial("tcp4", rig.addr)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	rig.api.name(c, "100.64.0.4")
	asked := rig.api.asked.Load()
	for range 3 {
		rig.send(c, "right-key")
	}
	if n := rig.api.asked.Load() - asked; n != 1 {
		t.Errorf("three calls on one connection asked tailscaled %d times, want once", n)
	}
}

func TestACallTailscaledCannotNameStaysOnTheSharedCount(t *testing.T) {
	rig := newTailnetRig(t, true)
	if got := rig.call("", "right-key"); got.code != http.StatusNoContent || got.shown != "127.0.0.1" {
		t.Fatalf("a call tailscaled names no device for: %d, shown at %s; want 204 at 127.0.0.1", got.code, got.shown)
	}
	asked := rig.api.asked.Load()
	if got := rig.call("100.64.0.2", "right-key"); got.shown != "127.0.0.1" || rig.api.asked.Load() != asked {
		t.Errorf("a named device's call right after a lookup that failed: shown at %s, tailscaled asked %d more times; want 127.0.0.1 and not asked", got.shown, rig.api.asked.Load()-asked)
	}
	for i := range lockoutFailures + 1 {
		if got := rig.call("100.64.0.2", anotherWrongKey()); got.code != http.StatusUnauthorized {
			t.Fatalf("wrong key %d while lookups pause: %d, want 401 on the shared count of %d", i+1, got.code, lockoutProxyFailures)
		}
	}

	whois.Lock()
	whois.quietUntil = time.Now()
	whois.Unlock()
	if got := rig.call("100.64.0.2", "right-key"); got.code != http.StatusNoContent || got.shown != "100.64.0.2" {
		t.Errorf("a named device once lookups resume: %d, shown at %s; want 204 at 100.64.0.2", got.code, got.shown)
	}
}

func TestATailnetDeviceIsNamedOnlyByTheTailscaledThatPassedItOn(t *testing.T) {
	rig := newTailnetRig(t, false)
	if got := rig.call("100.64.0.2", "right-key"); got.code != http.StatusNoContent || got.shown != "127.0.0.1" {
		t.Errorf("a whois socket another process listens on: %d, shown at %s; want 204 at 127.0.0.1", got.code, got.shown)
	}
	if rig.api.asked.Load() != 0 {
		t.Errorf("asked for a device on a socket that tailscaled (process %s) does not listen on", rig.daemon)
	}
}

func TestATailscaledOfAnotherUserIsNotTrustedToNameADevice(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("the fake tailscaled listens as this test's user, and root's is trusted")
	}
	rig := newTailnetRig(t, true)
	anotherUser := func() int { return os.Geteuid() + 1 }
	coreUID = anotherUser
	t.Cleanup(func() { coreUID = os.Geteuid })
	if got := rig.call("100.64.0.2", "right-key"); got.code != http.StatusNoContent || got.shown != "127.0.0.1" {
		t.Errorf("a tailscaled of uid %d while core runs as uid %d names 100.64.0.2: %d, shown at %s; want 204 at 127.0.0.1", os.Geteuid(), coreUID(), got.code, got.shown)
	}
	coreUID = os.Geteuid
	if got := rig.call("100.64.0.2", "right-key"); got.shown != "100.64.0.2" {
		t.Errorf("core's own user's tailscaled right after one of another user was refused: shown at %s, want 100.64.0.2 with no pause", got.shown)
	}
	coreUID = anotherUser
	for i := range lockoutProxyFailures {
		if got := rig.call(fmt.Sprintf("100.64.1.%d", 10+i), anotherWrongKey()); got.code != http.StatusUnauthorized {
			t.Fatalf("wrong key %d through a tailscaled of another user, a new device named each time: %d, want 401", i+1, got.code)
		}
	}
	if got := rig.call("100.64.1.200", anotherWrongKey()); got.code != http.StatusForbidden || got.retryAfter != "1800" {
		t.Errorf("wrong key %d through a tailscaled of another user, a new device named each time: %d, Retry-After %q; want 403 and 1800, the shared count of %d", lockoutProxyFailures+1, got.code, got.retryAfter, lockoutProxyFailures)
	}
}

func TestACoreRunningAsTheOverflowUserTrustsOnlyRootsTailscaled(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("the fake tailscaled listens as this test's user, and root's is trusted")
	}
	rig := newTailnetRig(t, true)
	prevOverflow, prevMapsEvery := overflowUID, userNamespaceMapsEveryUID
	t.Cleanup(func() { overflowUID, userNamespaceMapsEveryUID = prevOverflow, prevMapsEvery })
	overflowUID = os.Geteuid
	userNamespaceMapsEveryUID = func() bool { return false }
	if got := rig.call("100.64.0.2", "right-key"); got.code != http.StatusNoContent || got.shown != "127.0.0.1" {
		t.Errorf("core running as the overflow uid %d in a namespace that leaves users unmapped, a tailscaled that reads as the same uid names 100.64.0.2: %d, shown at %s; want 204 at 127.0.0.1", os.Geteuid(), got.code, got.shown)
	}
	userNamespaceMapsEveryUID = func() bool { return true }
	if got := rig.call("100.64.0.2", "right-key"); got.shown != "100.64.0.2" {
		t.Errorf("core running as the overflow uid %d in a namespace that maps every uid, a tailscaled of the same uid: shown at %s, want 100.64.0.2", os.Geteuid(), got.shown)
	}
	overflowUID = prevOverflow
	userNamespaceMapsEveryUID = func() bool { return false }
	if got := rig.call("100.64.0.2", "right-key"); got.shown != "100.64.0.2" {
		t.Errorf("core running as uid %d, not the overflow uid, and a tailscaled of the same uid: shown at %s, want 100.64.0.2", os.Geteuid(), got.shown)
	}
}

func TestALookupThatTimesOutOrOutlivesTheConnectionStaysOnTheSharedCount(t *testing.T) {
	rig := newTailnetRig(t, true)
	var conn net.Conn
	rig.api.reply = func(w http.ResponseWriter, addr string) bool {
		if conn != nil && addr == conn.LocalAddr().String() {
			conn.(*net.TCPConn).SetLinger(0)
			conn.Close()
			time.Sleep(50 * time.Millisecond)
		}
		return false
	}
	c, err := net.Dial("tcp4", rig.addr)
	if err != nil {
		t.Fatal(err)
	}
	conn = c
	rig.api.name(c, "100.64.0.2")
	fmt.Fprintf(c, "GET %s/ping HTTP/1.1\r\nHost: x\r\nAuthorization: Bearer right-key\r\n\r\n", ManagementPrefix)
	select {
	case shown := <-rig.shown:
		<-rig.here
		if shown != "127.0.0.1" {
			t.Errorf("a connection closed while tailscaled named its device: shown at %s, want 127.0.0.1", shown)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the call never reached the handler")
	}

	rig.api.reply = func(w http.ResponseWriter, addr string) bool {
		time.Sleep(whoisWait + 200*time.Millisecond)
		return false
	}
	start := time.Now()
	if got := rig.call("100.64.0.2", "right-key"); got.code != http.StatusNoContent || got.shown != "127.0.0.1" {
		t.Errorf("a whois that takes longer than %s: %d, shown at %s; want 204 at 127.0.0.1", whoisWait, got.code, got.shown)
	}
	if took := time.Since(start); took > whoisWait+500*time.Millisecond {
		t.Errorf("a whois that never answered held the call for %s", took)
	}
}

func TestDeviceAddress(t *testing.T) {
	for _, c := range []struct {
		in   []string
		want string
	}{
		{[]string{"100.64.0.2/32", "fd7a:115c:a1e0::2/128"}, "100.64.0.2"},
		{[]string{"fd7a:115c:a1e0::2/128", "100.64.0.2/32"}, "100.64.0.2"},
		{[]string{"fd7a:115c:a1e0::2/128"}, "fd7a:115c:a1e0::2"},
		{[]string{"127.0.0.1/32", "::1/128", "0.0.0.0/0", "fe80::1/128"}, "invalid IP"},
		{[]string{"not an address"}, "invalid IP"},
		{nil, "invalid IP"},
	} {
		a, ok := deviceAddress(c.in)
		if a.String() != c.want || ok != (c.want != "invalid IP") {
			t.Errorf("%q: %s %v, want %s", c.in, a, ok, c.want)
		}
	}
}

func TestLocalAPISockets(t *testing.T) {
	distroRoot, procRoot = t.TempDir(), t.TempDir()
	t.Cleanup(func() { distroRoot, procRoot = "/", "/proc" })
	place := func(path string, folder bool) {
		t.Helper()
		full := filepath.Join(distroRoot, path)
		if !folder {
			full = filepath.Dir(full)
		}
		if err := os.MkdirAll(full, 0o755); err != nil {
			t.Fatal(err)
		}
		if !folder {
			if err := os.WriteFile(filepath.Join(distroRoot, path), nil, 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := os.MkdirAll(filepath.Join(procRoot, "100"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("/srv/ts", filepath.Join(procRoot, "100", "cwd")); err != nil {
		t.Fatal(err)
	}
	check := func(what string, d tailscaled, want ...string) {
		t.Helper()
		if got := d.localAPISockets(); !slices.Equal(got, want) {
			t.Errorf("%s: %q, want %q", what, got, want)
		}
	}
	under := func(path string) string { return filepath.Join(distroRoot, path) }

	check("--socket=/tmp/tailscaled.sock", tailscaled{pid: "100", socket: "/tmp/tailscaled.sock"}, "/tmp/tailscaled.sock")
	check("--socket=run/ts.sock, run from /srv/ts", tailscaled{pid: "100", socket: "run/ts.sock"}, "/srv/ts/run/ts.sock")
	check("no --socket, no /var/run, run from /srv/ts", tailscaled{pid: "100"}, "/srv/ts/tailscaled.sock")
	place("var/run", true)
	check("no --socket", tailscaled{pid: "100"}, under("var/run/tailscale/tailscaled.sock"))
	place("gokrazy", true)
	check("no --socket, on Gokrazy", tailscaled{pid: "100"}, under("perm/tailscaled/tailscaled.sock"))
	place("etc/config/uLinux.conf", false)
	check("no --socket, on QNAP", tailscaled{pid: "100"}, under("tmp/tailscale/tailscaled.sock"))
	place("etc/debian_version", false)
	check("no --socket, on Debian with QNAP's file", tailscaled{pid: "100"}, under("var/run/tailscale/tailscaled.sock"))
	place("usr/syno", true)
	check("no --socket, on Synology", tailscaled{pid: "100"}, under("var/packages/Tailscale/var/tailscaled.sock"), under("var/packages/Tailscale/etc/tailscaled.sock"))
}

func TestOnlyATailscaledThatFellBackToUserspaceNetworkingIsAskedToNameADevice(t *testing.T) {
	distroRoot, procRoot = t.TempDir(), t.TempDir()
	t.Cleanup(func() { distroRoot, procRoot = "/", "/proc" })
	const header = "Inter-|   Receive                                                |  Transmit\n" +
		" face |bytes    packets errs drop fifo frame compressed multicast|bytes    packets errs drop fifo colls carrier compressed\n"
	const lo = "    lo: 1048 12 0 0 0 0 0 0 1048 12 0 0 0 0 0 0\n"
	const tailscale0 = "tailscale0: 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0\n"
	for _, c := range []struct {
		name, tun, devices string
		synology, want     bool
	}{
		{"--tun=userspace-networking", "userspace-networking", header + lo + tailscale0, false, true},
		{"--tun=tailscale0", "tailscale0", header + lo + tailscale0, false, false},
		{"--tun=tailscale0,userspace-networking, tailscale0 made", "tailscale0,userspace-networking", header + lo + tailscale0, false, false},
		{"--tun=tailscale0,userspace-networking, no tailscale0", "tailscale0,userspace-networking", header + lo, false, true},
		{"--tun=tailscale0,userspace-networking, its network devices not readable", "tailscale0,userspace-networking", "", false, true},
		{"--tun=tap:ts0:br0,userspace-networking, ts0 made", "tap:ts0:br0,userspace-networking", header + lo + "   ts0: 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0\n", false, false},
		{"no --tun on Synology, tailscale0 made", "", header + lo + tailscale0, true, false},
		{"no --tun on Synology, no tailscale0", "", header + lo, true, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			if err := os.RemoveAll(filepath.Join(distroRoot, "usr")); err != nil {
				t.Fatal(err)
			}
			if c.synology {
				if err := os.MkdirAll(filepath.Join(distroRoot, "usr", "syno"), 0o755); err != nil {
					t.Fatal(err)
				}
			}
			dir := filepath.Join(procRoot, "100")
			if err := os.RemoveAll(dir); err != nil {
				t.Fatal(err)
			}
			if err := os.MkdirAll(filepath.Join(dir, "net"), 0o755); err != nil {
				t.Fatal(err)
			}
			args := "/usr/sbin/tailscaled\x00"
			if c.tun != "" {
				args += "--tun=" + c.tun + "\x00"
			}
			files := map[string]string{"comm": "tailscaled\n", "cmdline": args}
			if c.devices != "" {
				files["net/dev"] = c.devices
			}
			for name, content := range files {
				if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			list := runningTailscaleds()
			if len(list) != 1 {
				t.Fatalf("found %d tailscaleds, want 1", len(list))
			}
			if mayUse := c.synology || strings.Contains(c.tun, userspaceTunName); list[0].userspace != mayUse {
				t.Errorf("taken as one that may use userspace networking %v, want %v", list[0].userspace, mayUse)
			}
			if list[0].netstack != c.want {
				t.Errorf("asked to name a device %v, want %v", list[0].netstack, c.want)
			}
		})
	}
}

func TestCoreAsksTailscaledOneLookupAtATime(t *testing.T) {
	rig := newTailnetRig(t, true)
	var inFlight, most atomic.Int64
	rig.api.reply = func(w http.ResponseWriter, addr string) bool {
		n := inFlight.Add(1)
		for m := most.Load(); n > m && !most.CompareAndSwap(m, n); m = most.Load() {
		}
		time.Sleep(20 * time.Millisecond)
		inFlight.Add(-1)
		return false
	}
	var wg sync.WaitGroup
	for i := range 8 {
		c, err := net.Dial("tcp4", rig.addr)
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		rig.api.name(c, fmt.Sprintf("100.64.0.%d", 10+i))
		wg.Go(func() {
			fmt.Fprintf(c, "GET %s/ping HTTP/1.1\r\nHost: x\r\nAuthorization: Bearer right-key\r\n\r\n", ManagementPrefix)
			if res, err := http.ReadResponse(bufio.NewReader(c), nil); err == nil {
				res.Body.Close()
			}
		})
	}
	go func() {
		for range rig.shown {
			<-rig.here
		}
	}()
	wg.Wait()
	if rig.api.asked.Load() != 8 || most.Load() != 1 {
		t.Errorf("8 connections at once: tailscaled asked %d times, at most %d at a time; want 8, one at a time", rig.api.asked.Load(), most.Load())
	}
}

func TestACallTailscaledCouldNotBeAskedAboutYetIsAskedAboutOnTheConnectionsNextCall(t *testing.T) {
	rig := newTailnetRig(t, true)
	pause := func(until time.Time) { whois.Lock(); whois.quietUntil = until; whois.Unlock() }
	dial := func(device string) net.Conn {
		t.Helper()
		c, err := net.Dial("tcp4", rig.addr)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { c.Close() })
		if device != "" {
			rig.api.name(c, device)
		}
		return c
	}

	pause(time.Now().Add(time.Hour))
	c := dial("100.64.0.2")
	if got := rig.send(c, "right-key"); got.shown != "127.0.0.1" || rig.api.asked.Load() != 0 {
		t.Fatalf("a call during the pause: shown at %s, tailscaled asked %d times; want 127.0.0.1, not asked", got.shown, rig.api.asked.Load())
	}
	pause(time.Time{})
	for i := range 2 {
		if got := rig.send(c, "right-key"); got.shown != "100.64.0.2" {
			t.Errorf("call %d on that connection after the pause: shown at %s, want 100.64.0.2", i+2, got.shown)
		}
	}
	if n := rig.api.asked.Load(); n != 1 {
		t.Errorf("two calls on that connection after the pause asked tailscaled %d times, want once", n)
	}

	whois.turn <- struct{}{}
	c = dial("100.64.0.3")
	asked := rig.api.asked.Load()
	if got := rig.send(c, "right-key"); got.shown != "127.0.0.1" || rig.api.asked.Load() != asked {
		t.Errorf("a call whose question waited %s for its turn: shown at %s, tailscaled asked %d times; want 127.0.0.1, not asked", whoisWait, got.shown, rig.api.asked.Load()-asked)
	}
	<-whois.turn
	if got := rig.send(c, "right-key"); got.shown != "100.64.0.3" {
		t.Errorf("the next call on that connection, once the turn is free: shown at %s, want 100.64.0.3", got.shown)
	}

	var slow atomic.Bool
	slow.Store(true)
	rig.api.reply = func(w http.ResponseWriter, addr string) bool {
		if slow.Load() {
			time.Sleep(whoisWait + 200*time.Millisecond)
		}
		return false
	}
	c = dial("100.64.0.4")
	if got := rig.send(c, "right-key"); got.shown != "127.0.0.1" {
		t.Errorf("a call whose question got no answer in time: shown at %s, want 127.0.0.1", got.shown)
	}
	slow.Store(false)
	pause(time.Time{})
	if got := rig.send(c, "right-key"); got.shown != "100.64.0.4" {
		t.Errorf("the next call on that connection, once tailscaled answers: shown at %s, want 100.64.0.4", got.shown)
	}

	pause(time.Time{})
	c = dial("")
	rig.send(c, "right-key")
	asked = rig.api.asked.Load()
	pause(time.Time{})
	rig.api.name(c, "100.64.0.6")
	if got := rig.send(c, "right-key"); got.shown != "127.0.0.1" || rig.api.asked.Load() != asked {
		t.Errorf("the next call on a connection tailscaled named no device for: shown at %s, asked %d more times; want 127.0.0.1, not asked again", got.shown, rig.api.asked.Load()-asked)
	}
}

func TestRequestsOnOneConnectionShareOneQuestion(t *testing.T) {
	var asked atomic.Int64
	answer := askAgainLater
	conns := netip.MustParseAddrPort("127.0.0.1:40000")
	prev := tailscaleHandedOver
	tailscaleHandedOver = func(peer, local netip.AddrPort) handOver {
		if peer != conns {
			return handOver{}
		}
		return handOver{passedOn: true, namePeer: func() (netip.Addr, naming) {
			asked.Add(1)
			time.Sleep(300 * time.Millisecond)
			return netip.MustParseAddr("100.64.0.2"), answer
		}}
	}
	t.Cleanup(func() { tailscaleHandedOver = prev })
	for _, c := range []struct {
		name   string
		answer naming
		shown  string
	}{{"ask again later", askAgainLater, "127.0.0.1"}, {"a device named", named, "100.64.0.2"}} {
		answer = c.answer
		asked.Store(0)
		conn := ConnContext(context.Background(), nil)
		shown := make(chan string, 5)
		start := time.Now()
		var wg sync.WaitGroup
		for range 5 {
			wg.Go(func() {
				r := httptest.NewRequestWithContext(conn, http.MethodGet, "/v1/models", nil)
				r.RemoteAddr = conns.String()
				shown <- clientOf(nil, r).addr.String()
			})
		}
		wg.Wait()
		took := time.Since(start)
		close(shown)
		for got := range shown {
			if got != c.shown {
				t.Errorf("5 requests at once on one connection, the question answering %q: one shown at %s, want %s", c.name, got, c.shown)
			}
		}
		if asked.Load() != 1 || took > 1200*time.Millisecond {
			t.Errorf("5 requests at once on one connection, the question answering %q: asked %d times, slowest took %s; want once, well under 1.5s", c.name, asked.Load(), took.Round(time.Millisecond))
		}
	}
}

func TestADialThatFindsTailscaledsQueueFullIsAskedAboutAgainLater(t *testing.T) {
	rig := newTailnetRig(t, true)
	rig.apiLn.Close()
	fd, err := syscall.Socket(syscall.AF_UNIX, syscall.SOCK_STREAM, 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := syscall.Bind(fd, &syscall.SockaddrUnix{Name: rig.sock}); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Listen(fd, 0); err != nil {
		t.Fatal(err)
	}
	full, err := net.Dial("unix", rig.sock)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := net.Dial("unix", rig.sock); !errors.Is(err, syscall.EAGAIN) {
		t.Fatalf("a second dial to a socket whose queue is full: %v, want EAGAIN", err)
	}

	c, err := net.Dial("tcp4", rig.addr)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	rig.api.name(c, "100.64.0.2")
	if got := rig.send(c, "right-key"); got.shown != "127.0.0.1" {
		t.Errorf("a call while tailscaled's queue is full: shown at %s, want 127.0.0.1", got.shown)
	}

	full.Close()
	syscall.Close(fd)
	os.Remove(rig.sock)
	ln, err := net.Listen("unix", rig.sock)
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: rig.api, ReadHeaderTimeout: 10 * time.Second}
	go srv.Serve(ln)
	t.Cleanup(func() { srv.Close() })
	if got := rig.send(c, "right-key"); got.shown != "100.64.0.2" {
		t.Errorf("the next call on that connection, once tailscaled accepts again: shown at %s, want 100.64.0.2", got.shown)
	}
}

func TestOnlyRootOrCoresOwnUserIsTrustedAndNeverTheOverflowUIDOfANamespaceThatLeavesUsersUnmapped(t *testing.T) {
	prevCore, prevOverflow, prevMapsEvery := coreUID, overflowUID, userNamespaceMapsEveryUID
	t.Cleanup(func() { coreUID, overflowUID, userNamespaceMapsEveryUID = prevCore, prevOverflow, prevMapsEvery })
	coreUID = func() int { return 1000 }
	for _, c := range []struct {
		name      string
		overflow  int
		mapsEvery bool
		trusted   map[uint32]bool
	}{
		{"overflow uid 65534, users unmapped", 65534, false, map[uint32]bool{0: true, 1000: true, 2000: false, 65534: false}},
		{"overflow uid 0, as a host may set it, users unmapped", 0, false, map[uint32]bool{0: false, 1000: true, 2000: false}},
		{"overflow uid 1000, core's own, users unmapped", 1000, false, map[uint32]bool{0: true, 1000: false, 2000: false}},
		{"overflow uid 0, every uid mapped", 0, true, map[uint32]bool{0: true, 1000: true, 2000: false}},
		{"overflow uid 1000, core's own, every uid mapped", 1000, true, map[uint32]bool{0: true, 1000: true, 2000: false}},
		{"overflow uid 65534, every uid mapped", 65534, true, map[uint32]bool{0: true, 1000: true, 2000: false, 65534: false}},
		{"overflow uid not known, every uid mapped", -1, true, map[uint32]bool{0: true, 1000: false, 2000: false, 65534: false}},
		{"overflow uid not known, users unmapped", -1, false, map[uint32]bool{0: false, 1000: false, 2000: false, 65534: false}},
	} {
		overflowUID = func() int { return c.overflow }
		userNamespaceMapsEveryUID = func() bool { return c.mapsEvery }
		for uid, want := range c.trusted {
			if got := trustedListener(uid); got != want {
				t.Errorf("%s, core as uid 1000: a listener of uid %d trusted %v, want %v", c.name, uid, got, want)
			}
		}
	}
}

func TestAUIDMapCoversEveryUIDOnlyWhenNoUIDIsLeftUnmapped(t *testing.T) {
	for _, c := range []struct {
		name   string
		uidMap string
		want   bool
	}{
		{"the initial namespace", "         0          0 4294967295\n", true},
		{"the whole range in two lines", "0 0 1000\n1000 1000 4294966295\n", true},
		{"the whole range in two lines, listed out of order", "1000 1000 4294966295\n0 0 1000\n", true},
		{"only the user that started it", "         0       1000          1\n", false},
		{"a subordinate range", "0 1000 1\n1 100000 65536\n", false},
		{"a gap after the first line", "0 0 1000\n1001 1001 4294966294\n", false},
		{"one uid short at the end", "0 0 4294967294\n", false},
		{"not starting at 0", "1 1 4294967294\n", false},
		{"a namespace with no mapping yet", "", false},
		{"a line that is not three numbers", "0 0\n", false},
		{"a number that is not a uid", "0 0 4294967296\n", false},
	} {
		if got := uidMapCoversEveryUID(c.uidMap); got != c.want {
			t.Errorf("%s: uid_map %q covers every uid %v, want %v", c.name, c.uidMap, got, c.want)
		}
	}
}

func TestAQuestionThatPanicsFreesTheCallsWaitingOnItAndTheConnectionsNextCall(t *testing.T) {
	var calls atomic.Int64
	panicNow := make(chan struct{})
	asking := make(chan struct{})
	prev := tailscaleHandedOver
	tailscaleHandedOver = func(peer, local netip.AddrPort) handOver {
		return handOver{passedOn: true, namePeer: func() (netip.Addr, naming) {
			if calls.Add(1) == 1 {
				close(asking)
				<-panicNow
				panic("tailscaled lookup")
			}
			return netip.MustParseAddr("100.64.0.2"), named
		}}
	}
	t.Cleanup(func() { tailscaleHandedOver = prev })
	conn := ConnContext(context.Background(), nil)
	call := func() string {
		r := httptest.NewRequestWithContext(conn, http.MethodGet, "/v1/models", nil)
		r.RemoteAddr = "127.0.0.1:40000"
		return clientOf(nil, r).addr.String()
	}
	panicked := make(chan struct{})
	go func() {
		defer close(panicked)
		defer func() { _ = recover() }()
		call()
	}()
	<-asking
	waiter := make(chan string, 1)
	go func() { waiter <- call() }()
	f := conn.Value(connFactsKey{}).(*connFacts)
	for deadline := time.Now().Add(3 * time.Second); ; {
		f.naming.Lock()
		waiting := f.asking != nil
		f.naming.Unlock()
		if waiting || time.Now().After(deadline) {
			break
		}
		time.Sleep(time.Millisecond)
	}
	time.Sleep(50 * time.Millisecond)
	close(panicNow)
	<-panicked
	select {
	case got := <-waiter:
		if got != "127.0.0.1" {
			t.Errorf("a call waiting on a question that panicked: shown at %s, want 127.0.0.1 on the shared count", got)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("a call waiting on a question that panicked still waits on it after 3s")
	}
	next := make(chan string, 1)
	go func() { next <- call() }()
	select {
	case got := <-next:
		if got != "100.64.0.2" {
			t.Errorf("the connection's call after a question that panicked: shown at %s, want 100.64.0.2", got)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("the connection's call after a question that panicked still waits on it after 3s")
	}
}

func loopbackTrustedRig(t *testing.T, allowRemote bool) *tailnetRig {
	t.Helper()
	trusted, err := parseTrustedProxies([]string{"127.0.0.0/8"})
	if err != nil {
		t.Fatal(err)
	}
	return newTailnetRigWith(t, true, &Config{ManagementKey: "right-key", ManagementAllowRemote: allowRemote, trusted: trusted})
}

func TestATailnetDeviceCannotClaimThisMachineThroughALoopbackTrustedProxy(t *testing.T) {
	rig := loopbackTrustedRig(t, false)
	for _, claim := range []string{"X-Forwarded-For: 127.0.0.1", "X-Real-IP: 127.0.0.1"} {
		if got := rig.call("", "right-key", claim); got.code != http.StatusForbidden || !strings.Contains(got.body, "remote_disabled") {
			t.Errorf("a call tailscaled passed on with %q, 127.0.0.0/8 in trusted_proxies, remote management off: %d %s; want 403 remote_disabled", claim, got.code, got.body)
		}
	}
}

func TestATailnetDeviceCannotClaimAnAddressThroughALoopbackTrustedProxy(t *testing.T) {
	rig := loopbackTrustedRig(t, true)
	if got := rig.call("", "right-key", "X-Forwarded-For: 198.51.100.7"); got.code != http.StatusNoContent || got.shown != "127.0.0.1" {
		t.Errorf("a call tailscaled passed on claiming 198.51.100.7, 127.0.0.0/8 in trusted_proxies: %d, shown at %s; want 204 at 127.0.0.1", got.code, got.shown)
	}
	for i := range lockoutProxyFailures {
		if got := rig.call("", anotherWrongKey(), fmt.Sprintf("X-Forwarded-For: 198.51.100.%d", 10+i)); got.code != http.StatusUnauthorized {
			t.Fatalf("wrong key %d tailscaled passed on, a new address claimed each time: %d, want 401", i+1, got.code)
		}
	}
	if got := rig.call("", anotherWrongKey(), "X-Forwarded-For: 198.51.100.200"); got.code != http.StatusForbidden || got.retryAfter != "1800" {
		t.Errorf("wrong key %d tailscaled passed on, a new address claimed each time: %d, Retry-After %q; want 403 and 1800, the shared count of %d", lockoutProxyFailures+1, got.code, got.retryAfter, lockoutProxyFailures)
	}
}

func TestTailscaleServeThroughALoopbackTrustedProxyIsCountedPerCallerAsARootProxy(t *testing.T) {
	fakeSocketOwner(t, true)
	rig := loopbackTrustedRig(t, true)
	if got := rig.call("", "right-key", "X-Forwarded-For: 100.64.0.2"); got.code != http.StatusNoContent || got.shown != "127.0.0.1" {
		t.Errorf("a call a root tailscaled passed on for 100.64.0.2, 127.0.0.0/8 in trusted_proxies: %d, shown at %s; want 204 at 127.0.0.1", got.code, got.shown)
	}
	for i := range lockoutFailures {
		if got := rig.call("", anotherWrongKey(), "X-Forwarded-For: 100.64.0.2"); got.code != http.StatusUnauthorized {
			t.Fatalf("wrong key %d a root tailscaled passed on for 100.64.0.2: %d, want 401", i+1, got.code)
		}
	}
	if got := rig.call("", "right-key", "X-Forwarded-For: 100.64.0.2"); got.code != http.StatusForbidden || got.retryAfter != "1800" {
		t.Errorf("100.64.0.2 after %d wrong keys through a root tailscaled: %d, Retry-After %q; want 403 and 1800", lockoutFailures, got.code, got.retryAfter)
	}
	if got := rig.call("", "right-key", "X-Forwarded-For: 100.64.0.3"); got.code != http.StatusNoContent {
		t.Errorf("100.64.0.3 while 100.64.0.2 is blocked, through a root tailscaled: %d, want 204", got.code)
	}
}

func TestALoopbackTrustedProxyThatTailscaledDoesNotHoldStillNamesTheClient(t *testing.T) {
	rig := loopbackTrustedRig(t, true)
	fd := filepath.Join(procRoot, rig.daemon, "fd")
	if err := os.Remove(fd); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(fd, 0o755); err != nil {
		t.Fatal(err)
	}
	forgetDaemons()
	if got := rig.call("", "right-key", "X-Forwarded-For: 203.0.113.9"); got.code != http.StatusNoContent || got.shown != "203.0.113.9" {
		t.Errorf("a call from a listed proxy on this machine that a running userspace tailscaled does not hold, for 203.0.113.9: %d, shown at %s; want 204 at 203.0.113.9", got.code, got.shown)
	}
}
