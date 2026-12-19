package testenv

import (
	"net"
	"sync"
	"testing"
)

func TestFreePortGivesNoPortTheSystemHandsOutNorAnyPortTwice(t *testing.T) {
	const picks = 200
	ports := make(chan int, picks)
	var wg sync.WaitGroup
	for range picks {
		wg.Go(func() {
			p, err := FreePort()
			if err != nil {
				t.Error(err)
				return
			}
			ports <- p
		})
	}
	wg.Wait()
	close(ports)
	given := map[int]bool{}
	for p := range ports {
		if given[p] {
			t.Errorf("FreePort gave port %d twice", p)
		}
		given[p] = true
	}

	for range 2000 {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		defer ln.Close()
		if p := ln.Addr().(*net.TCPAddr).Port; given[p] {
			t.Errorf("the system handed out port %d for port 0, which FreePort gave", p)
		}
	}
}
