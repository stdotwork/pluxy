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
	userspaceTunName  = "userspace-networking"
	tailscaledProgram = "tailscaled"
)

type tailscaled struct {
	pid       string
	uid       uint32
	userspace bool
	netstack  bool
	hidden    bool
	socket    string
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
	if rescan || daemons.root != procRoot || time.Since(daemons.at) >= daemonsReused {
		daemons.root, daemons.list, daemons.at = procRoot, runningTailscaleds(), time.Now()
	}
	return daemons.list
}

// tailscaled passes a tailnet connection on to 127.0.0.1 at the same port, from a socket of its
// own: in userspace networking every connection to one of this machine's Tailscale addresses, and
// in any mode one that `tailscale serve --tcp` forwards there.
// https://github.com/tailscale/tailscale/blob/v1.104.2/wgengine/netstack/netstack.go#L1773-L1774
func handOverOf(peer, local netip.AddrPort) handOver {
	list := knownDaemons(false)
	if !slices.ContainsFunc(list, tailscaled.canTell) && slices.ContainsFunc(list, tailscaled.gone) {
		list = knownDaemons(true)
	}
	if !slices.ContainsFunc(list, tailscaled.canTell) {
		return handOver{}
	}
	held, ok := heldSockets(list)
	if !ok {
		if list = knownDaemons(true); !slices.ContainsFunc(list, tailscaled.canTell) {
			return handOver{}
		}
		if held, ok = heldSockets(list); !ok {
			return handOver{passedOn: true}
		}
	}
	s, found := connSocket(peer, local)
	if !found {
		return handOver{passedOn: true}
	}
	d, holds := held.holder(s)
	if !holds {
		return handOver{}
	}
	h := handOver{passedOn: true}
	if d.netstack {
		h.namePeer = func() (netip.Addr, naming) { return askTailscaled(d, peer, local, s.inode) }
	}
	return h
}

func (d tailscaled) gone() bool {
	_, err := os.Stat(filepath.Join(procRoot, d.pid))
	return errors.Is(err, fs.ErrNotExist)
}

type tailscaleSockets struct {
	inodes map[string]tailscaled
	hidden []tailscaled
}

func (t tailscaleSockets) holder(s procSocket) (tailscaled, bool) {
	if d, ok := t.inodes[s.inode]; ok {
		return d, true
	}
	var of []tailscaled
	for _, d := range t.hidden {
		if d.uid == s.uid {
			of = append(of, d)
		}
	}
	if len(of) == 1 {
		return of[0], true
	}
	return tailscaled{}, len(of) > 0
}

func heldSockets(list []tailscaled) (tailscaleSockets, bool) {
	t := tailscaleSockets{inodes: map[string]tailscaled{}}
	for _, d := range list {
		dir := filepath.Join(procRoot, d.pid, "fd")
		fds, err := os.ReadDir(dir)
		switch {
		case errors.Is(err, fs.ErrPermission):
			if d.userspace {
				t.hidden = append(t.hidden, d)
			}
			continue
		case err != nil:
			return t, false
		}
		if !t.addSockets(d, dir, fds) && d.userspace {
			t.hidden = append(t.hidden, d)
		}
	}
	return t, true
}

func (t tailscaleSockets) addSockets(d tailscaled, dir string, fds []fs.DirEntry) bool {
	for _, fd := range fds {
		target, err := os.Readlink(filepath.Join(dir, fd.Name()))
		if errors.Is(err, fs.ErrPermission) {
			return false
		}
		if inode, ok := strings.CutPrefix(target, "socket:["); err == nil && ok {
			t.inodes[strings.TrimSuffix(inode, "]")] = d
		}
	}
	return true
}

func openFilesHidden(dir string) bool {
	fds, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrPermission) {
		return true
	}
	for _, fd := range fds {
		if _, err := os.Readlink(filepath.Join(dir, fd.Name())); !errors.Is(err, fs.ErrNotExist) {
			return errors.Is(err, fs.ErrPermission)
		}
	}
	return false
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
			args := strings.Split(strings.TrimSuffix(string(cmdline), "\x00"), "\x00")[1:]
			names := tunNames(args)
			d.userspace = slices.Contains(names, userspaceTunName)
			d.netstack = d.userspace && fellBackToUserspace(dir, names)
			d.socket, _ = lastFlag(args, "socket")
		}
		d.hidden = openFilesHidden(filepath.Join(dir, "fd"))
		out = append(out, d)
	}
	return out
}

func runsUserspaceNetworking(args []string) bool {
	return slices.Contains(tunNames(args), userspaceTunName)
}

func tunNames(args []string) []string {
	tun, set := lastFlag(args, "tun")
	if !set {
		tun = defaultTunNames()
	}
	return strings.Split(tun, ",")
}

// tailscaled tries each --tun name in turn and runs userspace networking only when every TUN or TAP
// device listed before it could not be made, so a device of an earlier name in its network
// namespace means it took that one.
// https://github.com/tailscale/tailscale/blob/v1.104.2/cmd/tailscaled/tailscaled.go#L809-L823
func fellBackToUserspace(dir string, names []string) bool {
	i := slices.Index(names, userspaceTunName)
	if i <= 0 {
		return i == 0
	}
	devices, ok := networkDevices(filepath.Join(dir, "net", "dev"))
	if !ok {
		return true
	}
	return !slices.ContainsFunc(names[:i], func(name string) bool {
		device, _, _ := strings.Cut(strings.TrimPrefix(name, "tap:"), ":")
		return devices[device]
	})
}

func networkDevices(path string) (map[string]bool, bool) {
	b, err := private.ReadFile(path)
	if err != nil {
		return nil, false
	}
	devices := map[string]bool{}
	for line := range strings.Lines(string(b)) {
		if name, _, ok := strings.Cut(line, ":"); ok {
			devices[strings.TrimSpace(name)] = true
		}
	}
	return devices, true
}

func lastFlag(args []string, flag string) (value string, set bool) {
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			break
		}
		if !strings.HasPrefix(a, "-") {
			continue
		}
		name, v, hasValue := strings.Cut(strings.TrimPrefix(strings.TrimPrefix(a, "-"), "-"), "=")
		if name != flag {
			continue
		}
		if !hasValue && i+1 < len(args) {
			i++
			v = args[i]
		}
		value, set = v, true
	}
	return value, set
}

// tailscaled's --tun defaults to a list ending in userspace networking on Synology, and to
// userspace networking in ChromeOS's Linux container.
// https://github.com/tailscale/tailscale/blob/v1.104.2/cmd/tailscaled/tailscaled.go#L87-L102
func defaultTunNames() string {
	switch tailscaleDistro() {
	case synology:
		return "tailscale0," + userspaceTunName
	case crostini:
		return userspaceTunName
	}
	return "tailscale0"
}

type distro int

const (
	otherDistro distro = iota
	synology
	crostini
	qnap
	gokrazy
)

// tailscale tells the systems whose tailscaled defaults differ apart by these files, in this order.
// https://github.com/tailscale/tailscale/blob/v1.104.2/version/distro/distro.go#L75-L117
func tailscaleDistro() distro {
	switch {
	case onDistro("usr/syno", true):
		return synology
	case onDistro("usr/local/bin/freenas-debug", false), onDistro("usr/bin/ubnt-device-info", false):
		return otherDistro
	case onDistro("opt/google/cros-containers/bin/garcon", false):
		return crostini
	case onDistro("etc/debian_version", false), onDistro("etc/arch-release", false),
		onDistro("etc/openwrt_version", false), onDistro("run/current-system/sw/bin/nixos-version", false):
		return otherDistro
	case onDistro("etc/config/uLinux.conf", false):
		return qnap
	case onDistro("gokrazy", true):
		return gokrazy
	}
	return otherDistro
}

func onDistro(path string, folder bool) bool {
	info, err := os.Stat(filepath.Join(distroRoot, path))
	return err == nil && (!folder || info.IsDir())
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
