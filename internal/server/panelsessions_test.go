package server

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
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

func restartedPanel(t *testing.T, path, managementKey string) *Management {
	t.Helper()
	m, _ := panelManagement(t)
	m.cfg().ManagementKey = managementKey
	m.KeepPanelSessions(path)
	return m
}

func TestPanelSessionsAcrossRestarts(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state", "panel-sessions.json")
	before := restartedPanel(t, path, "right-key")
	stays := signedInKey(t, sessionCall(before, "POST", sessionPath, "right-key"))
	leaves := signedInKey(t, sessionCall(before, "POST", sessionPath, "right-key"))
	if got := sessionCall(before, "DELETE", sessionPath+"/current", leaves); got.Code != 204 {
		t.Fatal(got.Code, got.Body)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256([]byte("right-key"))
	for _, secret := range []string{stays, leaves, "right-key", hex.EncodeToString(digest[:])} {
		if strings.Contains(string(b), secret) {
			t.Fatal("the file holds a token, the key or a digest that lets the key be guessed fast")
		}
	}

	after := restartedPanel(t, path, "right-key")
	if got := sessionCall(after, "GET", "/ping", stays); got.Code != 204 {
		t.Fatalf("a restart ended a session: %d", got.Code)
	}
	if got := sessionCall(after, "GET", "/ping", leaves); got.Code != 401 {
		t.Fatalf("a restart brought back a signed-out session: %d", got.Code)
	}

	rekeyed := restartedPanel(t, path, "changed-while-stopped")
	if got := sessionCall(rekeyed, "GET", "/ping", stays); got.Code != 401 {
		t.Fatalf("a session outlived a key changed while pluxy was stopped: %d", got.Code)
	}
	if got := sessionCall(restartedPanel(t, path, "right-key"), "GET", "/ping", stays); got.Code != 401 {
		t.Fatalf("putting the old key back revived a session: %d", got.Code)
	}
}

func TestAKeyReplacedAndPutBackDoesNotReviveSessions(t *testing.T) {
	path := filepath.Join(t.TempDir(), "panel-sessions.json")
	m := restartedPanel(t, path, "right-key")
	token := signedInKey(t, sessionCall(m, "POST", sessionPath, "right-key"))
	m.cfg().ManagementKey = "replacement"
	if got := sessionCall(m, "GET", "/ping", token); got.Code != 401 {
		t.Fatal(got.Code)
	}
	if got := sessionCall(restartedPanel(t, path, "right-key"), "GET", "/ping", token); got.Code != 401 {
		t.Fatalf("putting the old key back revived a session: %d", got.Code)
	}
}

func TestExpiredPanelSessionsAreDroppedOnLoad(t *testing.T) {
	path := filepath.Join(t.TempDir(), "panel-sessions.json")
	token := signedInKey(t, sessionCall(restartedPanel(t, path, "right-key"), "POST", sessionPath, "right-key"))
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var kept keptPanelSessions
	if err := json.Unmarshal(b, &kept); err != nil {
		t.Fatal(err)
	}
	kept.Sessions[0].View.Expires = time.Now().Add(-time.Minute)
	if b, err = json.Marshal(kept); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatal(err)
	}
	m := restartedPanel(t, path, "right-key")
	if got := sessionCall(m, "GET", "/ping", token); got.Code != 401 || len(m.sessions.active) != 0 {
		t.Fatalf("an expired session came back: %d", got.Code)
	}
}

func TestADamagedPanelSessionsFileOnlySignsOut(t *testing.T) {
	for name, content := range map[string]string{"cut short": `{"v":1,"sess`, "empty": "", "newer": `{"v":99}`, "bad token": `{"v":1,"sessions":[{"token":"zz"}]}`} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "panel-sessions.json")
			if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
				t.Fatal(err)
			}
			m := restartedPanel(t, path, "right-key")
			if got := sessionCall(m, "GET", "/ping", sessionPrefix+strings.Repeat("A", 26)); got.Code != 401 {
				t.Fatal(got.Code)
			}
			token := signedInKey(t, sessionCall(m, "POST", sessionPath, "right-key"))
			if got := sessionCall(restartedPanel(t, path, "right-key"), "GET", "/ping", token); got.Code != 204 {
				t.Fatalf("signing in again was not kept: %d", got.Code)
			}
		})
	}
}

func TestASignOutThatCannotBeSavedIsNotConfirmed(t *testing.T) {
	path := filepath.Join(t.TempDir(), "panel-sessions.json")
	if err := os.MkdirAll(filepath.Join(path, "in-the-way"), 0o700); err != nil {
		t.Fatal(err)
	}
	m := restartedPanel(t, path, "right-key")
	token := signedInKey(t, sessionCall(m, "POST", sessionPath, "right-key"))
	if got := sessionCall(m, "DELETE", sessionPath+"/current", token); got.Code != 500 {
		t.Fatalf("sign-out confirmed though nothing was saved: %d", got.Code)
	}
	if got := sessionCall(m, "GET", "/ping", token); got.Code != 401 {
		t.Fatalf("the session still works: %d", got.Code)
	}
}
