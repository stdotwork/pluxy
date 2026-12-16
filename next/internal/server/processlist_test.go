package server

import (
	"encoding/binary"
	"strings"
	"testing"
	"unicode/utf16"
)

const processListBase = 0x7ff6_0000_0000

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
		image := utf16.Encode([]rune(e.image))
		binary.LittleEndian.PutUint16(at[processEntryImageLength:], uint16(2*len(image)))
		binary.LittleEndian.PutUint64(at[processEntryImageBuffer:], uint64(processListBase+i*size+processEntryMinSize))
		for j, c := range image {
			binary.LittleEndian.PutUint16(at[processEntryMinSize+2*j:], c)
		}
	}
	return b
}

func setImage(list []byte, entry, length int, at uint64) []byte {
	b := append([]byte(nil), list...)
	binary.LittleEndian.PutUint16(b[entry*256+processEntryImageLength:], uint16(length))
	binary.LittleEndian.PutUint64(b[entry*256+processEntryImageBuffer:], at)
	return b
}

func TestParseProcessList(t *testing.T) {
	entries := []processEntry{{0, process{0, 0, ""}}, {4, process{0, 100, "System"}}, {2380, process{972, 200, "tailscaled.exe"}}, {2456, process{2380, 300, "tailscaled.exe"}}}
	list := processListBytes(256, entries...)
	procs, ok := parseProcessList(list, processListBase)
	if !ok || len(procs) != len(entries) {
		t.Fatalf("%d processes (%v), want %d", len(procs), ok, len(entries))
	}
	for _, e := range entries {
		if procs[e.pid] != e.process {
			t.Errorf("pid %d: %+v, want %+v", e.pid, procs[e.pid], e.process)
		}
	}
	for _, n := range []int{0, processEntryMinSize - 1, 256 + processEntryMinSize - 1, len(list) - 256} {
		if procs, ok := parseProcessList(list[:n], processListBase); ok {
			t.Errorf("the first %d bytes: %d processes, want none", n, len(procs))
		}
	}
	overlapping := processListBytes(256, entries...)
	binary.LittleEndian.PutUint32(overlapping, 8)
	if procs, ok := parseProcessList(overlapping, processListBase); ok {
		t.Errorf("an entry that says the next starts inside it: %d processes, want none", len(procs))
	}
	end := uint64(processListBase + len(list))
	for _, c := range []struct {
		name string
		list []byte
	}{
		{"an image name before the list", setImage(list, 2, 28, processListBase-2)},
		{"an image name that ends past the list", setImage(list, 3, 28, end-26)},
		{"an image name that starts past the list", setImage(list, 3, 28, end+2)},
		{"an image name at the top of the address space", setImage(list, 3, 4, ^uint64(1))},
		{"an image name of an odd length", setImage(list, 2, 27, processListBase+2*256+processEntryMinSize)},
	} {
		if procs, ok := parseProcessList(c.list, processListBase); ok {
			t.Errorf("%s: %d processes, want none", c.name, len(procs))
		}
	}
	if procs, ok := parseProcessList(setImage(list, 3, 28, end-28), processListBase); !ok || procs[2456].image != strings.Repeat("\x00", 14) {
		t.Errorf("an image name that ends at the end of the list: %q (%v)", procs[2456].image, ok)
	}
}

func TestServiceImage(t *testing.T) {
	for path, want := range map[string]string{
		`"C:\Program Files\Tailscale\tailscaled.exe"`:          "tailscaled.exe",
		`"C:\Program Files\Tailscale\tailscaled.exe" -subproc`: "tailscaled.exe",
		`C:\Windows\system32\svchost.exe -k netsvcs -p`:        "svchost.exe",
		`C:\Program Files\Tailscale\tailscaled.exe`:            "Program",
		`"C:\Program Files\Tailscale\tailscaled.exe`:           "",
		`tailscaled.exe`: "tailscaled.exe",
		``:               "",
	} {
		if got := serviceImage(path); got != want {
			t.Errorf("%s: %q, want %q", path, got, want)
		}
	}
}

func TestOpenedByService(t *testing.T) {
	const service, child, conn = 2380, 2456, 1000
	const ts = "tailscaled.exe"
	procs := map[uint32]process{
		service: {parent: 972, created: 200, image: ts},
		child:   {parent: service, created: 300, image: ts},
		7000:    {parent: child, created: 400, image: ts},
		7001:    {parent: 5076, created: 400, image: ts},
		7002:    {parent: service, created: 100, image: ts},
		7003:    {parent: 9999, created: 400, image: ts},
		7004:    {parent: service, created: 300, image: "cmd.exe"},
		7005:    {parent: service, created: 300, image: "TAILSCALED.EXE"},
		7006:    {parent: service, created: 300},
	}
	running := serviceProcess{service, ts}
	for _, c := range []struct {
		name          string
		owner         tcpOwner
		before, after serviceProcess
		want          bool
	}{
		{"the service's process", tcpOwner{service, conn}, running, running, true},
		{"the child the service started", tcpOwner{child, conn}, running, running, true},
		{"a child named in other letter case", tcpOwner{7005, conn}, running, running, true},
		{"a child that runs another program", tcpOwner{7004, conn}, running, running, false},
		{"a child with no image name", tcpOwner{7006, conn}, running, running, false},
		{"a child, with a service whose binary is unknown", tcpOwner{7006, conn}, serviceProcess{service, ""}, serviceProcess{service, ""}, false},
		{"the service's process, with a service whose binary is unknown", tcpOwner{service, conn}, serviceProcess{service, ""}, serviceProcess{service, ""}, true},
		{"a child of that child", tcpOwner{7000, conn}, running, running, false},
		{"another process", tcpOwner{7001, conn}, running, running, false},
		{"a process whose parent had the service's pid before the service", tcpOwner{7002, conn}, running, running, false},
		{"a process that took the child's pid after the connection", tcpOwner{child, 250}, running, running, false},
		{"a process that took the service's pid after the connection", tcpOwner{service, 150}, running, running, false},
		{"a connection as old as its process", tcpOwner{child, 300}, running, running, false},
		{"no service running", tcpOwner{child, conn}, serviceProcess{}, serviceProcess{}, false},
		{"a service that restarted while the list was read", tcpOwner{child, conn}, running, serviceProcess{7003, ts}, false},
		{"a service that started while the list was read", tcpOwner{child, conn}, serviceProcess{7003, ts}, running, false},
		{"a process not in the list", tcpOwner{9999, conn}, running, running, false},
		{"a service not in the list", tcpOwner{7003, conn}, serviceProcess{9999, ts}, serviceProcess{9999, ts}, false},
	} {
		if got := openedByService(c.owner, procs, c.before, c.after); got != c.want {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}
