package server

import (
	"encoding/binary"
	"strings"
	"unicode/utf16"
)

// The SYSTEM_PROCESS_INFORMATION entries NtQuerySystemInformation writes for SystemProcessInformation
// on 64-bit Windows. They name every process's parent, creation time and executable's file name,
// which a program of a user who is not an administrator cannot open a process of LocalSystem to read.
// The image name's buffer is an address inside the list.
// https://learn.microsoft.com/en-us/windows/win32/api/winternl/nf-winternl-ntquerysysteminformation
// https://github.com/golang/sys/blob/v0.51.0/windows/types_windows.go#L3219-L3234
const (
	processEntryCreated     = 32
	processEntryImageLength = 56
	processEntryImageBuffer = 64
	processEntryPID         = 80
	processEntryParent      = 88
	processEntryMinSize     = 104
)

type process struct {
	parent  uint32
	created int64
	image   string
}

type serviceProcess struct {
	pid   uint32
	image string
}

func parseProcessList(list []byte, base uintptr) (map[uint32]process, bool) {
	procs := map[uint32]process{}
	for off := 0; ; {
		if off+processEntryMinSize > len(list) {
			return nil, false
		}
		e := list[off:]
		image, ok := imageName(list, base, e)
		if !ok {
			return nil, false
		}
		procs[uint32(binary.LittleEndian.Uint64(e[processEntryPID:]))] = process{
			parent:  uint32(binary.LittleEndian.Uint64(e[processEntryParent:])),
			created: int64(binary.LittleEndian.Uint64(e[processEntryCreated:])),
			image:   image,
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

func imageName(list []byte, base uintptr, e []byte) (string, bool) {
	n := uint64(binary.LittleEndian.Uint16(e[processEntryImageLength:]))
	if n == 0 {
		return "", true
	}
	at := binary.LittleEndian.Uint64(e[processEntryImageBuffer:])
	if n%2 != 0 || at < uint64(base) || at-uint64(base) > uint64(len(list)) || n > uint64(len(list))-(at-uint64(base)) {
		return "", false
	}
	b := list[at-uint64(base):][:n]
	chars := make([]uint16, n/2)
	for i := range chars {
		chars[i] = binary.LittleEndian.Uint16(b[2*i:])
	}
	return string(utf16.Decode(chars)), true
}

func serviceImage(binaryPath string) string {
	path, ok := strings.CutPrefix(binaryPath, `"`)
	if ok {
		path, _, ok = strings.Cut(path, `"`)
		if !ok {
			return ""
		}
	} else {
		path, _, _ = strings.Cut(path, " ")
	}
	return path[strings.LastIndexAny(path, `\/`)+1:]
}

func openedByService(o tcpOwner, procs map[uint32]process, before, after serviceProcess) bool {
	if before != after || before.pid == 0 {
		return false
	}
	p, ok := procs[o.pid]
	if !ok || p.created >= o.created {
		return false
	}
	if o.pid == before.pid {
		return true
	}
	s, ok := procs[before.pid]
	return ok && p.parent == before.pid && s.created < p.created && before.image != "" && strings.EqualFold(p.image, before.image)
}
