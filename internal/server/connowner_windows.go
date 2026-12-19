//go:build windows

package server

import (
	"net/netip"
	"strconv"
	"strings"
	"syscall"
	"unicode/utf16"
	"unsafe"
)

// Tailscale runs on Windows as this LocalSystem service, whose process starts the child
// `tailscaled.exe /subproc` that does the work, so the child opens `tailscale serve`'s connections.
// https://github.com/tailscale/tailscale/blob/v1.106.6/cmd/tailscaled/tailscaled_windows.go#L94
// https://github.com/tailscale/tailscale/blob/v1.106.6/cmd/tailscaled/tailscaled_windows.go#L209-L217
const tailscaleService = "Tailscale"

const (
	tcpTableOwnerModuleAll   = 8
	errorInsufficientBuffer  = 122
	systemProcessInformation = 5
	statusInfoLengthMismatch = 0xC0000004
	scManagerConnect         = 0x0001
	serviceQueryConfig       = 0x0001
	serviceQueryStatus       = 0x0004
	scStatusProcessInfo      = 0
	serviceRunning           = 4
	serviceConfigMaxSize     = 8192

	processQueryLimitedInformation = 0x1000
)

var (
	iphlpapi                     = syscall.NewLazyDLL("iphlpapi.dll")
	procGetExtendedTcpTable      = iphlpapi.NewProc("GetExtendedTcpTable")
	ntdll                        = syscall.NewLazyDLL("ntdll.dll")
	procNtQuerySystemInformation = ntdll.NewProc("NtQuerySystemInformation")
	advapi32                     = syscall.NewLazyDLL("advapi32.dll")
	procOpenSCManagerW           = advapi32.NewProc("OpenSCManagerW")
	procOpenServiceW             = advapi32.NewProc("OpenServiceW")
	procQueryServiceStatusEx     = advapi32.NewProc("QueryServiceStatusEx")
	procQueryServiceConfigW      = advapi32.NewProc("QueryServiceConfigW")
	procCloseServiceHandle       = advapi32.NewProc("CloseServiceHandle")
)

func SeesBehindRootProxy() bool {
	if strconv.IntSize != 64 {
		return false
	}
	_, ok := localSystemService(tailscaleService)
	return ok
}

func openedByThisUser(peer, local netip.AddrPort) connUser {
	if strconv.IntSize != 64 {
		return connUserUnknown
	}
	o, ok := tcpConnOwner(peer, local)
	if !ok {
		return connUserUnknown
	}
	h, err := syscall.OpenProcess(processQueryLimitedInformation, false, o.pid)
	if err != nil {
		return connUserUnknown
	}
	defer syscall.CloseHandle(h)
	var created, exited, kernel, user syscall.Filetime
	if syscall.GetProcessTimes(h, &created, &exited, &kernel, &user) != nil || filetime(created) <= 0 || filetime(created) >= o.created {
		return connUserUnknown
	}
	theirs, ok := processUser(h)
	if !ok {
		return connUserUnknown
	}
	self, _ := syscall.GetCurrentProcess()
	ours, ok := processUser(self)
	if !ok {
		return connUserUnknown
	}
	if theirs == ours {
		return connUserThis
	}
	return connUserOther
}

func processUser(h syscall.Handle) (string, bool) {
	var t syscall.Token
	if syscall.OpenProcessToken(h, syscall.TOKEN_QUERY, &t) != nil {
		return "", false
	}
	defer t.Close()
	u, err := t.GetTokenUser()
	if err != nil {
		return "", false
	}
	sid, err := u.User.Sid.String()
	return sid, err == nil && sid != ""
}

func filetime(t syscall.Filetime) int64 {
	return int64(t.HighDateTime)<<32 | int64(t.LowDateTime)
}

func openedByRoot(peer, local netip.AddrPort) bool {
	if strconv.IntSize != 64 {
		return false
	}
	o, ok := tcpConnOwner(peer, local)
	if !ok {
		return false
	}
	before, ok := localSystemService(tailscaleService)
	if !ok {
		return false
	}
	procs, ok := processList()
	if !ok {
		return false
	}
	after, ok := localSystemService(tailscaleService)
	return ok && openedByService(o, procs, before, after)
}

func tcpConnOwner(peer, local netip.AddrPort) (tcpOwner, bool) {
	for _, t := range []struct {
		family uint32
		layout tcpTableLayout
	}{{syscall.AF_INET, tcp4Table}, {syscall.AF_INET6, tcp6Table}} {
		table, ok := tcpTable(t.family)
		if !ok {
			continue
		}
		if o, ok := findTCPTableOwner(table, t.layout, peer, local); ok {
			return o, true
		}
	}
	return tcpOwner{}, false
}

func tcpTable(family uint32) ([]byte, bool) {
	var size uint32
	var buf []uint64
	for range 3 {
		var p unsafe.Pointer
		if len(buf) > 0 {
			p, size = unsafe.Pointer(&buf[0]), uint32(len(buf)*8)
		}
		r, _, _ := procGetExtendedTcpTable.Call(uintptr(p), uintptr(unsafe.Pointer(&size)), 0, uintptr(family), tcpTableOwnerModuleAll, 0)
		if r == 0 && len(buf) > 0 {
			return asBytes(buf), true
		}
		if r != errorInsufficientBuffer {
			return nil, false
		}
		buf = make([]uint64, size/8+1)
	}
	return nil, false
}

func processList() (map[uint32]process, bool) {
	var need uint32
	buf := make([]uint64, 1<<15)
	for range 4 {
		r, _, _ := procNtQuerySystemInformation.Call(systemProcessInformation, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)*8), uintptr(unsafe.Pointer(&need)))
		if r == 0 {
			return parseProcessList(asBytes(buf)[:min(int(need), len(buf)*8)], uintptr(unsafe.Pointer(&buf[0])))
		}
		if uint32(r) != statusInfoLengthMismatch {
			return nil, false
		}
		buf = make([]uint64, need/8+1<<12)
	}
	return nil, false
}

type serviceStatusProcess struct {
	ServiceType, CurrentState, ControlsAccepted, Win32ExitCode, ServiceSpecificExitCode, CheckPoint, WaitHint, ProcessID, ServiceFlags uint32
}

type queryServiceConfig struct {
	ServiceType, StartType, ErrorControl uint32
	BinaryPathName, LoadOrderGroup       uintptr
	TagID                                uint32
	Dependencies, StartName, DisplayName uintptr
}

func localSystemService(name string) (serviceProcess, bool) {
	m, _, _ := procOpenSCManagerW.Call(0, 0, scManagerConnect)
	if m == 0 {
		return serviceProcess{}, false
	}
	defer procCloseServiceHandle.Call(m)
	n, err := syscall.UTF16PtrFromString(name)
	if err != nil {
		return serviceProcess{}, false
	}
	s, _, _ := procOpenServiceW.Call(m, uintptr(unsafe.Pointer(n)), serviceQueryConfig|serviceQueryStatus)
	if s == 0 {
		return serviceProcess{}, false
	}
	defer procCloseServiceHandle.Call(s)
	var st serviceStatusProcess
	var need uint32
	r, _, _ := procQueryServiceStatusEx.Call(s, scStatusProcessInfo, uintptr(unsafe.Pointer(&st)), unsafe.Sizeof(st), uintptr(unsafe.Pointer(&need)))
	if r == 0 || st.CurrentState != serviceRunning || st.ProcessID == 0 {
		return serviceProcess{}, false
	}
	buf := make([]uint64, serviceConfigMaxSize/8)
	r, _, _ = procQueryServiceConfigW.Call(s, uintptr(unsafe.Pointer(&buf[0])), serviceConfigMaxSize, uintptr(unsafe.Pointer(&need)))
	if r == 0 {
		return serviceProcess{}, false
	}
	cfg := (*queryServiceConfig)(unsafe.Pointer(&buf[0]))
	start, ok := stringIn(buf, cfg.StartName)
	if !ok || !strings.EqualFold(start, "LocalSystem") {
		return serviceProcess{}, false
	}
	binaryPath, ok := stringIn(buf, cfg.BinaryPathName)
	if !ok {
		return serviceProcess{}, false
	}
	return serviceProcess{st.ProcessID, serviceImage(binaryPath)}, true
}

func stringIn(buf []uint64, at uintptr) (string, bool) {
	base := uintptr(unsafe.Pointer(&buf[0]))
	if at < base || at >= base+uintptr(len(buf)*8) || (at-base)%2 != 0 {
		return "", false
	}
	chars := unsafe.Slice((*uint16)(unsafe.Pointer(&buf[0])), len(buf)*4)[(at-base)/2:]
	for i, c := range chars {
		if c == 0 {
			return string(utf16.Decode(chars[:i])), true
		}
	}
	return "", false
}

func asBytes(buf []uint64) []byte {
	return unsafe.Slice((*byte)(unsafe.Pointer(&buf[0])), len(buf)*8)
}
