package server

import "encoding/binary"

// The SYSTEM_PROCESS_INFORMATION entries NtQuerySystemInformation writes for SystemProcessInformation
// on 64-bit Windows. They name every process's parent and creation time, which a program of a user
// who is not an administrator cannot open a process of LocalSystem to read.
// https://learn.microsoft.com/en-us/windows/win32/api/winternl/nf-winternl-ntquerysysteminformation
// https://github.com/golang/sys/blob/v0.51.0/windows/types_windows.go#L3219-L3234
const (
	processEntryCreated = 32
	processEntryPID     = 80
	processEntryParent  = 88
	processEntryMinSize = 104
)

type process struct {
	parent  uint32
	created int64
}

func parseProcessList(list []byte) (map[uint32]process, bool) {
	procs := map[uint32]process{}
	for off := 0; ; {
		if off+processEntryMinSize > len(list) {
			return nil, false
		}
		e := list[off:]
		procs[uint32(binary.LittleEndian.Uint64(e[processEntryPID:]))] = process{
			parent:  uint32(binary.LittleEndian.Uint64(e[processEntryParent:])),
			created: int64(binary.LittleEndian.Uint64(e[processEntryCreated:])),
		}
		next := int(binary.LittleEndian.Uint32(e))
		if next == 0 {
			return procs, true
		}
		if next < processEntryMinSize {
			return nil, false
		}
		off += next
	}
}

func openedByService(o tcpOwner, procs map[uint32]process, service uint32) bool {
	p, ok := procs[o.pid]
	if service == 0 || !ok || p.created >= o.created {
		return false
	}
	if o.pid == service {
		return true
	}
	s, ok := procs[service]
	return ok && p.parent == service && s.created < p.created
}
