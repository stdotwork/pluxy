package server

import (
	"bufio"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/next/management"
)

func panelServer(t *testing.T, m *Management, gate <-chan struct{}) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-gate
		m.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	return srv
}

func panelPost(addr, code string) string {
	body, _ := json.Marshal(management.PanelSignInRequest{Code: code})
	return fmt.Sprintf("POST %s%s HTTP/1.1\r\nHost: %s\r\nOrigin: http://%s\r\nContent-Type: application/json\r\nContent-Length: %d\r\n\r\n%s",
		ManagementPrefix, panelSignInPath, addr, addr, len(body), body)
}

func TestAPanelCodeOnARealConnection(t *testing.T) {
	m, _ := panelManagement(t)
	sameUser = openedByThisUser
	open := make(chan struct{})
	close(open)
	srv := panelServer(t, m, open)
	addr := srv.Listener.Addr().String()

	conn, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if _, err := conn.Write([]byte(panelPost(addr, issuePanelCode(t, m)))); err != nil {
		t.Fatal(err)
	}
	resp, err := http.ReadResponse(bufio.NewReader(conn), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Errorf("a client that stays connected: %d, want 200", resp.StatusCode)
	}
}

func TestAClientThatHalfClosesItsConnectionIsStillKnownByItsOwner(t *testing.T) {
	m, _ := panelManagement(t)
	sameUser = openedByThisUser
	code := issuePanelCode(t, m)
	gate := make(chan struct{})
	srv := panelServer(t, m, gate)
	addr := srv.Listener.Addr().String()

	conn, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	defer close(gate)
	peer := netip.MustParseAddrPort(conn.LocalAddr().String())
	local := netip.MustParseAddrPort(addr)
	if err := conn.SetDeadline(time.Now().Add(10 * time.Second)); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Write([]byte(panelPost(addr, code))); err != nil {
		t.Fatal(err)
	}
	if err := conn.(*net.TCPConn).CloseWrite(); err != nil {
		t.Fatal(err)
	}
	time.Sleep(50 * time.Millisecond)
	if uid, ok := connOwner(peer, local); !ok || uid != uint32(os.Getuid()) {
		t.Fatalf("the half-closed connection %s to %s: owner %d, found %v; want uid %d, found", peer, local, uid, ok, os.Getuid())
	}
	select {
	case gate <- struct{}{}:
	case <-time.After(10 * time.Second):
		t.Fatal("the request never reached core's handler")
	}
	resp, err := http.ReadResponse(bufio.NewReader(conn), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Errorf("a client of this user that half-closed after sending: %d, want 200", resp.StatusCode)
	}
}
