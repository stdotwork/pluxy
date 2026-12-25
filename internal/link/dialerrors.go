package link

import (
	"errors"
	"runtime"
	"syscall"
)

const (
	wsaehostdown    = syscall.Errno(10064)
	wsaehostunreach = syscall.Errno(10065)
	wsaeconnrefused = syscall.Errno(10061)
)

func refused(err error) bool { return refusedOn(runtime.GOOS, err) }

func refusedOn(system string, err error) bool {
	return errors.Is(err, syscall.ECONNREFUSED) || system == "windows" && errors.Is(err, wsaeconnrefused)
}

func hostAway(err error) bool { return hostAwayOn(runtime.GOOS, err) }

func hostAwayOn(system string, err error) bool {
	if errors.Is(err, syscall.EHOSTUNREACH) || errors.Is(err, syscall.EHOSTDOWN) {
		return true
	}
	return system == "windows" && (errors.Is(err, wsaehostunreach) || errors.Is(err, wsaehostdown))
}
