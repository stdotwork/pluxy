package link

import (
	"errors"
	"net"
	"os"
	"syscall"
	"testing"
)

func TestADialErrorIsNamedByEachSystemsOwnNumber(t *testing.T) {
	dial := func(number syscall.Errno) error {
		return &net.OpError{Op: "dial", Net: "tcp", Err: os.NewSyscallError("connectex", number)}
	}
	for _, c := range []struct {
		name, system  string
		err           error
		refused, away bool
	}{
		{"refused", "linux", dial(syscall.ECONNREFUSED), true, false},
		{"refused, by Winsock's number", "windows", dial(10061), true, false},
		{"Winsock's number for refused elsewhere", "linux", dial(10061), false, false},
		{"no route", "linux", dial(syscall.EHOSTUNREACH), false, true},
		{"host down", "darwin", dial(syscall.EHOSTDOWN), false, true},
		{"no route, by Winsock's number", "windows", dial(10065), false, true},
		{"host down, by Winsock's number", "windows", dial(10064), false, true},
		{"Winsock's number for no route elsewhere", "linux", dial(10065), false, false},
		{"another error", "windows", errors.New("refused"), false, false},
	} {
		if got := refusedOn(c.system, c.err); got != c.refused {
			t.Errorf("%s: refused %v, want %v", c.name, got, c.refused)
		}
		if got := hostAwayOn(c.system, c.err); got != c.away {
			t.Errorf("%s: host away %v, want %v", c.name, got, c.away)
		}
	}
}
