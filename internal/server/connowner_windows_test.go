//go:build windows

package server

import (
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestConnOwnerNamesTheProcessThatOpenedTheConnection(t *testing.T) {
	for _, c := range []struct{ name, network, address, dial string }{
		{"IPv4", "tcp4", "127.0.0.1:0", "127.0.0.1"},
		{"IPv6", "tcp6", "[::1]:0", "::1"},
		{"IPv4 to a dual-stack listener", "tcp", ":0", "127.0.0.1"},
	} {
		t.Run(c.name, func(t *testing.T) {
			client, server := connPair(t, c.network, c.address, c.dial)
			peer, local := addrPort(server.RemoteAddr()), addrPort(server.LocalAddr())
			o, ok := tcpConnOwner(peer, local)
			if !ok || o.pid != uint32(os.Getpid()) {
				t.Fatalf("owner %+v (%v), want pid %d", o, ok, os.Getpid())
			}
			procs, ok := processList()
			if !ok {
				t.Fatal("no process list")
			}
			self, ok := procs[o.pid]
			exe, _ := os.Executable()
			if !ok || self.parent != uint32(os.Getppid()) || self.created <= 0 || self.created >= o.created || !strings.EqualFold(self.image, filepath.Base(exe)) {
				t.Errorf("this process %+v (%v), want parent %d, created before its connection at %d, image %s", self, ok, os.Getppid(), o.created, filepath.Base(exe))
			}
			if openedByRoot(peer, local) {
				t.Error("a connection of this test's process counts as root's")
			}
			if _, ok := tcpConnOwner(local, peer); !ok {
				t.Error("core's own end of the connection is not found")
			}
			elsewhere := netip.AddrPortFrom(local.Addr(), local.Port()+1)
			if o, ok := tcpConnOwner(peer, elsewhere); ok {
				t.Errorf("a connection to another port: owner %+v, want none", o)
			}
			client.Close()
			if o, ok := tcpConnOwner(peer, local); ok {
				t.Errorf("after the client closed its end: owner %+v, want none", o)
			}
		})
	}
}

func TestAConnectionOfThisProcessIsThisUsersUntilItCloses(t *testing.T) {
	client, server := connPair(t, "tcp4", "127.0.0.1:0", "127.0.0.1")
	peer, local := addrPort(server.RemoteAddr()), addrPort(server.LocalAddr())
	if u := openedByThisUser(peer, local); u != connUserThis {
		t.Errorf("a connection this test's process opened: %v, want this user's", u)
	}
	client.Close()
	if u := openedByThisUser(peer, local); u != connUserUnknown {
		t.Errorf("after the client closed its end: %v, want unknown", u)
	}
}

func TestLocalSystemServicePID(t *testing.T) {
	procs, ok := processList()
	if !ok {
		t.Fatal("no process list")
	}
	if s, ok := localSystemService("Schedule"); !ok {
		t.Error("the Task Scheduler, a LocalSystem service: no process")
	} else if p, listed := procs[s.pid]; !listed || !strings.EqualFold(p.image, "svchost.exe") || !strings.EqualFold(s.image, "svchost.exe") {
		t.Errorf("the Task Scheduler: service %+v, process %+v (%v), want svchost.exe in both", s, p, listed)
	}
	for _, name := range []string{"Dnscache", "pluxy-no-such-service"} {
		if s, ok := localSystemService(name); ok {
			t.Errorf("%s: process %+v, want none", name, s)
		}
	}
}
