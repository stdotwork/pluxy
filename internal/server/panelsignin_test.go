package server

import (
	"bytes"
	"context"
	"encoding/json"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/management"
)

const panelHost = "127.0.0.1:7589"

func panelManagement(t *testing.T) (*Management, *fakeClock) {
	t.Helper()
	m := lockoutManagement()
	m.LocalKey = "fake-local-key"
	clock := &fakeClock{time.Unix(1_800_000_000, 0)}
	m.panelCodes.now = clock.now
	m.throttle.local.now = clock.now
	m.throttle.codes.now = clock.now
	prev := sameUser
	sameUser = func(peer, local netip.AddrPort) connUser { return connUserThis }
	t.Cleanup(func() { sameUser = prev })
	return m, clock
}

func issuePanelCode(t *testing.T, m *Management) string {
	t.Helper()
	r := httptest.NewRequest(http.MethodPost, ManagementPrefix+panelCodesPath, nil)
	r.RemoteAddr = "127.0.0.1:40000"
	r.Header.Set("Authorization", "Bearer fake-local-key")
	w := httptest.NewRecorder()
	m.ServeHTTP(w, r)
	var reply management.PanelCodeReply
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &reply) != nil || reply.Code == "" {
		t.Fatalf("issuing a panel code: %d %s", w.Code, w.Body)
	}
	return reply.Code
}

func panelSignInRequest(code string) *http.Request {
	body, _ := json.Marshal(management.PanelSignInRequest{Code: code})
	r := httptest.NewRequest(http.MethodPost, "http://"+panelHost+ManagementPrefix+panelSignInPath, bytes.NewReader(body))
	r.RemoteAddr = "127.0.0.1:40001"
	r.Header.Set("Origin", "http://"+panelHost)
	r.Header.Set("Content-Type", "application/json")
	return r
}

func servePanel(m *Management, r *http.Request) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	m.ServeHTTP(w, r)
	return w
}

func signedInKey(t *testing.T, w *httptest.ResponseRecorder) string {
	t.Helper()
	var reply management.PanelSignInReply
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &reply) != nil {
		t.Fatalf("panel sign-in: %d %s, want 200", w.Code, w.Body)
	}
	if w.Header().Get("Cache-Control") != "no-store" {
		t.Errorf("panel sign-in reply Cache-Control %q, want no-store", w.Header().Get("Cache-Control"))
	}
	return reply.Key
}

func TestAPanelCodeSignsInOnce(t *testing.T) {
	m, _ := panelManagement(t)
	code := issuePanelCode(t, m)
	if got := signedInKey(t, servePanel(m, panelSignInRequest(code))); !strings.HasPrefix(got, sessionPrefix) {
		t.Errorf("panel sign-in gave %q, want a session", got)
	}
	if w := servePanel(m, panelSignInRequest(code)); w.Code != http.StatusUnauthorized || !strings.Contains(w.Body.String(), `"unauthorized"`) {
		t.Errorf("the same code a second time: %d %s, want 401 unauthorized", w.Code, w.Body)
	}
	other := issuePanelCode(t, m)
	if other == code {
		t.Fatal("two codes were the same")
	}
	if got := signedInKey(t, servePanel(m, panelSignInRequest(other))); !strings.HasPrefix(got, sessionPrefix) {
		t.Errorf("a second code gave %q", got)
	}
}

func TestAPanelCodeExpiresAfterAMinute(t *testing.T) {
	m, clock := panelManagement(t)
	early := issuePanelCode(t, m)
	late := issuePanelCode(t, m)
	clock.t = clock.t.Add(panelCodeFor - time.Second)
	signedInKey(t, servePanel(m, panelSignInRequest(early)))
	clock.t = clock.t.Add(time.Second)
	if w := servePanel(m, panelSignInRequest(late)); w.Code != http.StatusUnauthorized {
		t.Errorf("a code a minute old: %d %s, want 401", w.Code, w.Body)
	}
}

func TestAPanelCodeIsTakenOnlyByThePanelOnThisComputer(t *testing.T) {
	m, _ := panelManagement(t)
	code := issuePanelCode(t, m)
	cases := map[string]func(r *http.Request){
		"another machine": func(r *http.Request) { r.RemoteAddr = "198.51.100.7:40001" },
		"this machine's own address, not loopback": func(r *http.Request) {
			r.RemoteAddr = "192.0.2.10:40001"
			*r = *r.WithContext(context.WithValue(r.Context(), http.LocalAddrContextKey, &net.TCPAddr{IP: net.ParseIP("192.0.2.10"), Port: 7589}))
		},
		"through a proxy": func(r *http.Request) { r.Header.Set("X-Forwarded-For", "198.51.100.7") },
		"no Origin":       func(r *http.Request) { r.Header.Del("Origin") },
		"another Origin":  func(r *http.Request) { r.Header.Set("Origin", "http://evil.example") },
		"another port":    func(r *http.Request) { r.Header.Set("Origin", "http://127.0.0.1:9999") },
		"a null Origin":   func(r *http.Request) { r.Header.Set("Origin", "null") },
		"a name, not loopback": func(r *http.Request) {
			r.Host = "rebound.example:7589"
			r.Header.Set("Origin", "http://rebound.example:7589")
		},
		"another user's program": func(r *http.Request) {
			sameUser = func(peer, local netip.AddrPort) connUser { return connUserOther }
		},
	}
	for name, change := range cases {
		r := panelSignInRequest(code)
		change(r)
		if w := servePanel(m, r); w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), `"local_only"`) {
			t.Errorf("%s: %d %s, want 403 local_only", name, w.Code, w.Body)
		}
		sameUser = func(peer, local netip.AddrPort) connUser { return connUserThis }
	}
	r := panelSignInRequest(code)
	r.Host = "localhost:7589"
	r.Header.Set("Origin", "http://localhost:7589")
	if got := signedInKey(t, servePanel(m, r)); !strings.HasPrefix(got, sessionPrefix) {
		t.Errorf("after the refusals, the code at localhost gave %q", got)
	}
}

func TestAPanelCodeRefusalNamesItsReason(t *testing.T) {
	m, _ := panelManagement(t)
	code := issuePanelCode(t, m)
	cases := []struct {
		name   string
		user   connUser
		origin string
		says   string
	}{
		{"a browser at another origin", connUserThis, "http://evil.example", "opened at a loopback address in a browser"},
		{"a program of another user", connUserOther, "http://" + panelHost, "a program of the user pluxy runs as"},
		{"a connection whose owner is not found", connUserUnknown, "http://" + panelHost, "could not tell which user opened this connection"},
	}
	for _, c := range cases {
		sameUser = func(peer, local netip.AddrPort) connUser { return c.user }
		r := panelSignInRequest(code)
		r.Header.Set("Origin", c.origin)
		w := servePanel(m, r)
		var reply struct {
			Error struct{ Code, Message string }
		}
		_ = json.Unmarshal(w.Body.Bytes(), &reply)
		if w.Code != http.StatusForbidden || reply.Error.Code != "local_only" || !strings.Contains(reply.Error.Message, c.says) {
			t.Errorf("%s: %d %s, want 403 local_only saying %q", c.name, w.Code, w.Body, c.says)
		}
		if c.user == connUserUnknown && strings.Contains(reply.Error.Message, "loopback") {
			t.Errorf("%s: the message blames the browser: %s", c.name, reply.Error.Message)
		}
	}
}

func TestWrongPanelCodesAreCountedOnTheirOwn(t *testing.T) {
	m, clock := panelManagement(t)
	code := issuePanelCode(t, m)
	for i := range lockoutFailures {
		if w := servePanel(m, panelSignInRequest(anotherWrongKey())); w.Code != http.StatusUnauthorized {
			t.Fatalf("wrong code %d: %d %s, want 401", i+1, w.Code, w.Body)
		}
	}
	w := servePanel(m, panelSignInRequest(code))
	if w.Code != http.StatusForbidden || w.Header().Get("Retry-After") != "10" || !strings.Contains(w.Body.String(), `"blocked"`) {
		t.Errorf("after %d wrong codes, the right code: %d %s, Retry-After %q, want 403 blocked for 10 seconds", lockoutFailures, w.Code, w.Body, w.Header().Get("Retry-After"))
	}
	if !strings.Contains(w.Body.String(), "sign-in codes") {
		t.Errorf("the block says %s, want it to name sign-in codes", w.Body)
	}
	if w := lockoutCall(m, "127.0.0.1", "right-key"); w.Code != http.StatusNoContent {
		t.Errorf("after %d wrong codes, the management key from this machine: %d %s, want 204", lockoutFailures, w.Code, w.Body)
	}
	if w := lockoutCall(m, "127.0.0.1", "fake-local-key"); w.Code != http.StatusNoContent {
		t.Errorf("after %d wrong codes, the local key: %d %s, want 204", lockoutFailures, w.Code, w.Body)
	}
	clock.t = clock.t.Add(lockoutLocalFor)
	signedInKey(t, servePanel(m, panelSignInRequest(code)))
	for range lockoutFailures - 1 {
		servePanel(m, panelSignInRequest(anotherWrongKey()))
	}
	signedInKey(t, servePanel(m, panelSignInRequest(issuePanelCode(t, m))))
	if w := servePanel(m, panelSignInRequest(anotherWrongKey())); w.Code != http.StatusUnauthorized {
		t.Errorf("a right code did not clear the count: %d", w.Code)
	}
	for range 3 * lockoutFailures {
		if w := servePanel(m, panelSignInRequest("")); w.Code != http.StatusUnauthorized {
			t.Fatalf("an empty code: %d %s, want 401", w.Code, w.Body)
		}
	}
	signedInKey(t, servePanel(m, panelSignInRequest(issuePanelCode(t, m))))
}

func TestWrongManagementKeysDoNotBlockPanelCodes(t *testing.T) {
	m, _ := panelManagement(t)
	code := issuePanelCode(t, m)
	for range lockoutFailures {
		lockoutCall(m, "127.0.0.1", anotherWrongKey())
	}
	if w := lockoutCall(m, "127.0.0.1", "right-key"); w.Code != http.StatusForbidden {
		t.Fatalf("after %d wrong management keys, the right one: %d, want 403 blocked", lockoutFailures, w.Code)
	}
	signedInKey(t, servePanel(m, panelSignInRequest(code)))
}

func TestPanelCodesAreIssuedOnlyWithAKeyOnThisComputer(t *testing.T) {
	m, _ := panelManagement(t)
	for name, c := range map[string]struct {
		from, key string
		want      int
		code      string
	}{
		"no key":                        {"127.0.0.1", "", http.StatusUnauthorized, "unauthorized"},
		"a wrong key":                   {"127.0.0.1", "wrong", http.StatusUnauthorized, "unauthorized"},
		"the right key, from elsewhere": {"198.51.100.7", "right-key", http.StatusForbidden, "local_only"},
	} {
		r := httptest.NewRequest(http.MethodPost, ManagementPrefix+panelCodesPath, nil)
		r.RemoteAddr = net.JoinHostPort(c.from, "40000")
		if c.key != "" {
			r.Header.Set("Authorization", "Bearer "+c.key)
		}
		if w := servePanel(m, r); w.Code != c.want || !strings.Contains(w.Body.String(), `"`+c.code+`"`) {
			t.Errorf("%s: %d %s, want %d %s", name, w.Code, w.Body, c.want, c.code)
		}
	}
	r := httptest.NewRequest(http.MethodPost, ManagementPrefix+panelCodesPath, nil)
	r.RemoteAddr = "127.0.0.1:40000"
	r.Header.Set("Authorization", "Bearer right-key")
	if w := servePanel(m, r); w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), `"local_key_only"`) {
		t.Errorf("the management key from this machine: %d %s, want 403 local_key_only", w.Code, w.Body)
	}
	if got := issuePanelCode(t, m); got == "" {
		t.Error("the local key from this machine gave no code")
	}
}

func TestPanelCodesHeldAreBounded(t *testing.T) {
	m, clock := panelManagement(t)
	codes := []string{issuePanelCode(t, m)}
	for range panelCodesHeld {
		clock.t = clock.t.Add(time.Second)
		codes = append(codes, issuePanelCode(t, m))
	}
	if w := servePanel(m, panelSignInRequest(codes[0])); w.Code != http.StatusUnauthorized {
		t.Errorf("the oldest of %d codes: %d, want 401", panelCodesHeld+1, w.Code)
	}
	for _, code := range codes[1:] {
		signedInKey(t, servePanel(m, panelSignInRequest(code)))
	}
}

func TestPanelSignInLogsNoCodeOrKey(t *testing.T) {
	var logs bytes.Buffer
	prev := log.Writer()
	log.SetOutput(&logs)
	t.Cleanup(func() { log.SetOutput(prev) })
	m, _ := panelManagement(t)
	var codes []string
	for range lockoutFailures {
		code := issuePanelCode(t, m)
		signedInKey(t, servePanel(m, panelSignInRequest(code)))
		codes = append(codes, code)
	}
	for _, code := range append(codes, codes[0]) {
		servePanel(m, panelSignInRequest(code))
	}
	if !strings.Contains(logs.String(), "failed sign-in codes in a row from 127.0.0.1") {
		t.Fatalf("the lockout line is missing, so this test saw no logs: %q", logs.String())
	}
	for _, secret := range append(codes, "fake-local-key") {
		if strings.Contains(logs.String(), secret) {
			t.Errorf("the log holds %q: %s", secret, logs.String())
		}
	}
}
