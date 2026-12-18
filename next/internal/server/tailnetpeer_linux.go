//go:build linux

package server

import (
	"bufio"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/stdotwork/pluxy/next/internal/private"
)

const (
	whoisWait     = time.Second
	whoisQuiet    = 5 * time.Second
	whoisReplyMax = 1 << 20
)

// A whois that finds no device holds tailscaled's main lock for about 180 ms, so core asks one at a
// time and, after one fails, asks nothing for a while.
// https://github.com/tailscale/tailscale/blob/v1.104.2/ipn/ipnlocal/local.go#L1741-L1773
// https://github.com/tailscale/tailscale/blob/v1.104.2/proxymap/proxymap.go#L82-L109
var whois = struct {
	turn chan struct{}
	sync.Mutex
	quietUntil time.Time
}{turn: make(chan struct{}, 1)}

func whoisQuietNow() bool {
	whois.Lock()
	defer whois.Unlock()
	return time.Now().Before(whois.quietUntil)
}

func quietWhois() {
	whois.Lock()
	whois.quietUntil = time.Now().Add(whoisQuiet)
	whois.Unlock()
}

// In userspace networking tailscaled records, for as long as it passes a connection on, which
// tailnet address it came from, by the local address of its own end; its LocalAPI's whois names
// the device for that address, to any local user.
// https://github.com/tailscale/tailscale/blob/v1.104.2/wgengine/netstack/netstack.go#L1828-L1836
// https://github.com/tailscale/tailscale/blob/v1.104.2/ipn/ipnserver/server.go#L336-L355
// https://github.com/tailscale/tailscale/blob/v1.104.2/safesocket/unixsocket.go#L83-L90
func askTailscaled(d tailscaled, peer, local netip.AddrPort, inode string) (netip.Addr, naming) {
	if whoisQuietNow() {
		return netip.Addr{}, askAgainLater
	}
	ctx, cancel := context.WithTimeout(context.Background(), whoisWait)
	defer cancel()
	select {
	case whois.turn <- struct{}{}:
	case <-ctx.Done():
		return netip.Addr{}, askAgainLater
	}
	defer func() { <-whois.turn }()
	if whoisQuietNow() {
		return netip.Addr{}, askAgainLater
	}
	c, err := dialLocalAPI(ctx, d)
	if err != nil {
		if errors.Is(err, syscall.EAGAIN) || errors.Is(err, os.ErrDeadlineExceeded) || errors.Is(err, context.DeadlineExceeded) {
			return netip.Addr{}, askAgainLater
		}
		return netip.Addr{}, notNamed
	}
	defer c.Close()
	a, err := whoisDevice(ctx, c, peer)
	if err != nil {
		quietWhois()
		if errors.Is(err, os.ErrDeadlineExceeded) {
			return netip.Addr{}, askAgainLater
		}
		return netip.Addr{}, notNamed
	}
	if s, found := connSocket(peer, local); !found || s.inode != inode {
		return netip.Addr{}, notNamed
	}
	return a, named
}

func whoisDevice(ctx context.Context, c net.Conn, peer netip.AddrPort) (netip.Addr, error) {
	if deadline, ok := ctx.Deadline(); ok {
		c.SetDeadline(deadline)
	}
	q := url.Values{"proto": {"tcp"}, "addr": {peer.String()}}
	if _, err := fmt.Fprintf(c, "GET /localapi/v0/whois?%s HTTP/1.1\r\nHost: local-tailscaled.sock\r\nConnection: close\r\n\r\n", q.Encode()); err != nil {
		return netip.Addr{}, err
	}
	res, err := http.ReadResponse(bufio.NewReader(c), nil)
	if err != nil {
		return netip.Addr{}, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return netip.Addr{}, fmt.Errorf("tailscaled's whois: %s", res.Status)
	}
	var reply struct {
		Node struct{ Addresses []string }
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, whoisReplyMax)).Decode(&reply); err != nil {
		return netip.Addr{}, err
	}
	a, ok := deviceAddress(reply.Node.Addresses)
	if !ok {
		return netip.Addr{}, errors.New("tailscaled's whois named no address")
	}
	return a, nil
}

func deviceAddress(prefixes []string) (netip.Addr, bool) {
	var first netip.Addr
	for _, s := range prefixes {
		p, err := netip.ParsePrefix(s)
		if err != nil {
			continue
		}
		a := p.Addr().Unmap()
		if !a.IsGlobalUnicast() || a.Zone() != "" {
			continue
		}
		if a.Is4() {
			return a, true
		}
		if !first.IsValid() {
			first = a
		}
	}
	return first, first.IsValid()
}

func dialLocalAPI(ctx context.Context, d tailscaled) (net.Conn, error) {
	paths := d.localAPISockets()
	if len(paths) == 0 {
		return nil, errors.New("tailscaled's socket is not known")
	}
	var errs []error
	for _, path := range paths {
		var dialer net.Dialer
		c, err := dialer.DialContext(ctx, "unix", path)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		if err := listenedBy(c.(*net.UnixConn), d.pid); err != nil {
			c.Close()
			errs = append(errs, err)
			continue
		}
		return c, nil
	}
	return nil, errors.Join(errs...)
}

func listenedBy(c *net.UnixConn, pid string) error {
	raw, err := c.SyscallConn()
	if err != nil {
		return err
	}
	var cred *syscall.Ucred
	var credErr error
	if err := raw.Control(func(fd uintptr) {
		cred, credErr = syscall.GetsockoptUcred(int(fd), syscall.SOL_SOCKET, syscall.SO_PEERCRED)
	}); err != nil {
		return err
	}
	if credErr != nil {
		return credErr
	}
	if strconv.Itoa(int(cred.Pid)) != pid {
		return fmt.Errorf("the socket is process %d's, not tailscaled %s's", cred.Pid, pid)
	}
	if !trustedListener(cred.Uid) {
		return fmt.Errorf("tailscaled %s runs as uid %d, neither root nor core's user", pid, cred.Uid)
	}
	return nil
}

// A user namespace shows every user it does not map as the overflow uid, which the host may set to
// any value, 0 included, so in a namespace that leaves users unmapped a listener that reads as that
// uid may be anyone. A namespace that maps every uid leaves nobody to read as the overflow uid.
// https://man7.org/linux/man-pages/man7/user_namespaces.7.html (Unmapped user and group IDs)
func trustedListener(uid uint32) bool {
	if uid != 0 && int(uid) != coreUID() {
		return false
	}
	overflow := overflowUID()
	if overflow < 0 {
		return uid == 0 && userNamespaceMapsEveryUID()
	}
	return int(uid) != overflow || userNamespaceMapsEveryUID()
}

var (
	coreUID                   = os.Geteuid
	overflowUID               = sync.OnceValue(readOverflowUID)
	userNamespaceMapsEveryUID = sync.OnceValue(readUserNamespaceMapsEveryUID)
)

func readOverflowUID() int {
	b, err := private.ReadFile("/proc/sys/kernel/overflowuid")
	if err != nil {
		return -1
	}
	uid, err := strconv.Atoi(strings.TrimSpace(string(b)))
	if err != nil || uid < 0 {
		return -1
	}
	return uid
}

// uid 4294967295 is never mapped, so a namespace maps every uid when its ranges cover 0 to 4294967294.
// https://man7.org/linux/man-pages/man7/user_namespaces.7.html (Interpreting /proc/pid/uid_map)
func readUserNamespaceMapsEveryUID() bool {
	b, err := private.ReadFile("/proc/self/uid_map")
	if err != nil {
		return false
	}
	return uidMapCoversEveryUID(string(b))
}

func uidMapCoversEveryUID(uidMap string) bool {
	type idRange struct{ start, size uint64 }
	var ranges []idRange
	for _, line := range strings.Split(uidMap, "\n") {
		f := strings.Fields(line)
		if len(f) == 0 {
			continue
		}
		if len(f) != 3 {
			return false
		}
		start, err := strconv.ParseUint(f[0], 10, 32)
		if err != nil {
			return false
		}
		size, err := strconv.ParseUint(f[2], 10, 32)
		if err != nil {
			return false
		}
		ranges = append(ranges, idRange{start, size})
	}
	slices.SortFunc(ranges, func(a, b idRange) int { return cmp.Compare(a.start, b.start) })
	var covered uint64
	for _, r := range ranges {
		if r.start > covered {
			return false
		}
		covered = max(covered, r.start+r.size)
	}
	return covered >= math.MaxUint32
}

// tailscaled's LocalAPI socket is its --socket, else a default that depends on the system, relative
// to its working folder where the system has no /var/run.
// https://github.com/tailscale/tailscale/blob/v1.104.2/paths/paths.go#L55-L89
func (d tailscaled) localAPISockets() []string {
	socket := d.socket
	if socket == "" {
		switch tailscaleDistro() {
		case synology:
			return []string{
				filepath.Join(distroRoot, "var", "packages", "Tailscale", "var", "tailscaled.sock"),
				filepath.Join(distroRoot, "var", "packages", "Tailscale", "etc", "tailscaled.sock"),
			}
		case gokrazy:
			return []string{filepath.Join(distroRoot, "perm", "tailscaled", "tailscaled.sock")}
		case qnap:
			return []string{filepath.Join(distroRoot, "tmp", "tailscale", "tailscaled.sock")}
		}
		if onDistro("var/run", true) {
			return []string{filepath.Join(distroRoot, "var", "run", "tailscale", "tailscaled.sock")}
		}
		socket = "tailscaled.sock"
	}
	if filepath.IsAbs(socket) {
		return []string{socket}
	}
	cwd, err := os.Readlink(filepath.Join(procRoot, d.pid, "cwd"))
	if err != nil {
		return nil
	}
	return []string{filepath.Join(cwd, socket)}
}
