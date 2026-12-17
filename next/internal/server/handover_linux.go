//go:build linux

package server

import (
	"errors"
	"io/fs"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/stdotwork/pluxy/next/internal/private"
)

var (
	procRoot   = "/proc"
	distroRoot = "/"
)

const (
	daemonsReused     = time.Second
	noDaemonsReused   = 100 * time.Millisecond
	userspaceTunName  = "userspace-networking"
	tailscaledProgram = "tailscaled"
)

type tailscaled struct {
	pid       string
	uid       uint32
	userspace bool
	hidden    bool
}

func (d tailscaled) canTell() bool { return d.userspace || !d.hidden }

var daemons struct {
	sync.Mutex
	root string
	list []tailscaled
	at   time.Time
}

func knownDaemons(rescan bool) []tailscaled {
	daemons.Lock()
	defer daemons.Unlock()
	reused := daemonsReused
	if len(daemons.list) == 0 {
		reused = noDaemonsReused
	}
	if rescan || daemons.root != procRoot || time.Since(daemons.at) >= reused {
		daemons.root, daemons.list, daemons.at = procRoot, runningTailscaleds(), time.Now()
	}
	return daemons.list
}

// tailscaled passes a tailnet connection on to 127.0.0.1 at the same port, from a socket of its
// own: in userspace networking every connection to one of this machine's Tailscale addresses, and
// in any mode one that `tailscale serve --tcp` forwards there.
// https://github.com/tailscale/tailscale/blob/v1.104.2/wgengine/netstack/netstack.go#L1773-L1774
func heldByTailscale(peer, local netip.AddrPort) bool {
	list := knownDaemons(false)
	if !slices.ContainsFunc(list, tailscaled.canTell) {
		return false
	}
	s, ok := connSocket(peer, local)
	if !ok {
		return true
	}
	held, gone := daemonHolds(list, s)
	if gone {
		held, _ = daemonHolds(knownDaemons(true), s)
	}
	return held
}

func daemonHolds(list []tailscaled, s procSocket) (held, gone bool) {
	for _, d := range list {
		switch d.holds(s.inode) {
		case socketHeld:
			return true, false
		case socketHidden:
			if d.userspace && d.uid == s.uid {
				return true, false
			}
		case daemonGone:
			gone = true
		}
	}
	return false, gone
}

func runningTailscaleds() []tailscaled {
	entries, err := os.ReadDir(procRoot)
	if err != nil {
		return nil
	}
	var out []tailscaled
	for _, e := range entries {
		pid := e.Name()
		if strings.Trim(pid, "0123456789") != "" {
			continue
		}
		dir := filepath.Join(procRoot, pid)
		comm, err := private.ReadFile(filepath.Join(dir, "comm"))
		if err != nil || strings.TrimSuffix(string(comm), "\n") != tailscaledProgram {
			continue
		}
		info, err := os.Stat(dir)
		if err != nil {
			continue
		}
		st, ok := info.Sys().(*syscall.Stat_t)
		if !ok {
			continue
		}
		d := tailscaled{pid: pid, uid: st.Uid}
		if cmdline, err := private.ReadFile(filepath.Join(dir, "cmdline")); err == nil {
			d.userspace = runsUserspaceNetworking(strings.Split(strings.TrimSuffix(string(cmdline), "\x00"), "\x00")[1:])
		}
		if _, err := os.ReadDir(filepath.Join(dir, "fd")); errors.Is(err, fs.ErrPermission) {
			d.hidden = true
		}
		out = append(out, d)
	}
	return out
}

func runsUserspaceNetworking(args []string) bool {
	tun, set := tunFlag(args)
	if !set {
		tun = defaultTunNames()
	}
	return slices.Contains(strings.Split(tun, ","), userspaceTunName)
}

func tunFlag(args []string) (tun string, set bool) {
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			break
		}
		if !strings.HasPrefix(a, "-") {
			continue
		}
		name, value, hasValue := strings.Cut(strings.TrimPrefix(strings.TrimPrefix(a, "-"), "-"), "=")
		if name != "tun" {
			continue
		}
		if !hasValue && i+1 < len(args) {
			i++
			value = args[i]
		}
		tun, set = value, true
	}
	return tun, set
}

// tailscaled's --tun defaults to a list ending in userspace networking on Synology, and to
// userspace networking in ChromeOS's Linux container, which tailscale tells apart by these files.
// https://github.com/tailscale/tailscale/blob/v1.104.2/cmd/tailscaled/tailscaled.go#L87-L102
// https://github.com/tailscale/tailscale/blob/v1.104.2/version/distro/distro.go#L75-L92
func defaultTunNames() string {
	if info, err := os.Stat(filepath.Join(distroRoot, "usr", "syno")); err == nil && info.IsDir() {
		return "tailscale0," + userspaceTunName
	}
	if _, err := os.Stat(filepath.Join(distroRoot, "opt", "google", "cros-containers", "bin", "garcon")); err == nil {
		return userspaceTunName
	}
	return "tailscale0"
}

type holding int

const (
	socketNotHeld holding = iota
	socketHeld
	socketHidden
	daemonGone
)

func (d tailscaled) holds(inode string) holding {
	dir := filepath.Join(procRoot, d.pid, "fd")
	fds, err := os.ReadDir(dir)
	switch {
	case errors.Is(err, fs.ErrPermission):
		return socketHidden
	case errors.Is(err, fs.ErrNotExist):
		return daemonGone
	case err != nil:
		return socketNotHeld
	}
	want := "socket:[" + inode + "]"
	for _, fd := range fds {
		if target, err := os.Readlink(filepath.Join(dir, fd.Name())); err == nil && target == want {
			return socketHeld
		}
	}
	return socketNotHeld
}

func connSocket(peer, local netip.AddrPort) (procSocket, bool) {
	for _, table := range []string{"tcp", "tcp6"} {
		b, err := private.ReadFile(filepath.Join(procRoot, "net", table))
		if err != nil {
			continue
		}
		if s, ok := findConnSocket(b, peer, local); ok {
			return s, true
		}
	}
	return procSocket{}, false
}
