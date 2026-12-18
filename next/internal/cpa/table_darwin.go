//go:build darwin

package cpa

import (
	"bytes"
	"errors"
	"path/filepath"
	"syscall"
	"unsafe"
)

const (
	ctlKern       = 1
	kernProc      = 14
	kernProcAll   = 0
	kernProcPID   = 1
	kernProcargs2 = 49

	// From Darwin's <sys/proc_info.h>: a struct vnode_info_path is a 152-byte struct vnode_info and a
	// MAXPATHLEN path, and struct proc_vnodepathinfo holds two, the working folder's first:
	// https://github.com/apple-oss-distributions/xnu/blob/main/bsd/sys/proc_info.h
	procInfoCallPIDInfo  = 2
	procPIDVnodePathInfo = 9
	procPIDPathInfo      = 11
	vnodeInfoSize        = 152
	maxPathLen           = 1024
	vnodePathInfoSize    = 2 * (vnodeInfoSize + maxPathLen)
	pidPathInfoMaxSize   = 4 * maxPathLen
)

type sysctlTable struct{}

func systemTable() processTable { return sysctlTable{} }

func (sysctlTable) list() []procEntry {
	b, err := sysctl([]int32{ctlKern, kernProc, kernProcAll})
	if err != nil {
		return nil
	}
	return parseKinfoProcs(b)
}

func (sysctlTable) entry(pid int) (procEntry, bool) {
	b, err := sysctl([]int32{ctlKern, kernProc, kernProcPID, int32(pid)})
	if err != nil {
		return procEntry{}, false
	}
	entries := parseKinfoProcs(b)
	if len(entries) != 1 || entries[0].PID != pid {
		return procEntry{}, false
	}
	return entries[0], true
}

func (sysctlTable) command(pid int) (string, []string, bool) {
	_, argv, _, ok := procargs(pid)
	if !ok {
		return "", nil, false
	}
	buf := make([]byte, pidPathInfoMaxSize)
	if procInfo(pid, procPIDPathInfo, buf) != nil {
		return "", argv, true
	}
	return cString(buf), argv, true
}

func (sysctlTable) cwd(pid int) (string, bool) {
	buf := make([]byte, vnodePathInfoSize)
	if procInfo(pid, procPIDVnodePathInfo, buf) != nil {
		return "", false
	}
	cwd := cString(buf[vnodeInfoSize : vnodeInfoSize+maxPathLen])
	return cwd, filepath.IsAbs(cwd)
}

func (sysctlTable) environ(pid int) []string {
	_, _, env, ok := procargs(pid)
	if !ok {
		return nil
	}
	return env
}

func procargs(pid int) (string, []string, []string, bool) {
	size, err := syscall.SysctlUint32("kern.argmax")
	if err != nil || size == 0 {
		return "", nil, nil, false
	}
	buf := make([]byte, size)
	n := uintptr(size)
	if rawSysctl([]int32{ctlKern, kernProcargs2, int32(pid)}, &buf[0], &n) != nil {
		return "", nil, nil, false
	}
	return parseProcargs(buf[:n])
}

func sysctl(mib []int32) ([]byte, error) {
	for range 5 {
		n := uintptr(0)
		if err := rawSysctl(mib, nil, &n); err != nil {
			return nil, err
		}
		if n == 0 {
			return nil, nil
		}
		buf := make([]byte, n)
		err := rawSysctl(mib, &buf[0], &n)
		if errors.Is(err, syscall.ENOMEM) {
			continue
		}
		if err != nil {
			return nil, err
		}
		return buf[:n], nil
	}
	return nil, syscall.ENOMEM
}

func rawSysctl(mib []int32, old *byte, oldLen *uintptr) error {
	_, _, errno := syscall.Syscall6(syscall.SYS___SYSCTL, uintptr(unsafe.Pointer(&mib[0])), uintptr(len(mib)), uintptr(unsafe.Pointer(old)), uintptr(unsafe.Pointer(oldLen)), 0, 0)
	if errno != 0 {
		return errno
	}
	return nil
}

func procInfo(pid, flavor int, buf []byte) error {
	_, _, errno := syscall.Syscall6(syscall.SYS_PROC_INFO, procInfoCallPIDInfo, uintptr(pid), uintptr(flavor), 0, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	if errno != 0 {
		return errno
	}
	return nil
}

func cString(b []byte) string {
	if end := bytes.IndexByte(b, 0); end >= 0 {
		b = b[:end]
	}
	return string(b)
}
