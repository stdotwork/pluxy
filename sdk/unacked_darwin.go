package sdk

import "syscall"

func unackedBytes(raw syscall.RawConn) (int, error) {
	n := 0
	var got error
	err := raw.Control(func(fd uintptr) {
		n, got = syscall.GetsockoptInt(int(fd), syscall.SOL_SOCKET, syscall.SO_NWRITE)
	})
	if err == nil {
		err = got
	}
	return n, err
}

func resentEnough(syscall.RawConn) bool { return true }
