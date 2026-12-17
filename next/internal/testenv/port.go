package testenv

import (
	"errors"
	"math/rand/v2"
	"net"
	"runtime"
	"strconv"
	"strings"
	"sync"

	"github.com/stdotwork/pluxy/next/internal/private"
)

const (
	pickFrom  = 20000
	pickTo    = 32768
	pickTries = 1000
)

var handedOut = struct {
	sync.Mutex
	ports map[int]bool
}{ports: map[int]bool{}}

func FreePort() (int, error) {
	lo, hi := ephemeralPorts()
	handedOut.Lock()
	defer handedOut.Unlock()
	for range pickTries {
		p := pickFrom + rand.IntN(pickTo-pickFrom)
		if p >= lo && p <= hi || handedOut.ports[p] || !bindable(p) {
			continue
		}
		handedOut.ports[p] = true
		return p, nil
	}
	return systemPort()
}

func systemPort() (int, error) {
	for range pickTries {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			return 0, err
		}
		p := ln.Addr().(*net.TCPAddr).Port
		ln.Close()
		if !handedOut.ports[p] {
			handedOut.ports[p] = true
			return p, nil
		}
	}
	return 0, errors.New("the system gave only ports handed out already")
}

func bindable(port int) bool {
	ln, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
	if err != nil {
		return false
	}
	ln.Close()
	return true
}

func ephemeralPorts() (lo, hi int) {
	if runtime.GOOS == "linux" {
		b, err := private.ReadFile("/proc/sys/net/ipv4/ip_local_port_range")
		if f := strings.Fields(string(b)); err == nil && len(f) == 2 {
			l, errL := strconv.Atoi(f[0])
			h, errH := strconv.Atoi(f[1])
			if errL == nil && errH == nil {
				return l, h
			}
		}
	}
	return 49152, 65535
}

func AddressInUse(text string) bool {
	return strings.Contains(text, "address already in use") ||
		strings.Contains(text, "Only one usage of each socket address")
}
