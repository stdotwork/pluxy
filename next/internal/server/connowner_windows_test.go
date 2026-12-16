//go:build windows

package server

import (
	"net/netip"
	"os"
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
			if !ok || self.parent != uint32(os.Getppid()) || self.created <= 0 || self.created >= o.created {
				t.Errorf("this process %+v (%v), want parent %d, created before its connection at %d", self, ok, os.Getppid(), o.created)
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

func TestLocalSystemServicePID(t *testing.T) {
	procs, ok := processList()
	if !ok {
		t.Fatal("no process list")
	}
	if pid, ok := localSystemServicePID("Schedule"); !ok {
		t.Error("the Task Scheduler, a LocalSystem service: no process")
	} else if _, listed := procs[pid]; !listed {
		t.Errorf("the Task Scheduler's process %d is not in the process list", pid)
	}
	for _, name := range []string{"Dnscache", "pluxy-no-such-service"} {
		if pid, ok := localSystemServicePID(name); ok {
			t.Errorf("%s: process %d, want none", name, pid)
		}
	}
}
