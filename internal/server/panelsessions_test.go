package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/management"
)

func sessionCall(m *Management, method, path, key string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, ManagementPrefix+path, strings.NewReader(`{"remember":true}`))
	r.Header.Set("Authorization", "Bearer "+key)
	r.Header.Set("User-Agent", "iPhone secret-device-name")
	r.Header.Set("Content-Type", "application/json")
	r.RemoteAddr = "192.0.2.24:4001"
	return servePanel(m, r)
}

func TestPanelSessionRevocation(t *testing.T) {
	m, _ := panelManagement(t)
	call := func(method, path, key string) *httptest.ResponseRecorder { return sessionCall(m, method, path, key) }
	if got := call("POST", sessionPath, "bad-key"); got.Code != 401 {
		t.Fatal(got.Code)
	}
	first := signedInKey(t, call("POST", sessionPath, "right-key"))
	second := signedInKey(t, call("POST", sessionPath, "right-key"))
	if first == second || first == "right-key" {
		t.Fatal("expected independent sessions")
	}
	if got := call("POST", sessionPath, first); got.Code != 403 {
		t.Fatalf("session issued another session: %d", got.Code)
	}
	listed := call("GET", sessionPath, first)
	var data management.PanelSessions
	if listed.Code != 200 || json.Unmarshal(listed.Body.Bytes(), &data) != nil || len(data.Sessions) != 2 || len(data.Failures) != 1 {
		t.Fatal(listed.Body.String())
	}
	for _, s := range []string{first, second, "right-key", "bad-key", "secret-device-name"} {
		if strings.Contains(listed.Body.String(), s) {
			t.Fatal("session list leaked a secret")
		}
	}
	if !data.Sessions[1].Current || data.Sessions[0].Current || data.Failures[0].Device != "iPhone" || data.Failures[0].Address != "192.0.2.24" {
		t.Fatal(data)
	}
	started, done := make(chan struct{}), make(chan struct{})
	m.Handle("GET /watch", func(w http.ResponseWriter, r *http.Request) { close(started); <-r.Context().Done(); close(done) })
	go call("GET", "/watch", second)
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("session did not start stream")
	}
	if got := call("DELETE", sessionPath+"/"+data.Sessions[0].ID, first); got.Code != 204 {
		t.Fatal(got.Code)
	}
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("signed out session kept stream open")
	}
	if call("GET", "/ping", second).Code != 401 || call("GET", "/ping", first).Code != 204 {
		t.Fatal("wrong session ended")
	}
	if call("DELETE", sessionPath+"/current", first).Code != 204 || call("GET", "/ping", first).Code != 401 {
		t.Fatal("sign-out failed")
	}
}

func TestPanelSessionsRespectScopeAndKeyChanges(t *testing.T) {
	m, _ := panelManagement(t)
	local := signedInKey(t, servePanel(m, panelSignInRequest(issuePanelCode(t, m))))
	if sessionCall(m, "GET", "/ping", local).Code != 401 {
		t.Fatal("local session worked remotely")
	}
	signed := signedInKey(t, sessionCall(m, "POST", sessionPath, "right-key"))
	m.cfg().ManagementAllowRemote = false
	if sessionCall(m, "GET", "/ping", signed).Code != 403 {
		t.Fatal("remote access off")
	}
	m.cfg().ManagementAllowRemote = true
	m.cfg().ManagementKey = "replacement"
	if sessionCall(m, "GET", "/ping", signed).Code != 401 {
		t.Fatal("session survived rotation")
	}
}

func TestPanelSessionCheck(t *testing.T) {
	m, _ := panelManagement(t)
	first := signedInKey(t, sessionCall(m, "POST", sessionPath, "right-key"))
	second := signedInKey(t, sessionCall(m, "POST", sessionPath, "right-key"))
	confirm := func(key, address, check string) int {
		r := httptest.NewRequest("POST", ManagementPrefix+sessionPath+"/current/confirm", strings.NewReader(`{"check":"`+check+`"}`))
		r.Header.Set("Authorization", "Bearer "+key)
		r.Header.Set("Content-Type", "application/json")
		r.RemoteAddr = address
		return servePanel(m, r).Code
	}
	const remote, local, check = "192.0.2.24:4001", "127.0.0.1:4001", "abcde01234567890"
	if confirm(first, local, check) != 403 || confirm("right-key", remote, check) != 403 || confirm(first, remote, "invalid") != 400 {
		t.Fatal("expected only a remote session with a valid reference to confirm")
	}
	if got := confirm(first, remote, check); got != 204 {
		t.Fatal(got)
	}
	var data management.PanelSessions
	listed := sessionCall(m, "GET", sessionPath, second)
	if json.Unmarshal(listed.Body.Bytes(), &data) != nil || len(data.Sessions) != 2 || data.Sessions[0].Check != "" || data.Sessions[1].Check != check {
		t.Fatal(listed.Body.String())
	}
}
