package server

import (
	"bufio"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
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

func TestAPanelCodeIsRefusedToAClientThatHalfClosesItsConnection(t *testing.T) {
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
	peer := netip.MustParseAddrPort(conn.LocalAddr().String())
	local := netip.MustParseAddrPort(addr)
	if _, ok := connOwner(peer, local); !ok {
		t.Fatalf("the connection %s to %s is not listed as established, so this test shows nothing", peer, local)
	}
	if _, err := conn.Write([]byte(panelPost(addr, code))); err != nil {
		t.Fatal(err)
	}
	if err := conn.(*net.TCPConn).CloseWrite(); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		if _, ok := connOwner(peer, local); !ok {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the half-closed connection is still listed as established")
		}
		time.Sleep(5 * time.Millisecond)
	}
	close(gate)
	resp, err := http.ReadResponse(bufio.NewReader(conn), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var reply struct{ Error struct{ Code string } }
	_ = json.NewDecoder(resp.Body).Decode(&reply)
	if resp.StatusCode != http.StatusForbidden || reply.Error.Code != "local_only" {
		t.Errorf("a client that half-closed after sending: %d %s, want 403 local_only", resp.StatusCode, reply.Error.Code)
	}
	sameUser = func(peer, local netip.AddrPort) connUser { return connUserThis }
	signedInKey(t, servePanel(m, panelSignInRequest(code)))
}
