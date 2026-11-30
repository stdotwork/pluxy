package main

import (
	"errors"
	"io"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"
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
}
