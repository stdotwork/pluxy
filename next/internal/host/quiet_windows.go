package host

import (
	"syscall"
	"unsafe"
)

var procWSAPoll = syscall.NewLazyDLL("ws2_32.dll").NewProc("WSAPoll")

const pollReadNormal = 0x0100

type wsaPollFD struct {
	fd      syscall.Handle
	events  int16
	revents int16
}

func socketQuiet(fd uintptr) bool {
	p := wsaPollFD{fd: syscall.Handle(fd), events: pollReadNormal}
	n, _, _ := procWSAPoll.Call(uintptr(unsafe.Pointer(&p)), 1, 0)
	return n == 0
}
