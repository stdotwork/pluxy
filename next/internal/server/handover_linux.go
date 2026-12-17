//go:build linux

package server

import (
	"errors"
	"io/fs"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/stdotwork/pluxy/next/internal/private"
)

var procRoot = "/proc"

const daemonsReused = time.Second

type userspaceDaemon struct {
	pid string
	uid uint32
}

var daemons struct {
	sync.Mutex
	root string
	list []userspaceDaemon
	at   time.Time
}

func knownDaemons(rescan bool) []userspaceDaemon {
	daemons.Lock()
	defer daemons.Unlock()
	if rescan || daemons.root != procRoot || time.Since(daemons.at) >= daemonsReused {
		daemons.root, daemons.list, daemons.at = procRoot, userspaceTailscaleds(), time.Now()
	}
	return daemons.list
}

// In userspace networking, tailscaled passes each tailnet connection to one of this machine's
// Tailscale addresses on to 127.0.0.1 at the same port, from a socket of its own.
// https://github.com/tailscale/tailscale/blob/v1.104.2/wgengine/netstack/netstack.go#L1773-L1774
func heldByUserspaceTailscale(peer, local netip.AddrPort) bool {
	list := knownDaemons(false)
	if len(list) == 0 {
		return false
	}
	s, ok := connSocket(peer, local)
	if !ok {
		return false
	}
	held, gone := daemonHolds(list, s)
	if gone {
		held, _ = daemonHolds(knownDaemons(true), s)
	}
	return held
}

func daemonHolds(list []userspaceDaemon, s procSocket) (held, gone bool) {
	for _, d := range list {
		switch d.holds(s.inode) {
		case socketHeld:
			return true, false
		case socketHidden:
			if d.uid == s.uid {
				return true, false
			}
		case daemonGone:
			gone = true
		}
	}
	return false, gone
}

func userspaceTailscaleds() []userspaceDaemon {
	entries, err := os.ReadDir(procRoot)
	if err != nil {
		return nil
	}
	var out []userspaceDaemon
	for _, e := range entries {
		pid := e.Name()
		if strings.Trim(pid, "0123456789") != "" {
			continue
		}
		dir := filepath.Join(procRoot, pid)
		comm, err := private.ReadFile(filepath.Join(dir, "comm"))
		if err != nil || strings.TrimSuffix(string(comm), "\n") != "tailscaled" {
			continue
		}
		cmdline, err := private.ReadFile(filepath.Join(dir, "cmdline"))
		if err != nil || !asksUserspaceNetworking(strings.Split(strings.TrimSuffix(string(cmdline), "\x00"), "\x00")[1:]) {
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
		out = append(out, userspaceDaemon{pid: pid, uid: st.Uid})
	}
	return out
}

func asksUserspaceNetworking(args []string) bool {
	tun := ""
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
		tun = value
	}
	return tun == "userspace-networking"
}

type holding int

const (
	socketNotHeld holding = iota
	socketHeld
	socketHidden
	daemonGone
)

func (d userspaceDaemon) holds(inode string) holding {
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
