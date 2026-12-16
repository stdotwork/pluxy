package server

import (
	"encoding/binary"
	"testing"
)

type processEntry struct {
	pid uint32
	process
}

func processListBytes(size int, entries ...processEntry) []byte {
	b := make([]byte, size*len(entries))
	for i, e := range entries {
		at := b[i*size:]
		if i < len(entries)-1 {
			binary.LittleEndian.PutUint32(at, uint32(size))
		}
		binary.LittleEndian.PutUint64(at[processEntryCreated:], uint64(e.created))
		binary.LittleEndian.PutUint64(at[processEntryPID:], uint64(e.pid))
		binary.LittleEndian.PutUint64(at[processEntryParent:], uint64(e.parent))
	}
	return b
}

func TestParseProcessList(t *testing.T) {
	entries := []processEntry{{0, process{0, 0}}, {4, process{0, 100}}, {2380, process{972, 200}}, {2456, process{2380, 300}}}
	list := processListBytes(256, entries...)
	procs, ok := parseProcessList(list)
	if !ok || len(procs) != len(entries) {
		t.Fatalf("%d processes (%v), want %d", len(procs), ok, len(entries))
	}
	for _, e := range entries {
		if procs[e.pid] != e.process {
			t.Errorf("pid %d: %+v, want %+v", e.pid, procs[e.pid], e.process)
		}
	}
	for _, n := range []int{0, processEntryMinSize - 1, 256 + processEntryMinSize - 1, len(list) - 256} {
		if procs, ok := parseProcessList(list[:n]); ok {
			t.Errorf("the first %d bytes: %d processes, want none", n, len(procs))
		}
	}
	overlapping := processListBytes(256, entries...)
	binary.LittleEndian.PutUint32(overlapping, 8)
	if procs, ok := parseProcessList(overlapping); ok {
		t.Errorf("an entry that says the next starts inside it: %d processes, want none", len(procs))
	}
}

func TestOpenedByService(t *testing.T) {
	const service, child, conn = 2380, 2456, 1000
	procs := map[uint32]process{
		service: {parent: 972, created: 200},
		child:   {parent: service, created: 300},
		7000:    {parent: child, created: 400},
		7001:    {parent: 5076, created: 400},
		7002:    {parent: service, created: 100},
		7003:    {parent: 9999, created: 400},
	}
	for _, c := range []struct {
		name    string
		owner   tcpOwner
		service uint32
		want    bool
	}{
		{"the service's process", tcpOwner{service, conn}, service, true},
		{"the child the service started", tcpOwner{child, conn}, service, true},
		{"a child of that child", tcpOwner{7000, conn}, service, false},
		{"another process", tcpOwner{7001, conn}, service, false},
		{"a process whose parent had the service's pid before the service", tcpOwner{7002, conn}, service, false},
		{"a process that took the child's pid after the connection", tcpOwner{child, 250}, service, false},
		{"a process that took the service's pid after the connection", tcpOwner{service, 150}, service, false},
		{"a connection as old as its process", tcpOwner{child, 300}, service, false},
		{"no service running", tcpOwner{child, conn}, 0, false},
		{"a process not in the list", tcpOwner{9999, conn}, service, false},
		{"a service not in the list", tcpOwner{7003, conn}, 9999, false},
	} {
		if got := openedByService(c.owner, procs, c.service); got != c.want {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}
