package main

import (
	"errors"
	"io"
	"net"
	"net/http"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/internal/core"
)

func getBody(t *testing.T, addr string) string {
	t.Helper()
	client := &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{DisableKeepAlives: true}}
	resp, err := client.Get("http://" + addr + "/")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return string(b)
}

func newTestListenerSet(t *testing.T) (*listenerSet, string, chan error) {
	t.Helper()
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, "served on "+r.Context().Value(http.LocalAddrContextKey).(net.Addr).String())
	})}
	errc := make(chan error, 2)
	set := newListenerSet(srv, false, errc)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	set.serve(ln)
	t.Cleanup(func() { srv.Close() })
	return set, ln.Addr().String(), errc
}

func TestListenerSetServesASecondAddressWithTheSameHandler(t *testing.T) {
	set, first, errc := newTestListenerSet(t)
	second, err := set.Listen("127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	if second == first {
		t.Fatalf("both addresses are %s", first)
	}
	if got := getBody(t, first); got != "served on "+first {
		t.Errorf("first: %q", got)
	}
	if got := getBody(t, second); got != "served on "+second {
		t.Errorf("second: %q", got)
	}
	addrs := set.Addrs()
	if len(addrs) != 2 || !(addrs[0] == first && addrs[1] == second || addrs[0] == second && addrs[1] == first) {
		t.Errorf("Addrs %v, want %s and %s", addrs, first, second)
	}
	select {
	case err := <-errc:
		t.Errorf("run was told of an error: %v", err)
	default:
	}
}

func TestListenerSetCloseEndsOneAddressNotTheServer(t *testing.T) {
	set, first, errc := newTestListenerSet(t)
	second, err := set.Listen("127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	if err := set.Close(second); err != nil {
		t.Fatal(err)
	}
	if conn, err := net.DialTimeout("tcp", second, time.Second); err == nil {
		conn.Close()
		t.Errorf("%s still accepts connections", second)
	}
	if got := getBody(t, first); got != "served on "+first {
		t.Errorf("the first address after the close: %q", got)
	}
	if addrs := set.Addrs(); len(addrs) != 1 || addrs[0] != first {
		t.Errorf("Addrs %v", addrs)
	}
	select {
	case err := <-errc:
		t.Errorf("closing an address reached run: %v", err)
	case <-time.After(300 * time.Millisecond):
	}
}

func TestListenerSetRefusesToCloseTheLastAddress(t *testing.T) {
	set, first, errc := newTestListenerSet(t)
	err := set.Close(first)
	if err == nil || !strings.Contains(err.Error(), "only address") {
		t.Fatalf("Close of the last address: %v", err)
	}
	if got := getBody(t, first); got != "served on "+first {
		t.Errorf("the last address after the refused close: %q", got)
	}
	if err := set.Close("127.0.0.1:1"); err == nil {
		t.Errorf("closing an address core does not answer on succeeded")
	}
	select {
	case err := <-errc:
		t.Errorf("run was told of an error: %v", err)
	default:
	}
}

func TestListenerSetSwapMovesToAnotherHostOnTheSamePort(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("a change of host waits for a restart on Windows")
	}
	set, first, errc := newTestListenerSet(t)
	_, port, _ := net.SplitHostPort(first)
	kept, err := net.Dial("tcp", first)
	if err != nil {
		t.Fatal(err)
	}
	defer kept.Close()
	now, err := set.Swap(first, "0.0.0.0:"+port)
	if err != nil {
		t.Fatal(err)
	}
	if got := getBody(t, first); !strings.HasPrefix(got, "served on ") {
		t.Errorf("after the swap: %q", got)
	}
	if addrs := set.Addrs(); len(addrs) != 1 || addrs[0] != now {
		t.Errorf("Addrs %v, want %s", addrs, now)
	}
	if _, err := set.Swap(now, "192.0.2.1:"+port); err == nil {
		t.Fatal("swapping to an address this computer does not have succeeded")
	}
	if got := getBody(t, first); !strings.HasPrefix(got, "served on ") {
		t.Errorf("after the failed swap: %q", got)
	}
	select {
	case err := <-errc:
		t.Errorf("a swap reached run: %v", err)
	case <-time.After(300 * time.Millisecond):
	}
}

func TestListenerSetSwapOutlastsALeftoverCopyOfTheOldSocket(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("a change of host waits for a restart on Windows")
	}
	for _, c := range []struct {
		name  string
		held  time.Duration
		moves bool
	}{
		{"a short while", swapWait / 5, true},
		{"longer than the new address is tried", 3 * swapWait, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			set, first, errc := newTestListenerSet(t)
			_, port, _ := net.SplitHostPort(first)
			leftover, err := set.listener(first, nil).(*net.TCPListener).File()
			if err != nil {
				t.Fatal(err)
			}
			released := time.AfterFunc(c.held, func() { leftover.Close() })
			defer released.Stop()
			now, err := set.Swap(first, "0.0.0.0:"+port)
			if (err == nil) != c.moves || err != nil && !core.PortInUse(err) {
				t.Errorf("Swap = %q, %v; want it to move: %v", now, err, c.moves)
			}
			if addrs := set.Addrs(); len(addrs) != 1 || (addrs[0] == first) == c.moves {
				t.Errorf("Addrs %v after leaving %s; want it to move: %v", addrs, first, c.moves)
			}
			if got := getBody(t, first); !strings.HasPrefix(got, "served on ") {
				t.Errorf("after the swap: %q", got)
			}
			select {
			case err := <-errc:
				t.Errorf("a swap reached run: %v", err)
			case <-time.After(300 * time.Millisecond):
			}
		})
	}
}

func TestListenerSetSwapKeepsTheOldAddressWhenThePortIsTaken(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("only Linux has every 127.0.0.0/8 address without setup")
	}
	set, first, errc := newTestListenerSet(t)
	_, port, _ := net.SplitHostPort(first)
	other, err := net.Listen("tcp", "127.0.0.2:"+port)
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	if _, err := set.Swap(first, "0.0.0.0:"+port); !core.PortInUse(err) {
		t.Errorf("Swap onto a taken port: %v, want that it is in use", err)
	}
	if got := getBody(t, first); !strings.HasPrefix(got, "served on ") {
		t.Errorf("after the refused swap: %q", got)
	}
	select {
	case err := <-errc:
		t.Errorf("a refused swap reached run: %v", err)
	case <-time.After(300 * time.Millisecond):
	}
}

func TestListenerSetReportsAServerThatFails(t *testing.T) {
	srv := &http.Server{Handler: http.NotFoundHandler()}
	errc := make(chan error, 2)
	set := newListenerSet(srv, false, errc)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	set.serve(ln)
	srv.Close()
	select {
	case err := <-errc:
		if !errors.Is(err, http.ErrServerClosed) {
			t.Errorf("error %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("run was not told that the server ended")
	}
}

func TestListenerSetListenFailsOnABusyAddress(t *testing.T) {
	set, first, _ := newTestListenerSet(t)
	if _, err := set.Listen(first); err == nil {
		t.Fatal("listening twice on one address succeeded")
	}
	if addrs := set.Addrs(); len(addrs) != 1 {
		t.Errorf("Addrs %v", addrs)
	}
}

func TestListenerSetCloseEndsKeptConnectionsOnceIdle(t *testing.T) {
	set, _, _ := newTestListenerSet(t)
	second, err := set.Listen("127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{}}
	get := func() error {
		resp, err := client.Get("http://" + second + "/")
		if err != nil {
			return err
		}
		_, _ = io.ReadAll(resp.Body)
		return resp.Body.Close()
	}
	if err := get(); err != nil {
		t.Fatal(err)
	}
	ln := set.listener(second, nil)
	if err := set.Close(second); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for get() == nil {
		if time.Now().After(deadline) {
			t.Fatalf("a connection kept alive before %s closed still reaches the server", second)
		}
		time.Sleep(50 * time.Millisecond)
	}
	if set.keep(ln) != nil {
		t.Fatal("a closed listener was handed to the next core")
	}
}

func TestAKeptListenerServesTheConnectionsMadeWhileNoServerRan(t *testing.T) {
	set, addr, _ := newTestListenerSet(t)
	kept := set.keep(set.listener(addr, nil))
	t.Cleanup(func() { kept.Close() })
	if err := set.srv.Shutdown(t.Context()); err != nil {
		t.Fatal(err)
	}
	body := make(chan string, 1)
	conn, err := net.DialTimeout("tcp", addr, 5*time.Second)
	if err != nil {
		t.Fatalf("a connection made between two servers was refused: %v", err)
	}
	defer conn.Close()
	go func() {
		_, _ = io.WriteString(conn, "GET / HTTP/1.0\r\n\r\n")
		b, _ := io.ReadAll(conn)
		body <- string(b)
	}()

	ln, err := listenAgain(kept, addr)
	if err != nil {
		t.Fatal(err)
	}
	next := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "served by the next server") })}
	newListenerSet(next, false, make(chan error, 1)).serve(ln)
	t.Cleanup(func() { next.Close() })
	select {
	case got := <-body:
		if !strings.HasSuffix(got, "served by the next server") {
			t.Errorf("reply %q", got)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the connection made between two servers got no reply")
	}
}

func TestKeepingAListenerServesTheConnectionsAlreadyAccepted(t *testing.T) {
	set, addr, _ := newTestListenerSet(t)
	conn, err := net.DialTimeout("tcp", addr, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	for accepted := 0; accepted == 0; time.Sleep(time.Millisecond) {
		set.mu.Lock()
		accepted = len(set.conns)
		set.mu.Unlock()
	}
	body := make(chan string, 1)
	time.AfterFunc(100*time.Millisecond, func() {
		_, _ = io.WriteString(conn, "GET / HTTP/1.0\r\n\r\n")
		b, _ := io.ReadAll(conn)
		body <- string(b)
	})
	kept := set.keep(set.listener(addr, nil))
	t.Cleanup(func() { kept.Close() })
	if err := set.srv.Shutdown(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := <-body; !strings.HasSuffix(got, "served on "+addr) {
		t.Errorf("a connection opened before the restart and used just after it began got %q", got)
	}
}

func TestAKeptListenerIsUsedAgainOnlyForTheAddressItIsBoundTo(t *testing.T) {
	bound := func(ip string) *net.TCPAddr { return &net.TCPAddr{IP: net.ParseIP(ip), Port: 7600} }
	for _, tc := range []struct {
		listen string
		bound  *net.TCPAddr
		want   bool
	}{
		{"127.0.0.1:7600", bound("127.0.0.1"), true},
		{"127.0.0.1:0", bound("127.0.0.1"), true},
		{":7600", bound("::"), true},
		{"0.0.0.0:7600", bound("0.0.0.0"), true},
		{"127.0.0.1:7601", bound("127.0.0.1"), false},
		{"0.0.0.0:7600", bound("127.0.0.1"), false},
		{"127.0.0.1:7600", bound("0.0.0.0"), false},
		{":7600", bound("0.0.0.0"), false},
	} {
		if got := opens(tc.listen, tc.bound); got != tc.want {
			t.Errorf("listen %s on the socket bound to %s: %v, want %v", tc.listen, tc.bound, got, tc.want)
		}
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	moved, err := listenAgain(ln, "127.0.0.2:0")
	if err != nil {
		t.Skipf("this system has no second loopback address: %v", err)
	}
	defer moved.Close()
	if moved == ln {
		t.Error("another address got the kept socket")
	}
	if c, err := net.DialTimeout("tcp", ln.Addr().String(), time.Second); err == nil {
		c.Close()
		t.Error("the old address still takes connections")
	}
}
