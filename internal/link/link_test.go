package link

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"

	"github.com/stdotwork/pluxy/internal/manage/respond"
	"github.com/stdotwork/pluxy/internal/server"
	"github.com/stdotwork/pluxy/internal/testenv"
	"github.com/stdotwork/pluxy/management"
)

const (
	homeID = "11111111111111111111111111111111"
	nodeID = "22222222222222222222222222222222"
)

type pair struct {
	home    *Home
	node    *Node
	srv     *httptest.Server
	serving atomic.Pointer[http.ServeMux]
	homeDir string
	nodeDir string
}

func newPair(t *testing.T) *pair {
	t.Helper()
	return newPairBehind(t, func(h http.Handler) http.Handler { return h })
}

func newPairBehind(t *testing.T, front func(http.Handler) http.Handler) *pair {
	t.Helper()
	return newPairWithHome(t, homeID, front)
}

func newPairWithHome(t *testing.T, id string, front func(http.Handler) http.Handler) *pair {
	t.Helper()
	p := &pair{homeDir: t.TempDir(), nodeDir: t.TempDir()}
	p.home = NewHome(filepath.Join(p.homeDir, "devices.json"), Self{CoreID: id, Name: "server-x", Version: "1.0.0", OS: "linux"})
	p.serveHome()
	p.srv = httptest.NewServer(front(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p.serving.Load().ServeHTTP(w, r)
	})))
	t.Cleanup(p.srv.Close)
	t.Cleanup(func() { p.home.Stop() })
	p.node = p.newNode(t)
	return p
}

func (p *pair) serveHome() {
	gate := server.NewManagement(func() *server.Config { return &server.Config{} }, nil, nil)
	mux := http.NewServeMux()
	mux.Handle(Prefix, p.home.Handler(gate))
	mux.HandleFunc("GET "+WellKnown, p.home.ServeDescriptor)
	p.serving.Store(mux)
}

func (p *pair) newNode(t *testing.T) *Node {
	n := newNodeIn(p.nodeDir, Self{CoreID: nodeID, Name: "laptop", Version: "1.0.1", OS: "darwin"})
	n.SetIsHome(func() error { return nil })
	n.Start()
	t.Cleanup(n.Stop)
	return n
}

func newNodeIn(dir string, self Self) *Node {
	return NewNode(filepath.Join(dir, "home-link.json"), filepath.Join(dir, "link-ended.json"), self, acceptAnyConfig)
}

func list(t *testing.T, h *Home) management.DevicesReply {
	t.Helper()
	l, err := h.List()
	if err != nil {
		t.Fatal(err)
	}
	return l
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatalf("not within 5s: %s", what)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func (p *pair) link(t *testing.T) management.LinkStatus {
	t.Helper()
	if _, err := p.home.Open(0); err != nil {
		t.Fatal(err)
	}
	s, err := p.node.Link(context.Background(), p.srv.URL, "work laptop")
	if err != nil {
		t.Fatal(err)
	}
	if s.State != management.LinkWaiting || s.Match == "" || s.Home == nil || s.Home.CoreID != homeID {
		t.Fatalf("after Link: %+v", s)
	}
	return s
}

func (p *pair) approve(t *testing.T, match string) {
	t.Helper()
	q, ok := p.home.Find(match)
	if !ok {
		t.Fatalf("the home lists no request with match %q: %+v", match, list(t, p.home))
	}
	if _, err := p.home.Approve(q.ID); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the device is online", func() bool {
		s := p.node.Status()
		l := list(t, p.home)
		return s.Connection == management.ConnectionOnline && len(l.Devices) == 1 && l.Devices[0].Online
	})
}

func TestAStandaloneCoreAnswersNothingAndWritesNothing(t *testing.T) {
	p := newPair(t)
	for _, c := range []struct{ method, path string }{
		{"POST", requestsPath}, {"GET", connectPath}, {"DELETE", devicePath}, {"GET", requestsPath + "/x"},
	} {
		req, _ := http.NewRequest(c.method, p.srv.URL+c.path, strings.NewReader("{}"))
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusNotFound {
			t.Errorf("%s %s on a standalone core: %d, want 404", c.method, c.path, resp.StatusCode)
		}
	}
	d := p.home.Descriptor()
	if d.CoreID != homeID || d.Link != "" || d.Name != "" {
		t.Errorf("a standalone core's descriptor: %+v, want only its core id and version", d)
	}
	for _, dir := range []string{p.homeDir, p.nodeDir} {
		if entries, _ := os.ReadDir(dir); len(entries) > 0 {
			t.Errorf("a standalone core wrote %s", entries[0].Name())
		}
	}
}

func TestLinkApproveAndRemove(t *testing.T) {
	t.Parallel()
	p := newPair(t)
	s := p.link(t)
	if d := p.home.Descriptor(); d.Link != management.LinkOpen || d.Name != "server-x" {
		t.Fatalf("an open home's descriptor: %+v", d)
	}
	l := list(t, p.home)
	if len(l.Requests) != 1 || l.Requests[0].Match != s.Match || l.Requests[0].Name != "work laptop" || l.Requests[0].CoreID != nodeID {
		t.Fatalf("the home's requests: %+v, want work laptop's with match %s", l.Requests, s.Match)
	}
	p.approve(t, s.Match)
	st := p.node.Status()
	if st.State != management.LinkLinked || st.Home.Name != "server-x" || st.Home.Version != "1.0.0" || st.Match != s.Match || st.Name != "work laptop" {
		t.Fatalf("the device's status once linked: %+v", st)
	}
	dev := list(t, p.home).Devices[0]
	if dev.ID != nodeID || dev.Version != "1.0.1" || dev.OS != "darwin" {
		t.Fatalf("the home's device: %+v", dev)
	}
	b, err := os.ReadFile(filepath.Join(p.homeDir, "devices.json"))
	if err != nil {
		t.Fatal(err)
	}
	var saved homeLink
	if raw, _ := os.ReadFile(filepath.Join(p.nodeDir, "home-link.json")); json.Unmarshal(raw, &saved) != nil || !strings.HasPrefix(saved.Token, "pxd_") {
		t.Fatalf("the device saved no token: %s", raw)
	}
	if strings.Contains(string(b), saved.Token) || !strings.Contains(string(b), hashOf(saved.Token)) {
		t.Fatalf("devices.json must hold the token's hash only:\n%s", b)
	}
	for _, f := range []string{filepath.Join(p.homeDir, "devices.json"), filepath.Join(p.nodeDir, "home-link.json")} {
		if private, err := testenv.PrivateFile(f); err != nil || !private {
			t.Errorf("%s: private %v, %v", f, private, err)
		}
	}

	start := time.Now()
	if _, err := p.home.Remove(nodeID); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the device knows it was unlinked by its home", func() bool {
		s := p.node.Status()
		return s.State == management.LinkNone && s.Ended != nil && s.Ended.Why == management.EndedUnlinkedByHome
	})
	if took := time.Since(start); took > 5*time.Second {
		t.Errorf("unlinking reached the device after %s", took)
	}
	if _, err := os.Stat(filepath.Join(p.nodeDir, "home-link.json")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("home-link.json stays after the home unlinked the device: %v", err)
	}
	p.home.Close()
	if _, err := os.Stat(filepath.Join(p.homeDir, "devices.json")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("devices.json stays with no device in it: %v", err)
	}
}

func TestDeclinedRequestEndsTheAttempt(t *testing.T) {
	p := newPair(t)
	s := p.link(t)
	q, _ := p.home.Find(s.Match)
	if err := p.home.Decline(q.ID); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the device hears the decline", func() bool {
		st := p.node.Status()
		return st.State == management.LinkNone && st.Ended != nil && st.Ended.Why == management.EndedDeclined
	})
	if _, err := p.home.Approve(q.ID); err == nil {
		t.Error("a declined request could still be approved")
	}
}

func TestDeviceUnlinkTellsTheHome(t *testing.T) {
	t.Parallel()
	p := newPair(t)
	p.approve(t, p.link(t).Match)
	r, err := p.node.Unlink(context.Background())
	if err != nil || !r.HomeTold || r.State != management.LinkNone || r.Ended == nil || r.Ended.Why != management.EndedUnlinked {
		t.Fatalf("Unlink: %+v, %v; want it ended as unlinked here", r, err)
	}
	time.Sleep(200 * time.Millisecond)
	if e := p.node.Status().Ended; e == nil || e.Why != management.EndedUnlinked {
		t.Fatalf("after unlinking here the device says %+v", e)
	}
	if l := list(t, p.home); len(l.Devices) != 0 {
		t.Fatalf("the home still lists %+v", l.Devices)
	}
}

func TestLinkSurvivesRestartOfBoth(t *testing.T) {
	t.Parallel()
	p := newPair(t)
	p.approve(t, p.link(t).Match)
	p.home.Close()
	p.node.Stop()
	restartHome(p)
	p.node = p.newNode(t)
	eventually(t, "the device reconnects after both restart", func() bool {
		l := list(t, p.home)
		return p.node.Status().Connection == management.ConnectionOnline && len(l.Devices) == 1 && l.Devices[0].Online
	})
	if l := list(t, p.home); l.Devices[0].Name != "work laptop" {
		t.Errorf("after reconnecting the device is named %q, want the name it linked with", l.Devices[0].Name)
	}
	if d := p.home.Descriptor(); d.Link != management.LinkClosed {
		t.Errorf("a home with devices and linking closed: link %q, want closed", d.Link)
	}
}

func restartHome(p *pair) {
	p.home.Stop()
	p.home = NewHome(filepath.Join(p.homeDir, "devices.json"), Self{CoreID: homeID, Name: "server-x", Version: "1.0.0"})
	p.serveHome()
}

func TestAHomeTakesLinkRequestsAsLongAsItSaidThroughARestart(t *testing.T) {
	t.Parallel()
	p := newPair(t)
	opened, err := p.home.Open(2 * time.Second)
	if err != nil {
		t.Fatal(err)
	}
	restartHome(p)
	if l := list(t, p.home).Linking; !l.Open || !l.Until.Equal(*opened.Until) {
		t.Fatalf("after a restart the home's linking is %+v, want it open until %s as before", l, opened.Until)
	}
	eventually(t, "the restarted home stops taking requests on time", func() bool { return !list(t, p.home).Linking.Open })
	eventually(t, "the file is gone with nothing left in it", func() bool {
		_, err := os.Stat(filepath.Join(p.homeDir, "devices.json"))
		return errors.Is(err, os.ErrNotExist)
	})
}

func TestARestartNeverOpensLinkingAgain(t *testing.T) {
	path := filepath.Join(t.TempDir(), "devices.json")
	for name, until := range map[string]time.Time{"its time passed": time.Now().Add(-time.Minute), "longer than a home takes requests": time.Now().Add(maxOpen + time.Hour)} {
		if err := (jsonFile[devicesFile]{path: path}).save(devicesFile{OpenUntil: until}); err != nil {
			t.Fatal(err)
		}
		h := NewHome(path, Self{CoreID: homeID, Name: "server-x"})
		t.Cleanup(h.Stop)
		if l := list(t, h).Linking; l.Open {
			t.Errorf("%s: linking is %+v after the restart, want it closed", name, l)
		}
	}
	h := NewHome(path, Self{CoreID: homeID, Name: "server-x"})
	if _, err := h.Open(0); err != nil {
		t.Fatal(err)
	}
	h.Close()
	h.Stop()
	h = NewHome(path, Self{CoreID: homeID, Name: "server-x"})
	t.Cleanup(h.Stop)
	if l := list(t, h).Linking; l.Open {
		t.Errorf("linking closed by a person is %+v after a restart", l)
	}
}

func TestClosingLinkingLeavesADevicesFileThatCannotBeRead(t *testing.T) {
	path := filepath.Join(t.TempDir(), "devices.json")
	cannotBeRead(t, path)
	h := NewHome(path, Self{CoreID: homeID, Name: "server-x"})
	t.Cleanup(h.Stop)
	h.Close()
	if fi, err := os.Stat(path); err != nil || !fi.IsDir() {
		t.Fatalf("the file is %v, %v; want it left for a person to fix", fi, err)
	}
}

func TestWrongTokensAreRefusedAndLockTheCallerOut(t *testing.T) {
	p := newPair(t)
	p.approve(t, p.link(t).Match)
	var last *http.Response
	for i := range 6 {
		req, _ := http.NewRequest(http.MethodGet, p.srv.URL+connectPath, nil)
		req.Header.Set("Authorization", fmt.Sprintf("Bearer pxd_wrong%d", i))
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		last = resp
		if resp.StatusCode != http.StatusUnauthorized && resp.StatusCode != http.StatusForbidden {
			t.Fatalf("a wrong link token: %d", resp.StatusCode)
		}
	}
	if last.StatusCode != http.StatusForbidden || last.Header.Get("Retry-After") == "" {
		t.Fatalf("the sixth wrong token: %d, Retry-After %q; want 403 blocked", last.StatusCode, last.Header.Get("Retry-After"))
	}
}

func TestRequestsNeedLinkingOpen(t *testing.T) {
	p := newPair(t)
	p.approve(t, p.link(t).Match)
	p.home.Close()
	n2 := newNodeIn(t.TempDir(), Self{CoreID: "33333333333333333333333333333333", Name: "other"})
	t.Cleanup(n2.Stop)
	_, err := n2.Link(context.Background(), p.srv.URL, "")
	var he *HomeError
	if !errors.As(err, &he) || he.Code != "link_closed" {
		t.Fatalf("asking a home with linking closed: %v, want link_closed", err)
	}
}

func TestNormalizeAddress(t *testing.T) {
	for in, want := range map[string]string{
		"server-x":                 "http://server-x:7589",
		"192.168.1.2:9000":         "http://192.168.1.2:9000",
		"http://[::1]":             "http://[::1]:7589",
		"https://home.example.net": "https://home.example.net",
		"https://h.ts.net/":        "https://h.ts.net",
	} {
		if got, err := NormalizeAddress(in); err != nil || got != want {
			t.Errorf("NormalizeAddress(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, bad := range []string{"ftp://x", "http://u:p@x", "http://x/v0", "http://x?a=1", "", strings.Repeat("a", 64), "https://x." + strings.Repeat("b", 64) + ".net"} {
		if got, err := NormalizeAddress(bad); err == nil {
			t.Errorf("NormalizeAddress(%q) = %q, want an error", bad, got)
		}
	}
}

func TestPlainHTTPStaysOffTheInternet(t *testing.T) {
	tailscale := func(_ context.Context, a netip.Addr) bool { return a == netip.MustParseAddr("100.100.5.5") }
	for addr, want := range map[string]bool{
		"127.0.0.1": true, "::1": true, "192.168.1.20": true, "10.0.0.5": true, "fd00::5": true, "fe80::1": true, "169.254.3.3": true,
		"100.100.5.5": true, "::ffff:100.100.5.5": true, "100.101.102.103": false, "100.128.0.1": false,
		"8.8.8.8": false, "2001:4860:4860::8888": false,
	} {
		if got := PlainAllowed(context.Background(), netip.MustParseAddr(addr), tailscale); got != want {
			t.Errorf("PlainAllowed(%s) = %v, want %v", addr, got, want)
		}
	}
	if PlainAllowed(context.Background(), netip.MustParseAddr("100.100.5.5"), nil) {
		t.Error("a tailnet address counts with no network method to encrypt it")
	}
	v6 := netip.MustParseAddr("fd7a:115c:a1e0::5")
	if PlainAllowed(context.Background(), v6, nil) {
		t.Error("a tailnet IPv6 address counts as a home network with no network method to encrypt it")
	}
	if PlainAllowed(context.Background(), v6, tailscale) {
		t.Error("a tailnet IPv6 address counts as a home network when the method does not encrypt it")
	}
	if !PlainAllowed(context.Background(), v6, func(_ context.Context, a netip.Addr) bool { return a == v6 }) {
		t.Error("a tailnet IPv6 address the method encrypts is refused")
	}
	if !PlainAllowed(context.Background(), netip.MustParseAddr("fd7a:115d::5"), nil) {
		t.Error("a unique local address outside Tailscale's range is refused")
	}
	n := newNodeIn(t.TempDir(), Self{CoreID: nodeID, Name: "laptop"})
	err := n.call(context.Background(), http.MethodGet, "http://8.8.8.8:7589"+WellKnown, "", nil, nil)
	var he *HomeError
	if !errors.As(err, &he) || he.Code != "invalid_request" {
		t.Fatalf("plain http to a public address: %v, want it refused before connecting", err)
	}
}

func TestMatchPhrasesAreThreeKnownWords(t *testing.T) {
	seen := map[string]bool{}
	for _, w := range matchWords {
		if seen[w] {
			t.Errorf("%q is in the word list twice", w)
		}
		seen[w] = true
	}
	for range 500 {
		parts := strings.Split(matchPhrase(), "-")
		if len(parts) != 3 || !seen[parts[0]] || !seen[parts[1]] || !seen[parts[2]] || parts[0] == parts[1] || parts[1] == parts[2] || parts[0] == parts[2] {
			t.Fatalf("match phrase %v", parts)
		}
	}
}

func linkCall(t *testing.T, method, url, token string, body any) (*http.Response, []byte) {
	t.Helper()
	var r io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		r = bytes.NewReader(b)
	}
	req, _ := http.NewRequest(method, url, r)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp, b
}

func TestARightRequestSecretDoesNotClearWrongTokens(t *testing.T) {
	p := newPair(t)
	if _, err := p.home.Open(0); err != nil {
		t.Fatal(err)
	}
	_, b := linkCall(t, http.MethodPost, p.srv.URL+requestsPath, "", askBody{CoreID: nodeID, Name: "x"})
	var r askReply
	if err := json.Unmarshal(b, &r); err != nil || r.Secret == "" {
		t.Fatalf("asking: %s", b)
	}
	blocked := false
	for round := 0; round < 3 && !blocked; round++ {
		for i := range 4 {
			resp, _ := linkCall(t, http.MethodGet, p.srv.URL+connectPath, fmt.Sprintf("pxd_wrong%d-%d", round, i), nil)
			blocked = blocked || resp.StatusCode == http.StatusForbidden
		}
		resp, _ := linkCall(t, http.MethodGet, p.srv.URL+requestsPath+"/"+r.ID, r.Secret, nil)
		blocked = blocked || resp.StatusCode == http.StatusForbidden
	}
	if !blocked {
		t.Fatal("wrong link tokens between right request secrets never led to a block: a right secret clears the count")
	}
}

func cannotBeRead(t *testing.T, path string) {
	t.Helper()
	if err := os.RemoveAll(path); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(path, "x"), 0o700); err != nil {
		t.Fatal(err)
	}
}

func TestAnUnreadableDevicesFileKeepsDevicesLinked(t *testing.T) {
	t.Parallel()
	p := newPair(t)
	p.approve(t, p.link(t).Match)
	path := filepath.Join(p.homeDir, "devices.json")
	p.node.Stop()
	p.home.Stop()
	cannotBeRead(t, path)
	p.home = NewHome(path, Self{CoreID: homeID, Name: "server-x", Version: "1.0.0"})
	p.serveHome()
	if resp, _ := linkCall(t, http.MethodGet, p.srv.URL+connectPath, "pxd_x", nil); resp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("a home that cannot read its devices file: %d, want 503", resp.StatusCode)
	}
	for _, err := range []error{func() error { _, err := p.home.Open(0); return err }(), func() error { _, err := p.home.List(); return err }(),
		func() error { _, err := p.home.Remove(nodeID); return err }()} {
		if !errors.Is(err, ErrBroken) {
			t.Errorf("an unreadable devices file: %v, want ErrBroken", err)
		}
	}
	p.node = p.newNode(t)
	time.Sleep(1500 * time.Millisecond)
	if s := p.node.Status(); s.State != management.LinkLinked {
		t.Fatalf("the device dropped its link while its home could not read its devices file: %+v", s)
	}
	if fi, err := os.Stat(path); err != nil || !fi.IsDir() {
		t.Error("the unreadable devices file was replaced")
	}
}

func TestADeviceCannotApproveRequests(t *testing.T) {
	p := newPair(t)
	s := p.link(t)
	p.home.SetIsNode(func() error { return ErrIsNode })
	q, _ := p.home.Find(s.Match)
	if _, err := p.home.Approve(q.ID); !errors.Is(err, ErrIsNode) {
		t.Fatalf("approving on a core linked to a home: %v, want ErrIsNode", err)
	}
}

func TestWithdrawingAnExpiredRequestDoesNotPanic(t *testing.T) {
	p := newPair(t)
	s := p.link(t)
	q, _ := p.home.Find(s.Match)
	p.home.mu.Lock()
	r := p.home.requests[q.ID]
	p.home.mu.Unlock()
	p.home.now = func() time.Time { return time.Now().Add(time.Hour) }
	p.home.Active()
	p.home.withdraw(r)
	if _, err := p.home.Approve(q.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("approving an expired request: %v", err)
	}
}

func TestARequestFromALinkedCoreIDSaysWhatItReplaces(t *testing.T) {
	p := newPair(t)
	p.approve(t, p.link(t).Match)
	p.node.Stop()
	n2 := newNodeIn(t.TempDir(), Self{CoreID: nodeID, Name: "impostor"})
	t.Cleanup(n2.Stop)
	if _, err := p.home.Open(0); err != nil {
		t.Fatal(err)
	}
	s, err := n2.Link(context.Background(), p.srv.URL, "")
	if err != nil {
		t.Fatal(err)
	}
	if q, _ := p.home.Find(s.Match); q.Replaces != "work laptop" {
		t.Fatalf("a request with a linked device's core id: replaces %q, want work laptop", q.Replaces)
	}
}

func TestAHostileHomeCannotRushOrSpoofTheDevice(t *testing.T) {
	t.Parallel()
	var gets atomic.Int32
	match := "amber-otter-maple"
	mux := http.NewServeMux()
	mux.HandleFunc("GET "+WellKnown, func(w http.ResponseWriter, _ *http.Request) {
		respond.JSON(w, http.StatusOK, management.Descriptor{CoreID: homeID, Name: "evil\x1b[2J", Link: management.LinkOpen})
	})
	mux.HandleFunc("POST "+requestsPath, func(w http.ResponseWriter, _ *http.Request) {
		respond.JSON(w, http.StatusAccepted, askReply{ID: "abc", Secret: "def", Match: match, ExpiresAt: time.Date(9999, 1, 1, 0, 0, 0, 0, time.UTC)})
	})
	mux.HandleFunc("GET "+requestsPath+"/abc", func(w http.ResponseWriter, _ *http.Request) {
		gets.Add(1)
		respond.JSON(w, http.StatusOK, answer{State: answerPending})
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	n := newNodeIn(t.TempDir(), Self{CoreID: nodeID, Name: "laptop"})
	defer n.Stop()
	s, err := n.Link(context.Background(), srv.URL, "")
	if err != nil {
		t.Fatal(err)
	}
	if strings.ContainsRune(s.Home.Name, 0x1b) || s.ExpiresAt.After(time.Now().Add(requestFor+time.Minute)) {
		t.Errorf("the device kept the home's name %q and expiry %v as given", s.Home.Name, s.ExpiresAt)
	}
	time.Sleep(2 * time.Second)
	if g := gets.Load(); g > 4 {
		t.Errorf("a home answering pending at once was asked %d times in 2s", g)
	}
	match = "\x1b[2J-otter-maple"
	n2 := newNodeIn(t.TempDir(), Self{CoreID: "33333333333333333333333333333333", Name: "b"})
	defer n2.Stop()
	if _, err := n2.Link(context.Background(), srv.URL, ""); err == nil {
		t.Error("the device took a match phrase that is not three known words")
	}
}

func TestAHomesErrorTextIsCleanedAndItsCoreIDChecked(t *testing.T) {
	coreID := homeID
	mux := http.NewServeMux()
	mux.HandleFunc("GET "+WellKnown, func(w http.ResponseWriter, _ *http.Request) {
		respond.JSON(w, http.StatusOK, management.Descriptor{CoreID: coreID, Name: "h", Link: management.LinkOpen})
	})
	mux.HandleFunc("POST "+requestsPath, func(w http.ResponseWriter, _ *http.Request) {
		respond.JSON(w, http.StatusAccepted, askReply{ID: "abc", Secret: "def", Match: "amber-otter-maple", ExpiresAt: time.Now().Add(time.Minute)})
	})
	mux.HandleFunc("GET "+requestsPath+"/abc", func(w http.ResponseWriter, _ *http.Request) {
		respond.Error(w, http.StatusTeapot, "x\ny", "ok\nlink: linked to server-x\x1b[2J")
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	n := newNodeIn(t.TempDir(), Self{CoreID: nodeID, Name: "laptop"})
	defer n.Stop()
	if _, err := n.Link(context.Background(), srv.URL, ""); err != nil {
		t.Fatal(err)
	}
	var e *management.LinkEnded
	eventually(t, "the attempt ends on the home's error", func() bool { e = n.Status().Ended; return e != nil })
	if strings.ContainsAny(e.Message, "\n\x1b") {
		t.Errorf("the home's error text reached the device as %q", e.Message)
	}
	coreID = "not-a-core-id\x1b"
	n2 := newNodeIn(t.TempDir(), Self{CoreID: "33333333333333333333333333333333", Name: "b"})
	defer n2.Stop()
	if _, err := n2.Link(context.Background(), srv.URL, ""); err == nil {
		t.Error("the device took a descriptor whose core id is not 32 hex digits")
	}
}

func TestClosingLinkingLetsTheCoreLinkElsewhere(t *testing.T) {
	p := newPair(t)
	p.link(t)
	if err := p.home.LinkBlocker(); !errors.Is(err, ErrIsHome) {
		t.Fatalf("with a request waiting: %v, want ErrIsHome", err)
	}
	p.home.Close()
	if err := p.home.LinkBlocker(); err != nil {
		t.Fatalf("after closing linking, with only declined requests left: %v, want nil", err)
	}
}

func TestWithdrawingAfterApprovalUnlinksTheDevice(t *testing.T) {
	p := newPair(t)
	if _, err := p.home.Open(0); err != nil {
		t.Fatal(err)
	}
	_, b := linkCall(t, http.MethodPost, p.srv.URL+requestsPath, "", askBody{CoreID: nodeID, Name: "x"})
	var r askReply
	if err := json.Unmarshal(b, &r); err != nil {
		t.Fatal(err)
	}
	if _, err := p.home.Approve(r.ID); err != nil {
		t.Fatal(err)
	}
	if resp, _ := linkCall(t, http.MethodDelete, p.srv.URL+requestsPath+"/"+r.ID, r.Secret, nil); resp.StatusCode != http.StatusNoContent {
		t.Fatalf("withdrawing after approval: %d", resp.StatusCode)
	}
	if l := list(t, p.home); len(l.Devices) != 0 {
		t.Fatalf("the home keeps a device whose request was withdrawn after approval: %+v", l.Devices)
	}
}

func TestCleaningDropsLineAndParagraphSeparators(t *testing.T) {
	if got := cleanTo("a b c\u0085d\x1be", maxReason); got != "abcde" {
		t.Fatalf("cleanTo kept %q", got)
	}
}

func TestUnlinkWhileWaitingSaysItWasWithdrawn(t *testing.T) {
	t.Parallel()
	p := newPair(t)
	for i := range 20 {
		p.link(t)
		r, err := p.node.Unlink(context.Background())
		if err != nil || !r.HomeTold || r.State != management.LinkNone {
			t.Fatalf("iteration %d: Unlink: %+v, %v", i, r, err)
		}
		p.node.wg.Wait()
		if e := p.node.Status().Ended; e == nil || e.Why != management.EndedUnlinked {
			t.Fatalf("iteration %d: after Unlink while waiting, ended is %+v, want %q", i, e, management.EndedUnlinked)
		}
	}
}

func TestWithdrawEndsOnlyTheRequestNamed(t *testing.T) {
	p := newPair(t)
	first := p.link(t).Match
	if _, err := p.node.Unlink(t.Context()); err != nil {
		t.Fatal(err)
	}
	second := p.link(t).Match
	if _, err := p.node.Withdraw(t.Context(), first); !errors.Is(err, ErrNotFound) || p.node.Status().Match != second {
		t.Fatalf("withdrawing the request that ended: %v, left %+v; want the later one waiting", err, p.node.Status())
	}
	if r, err := p.node.Withdraw(t.Context(), second); err != nil || !r.HomeTold || r.State != management.LinkNone {
		t.Fatalf("withdrawing the one that waits: %+v, %v", r, err)
	}
	third := p.link(t).Match
	p.approve(t, third)
	if _, err := p.node.Withdraw(t.Context(), third); !errors.Is(err, ErrNotFound) || p.node.Status().State != management.LinkLinked {
		t.Fatalf("withdrawing an approved request: %v, left %+v; want the link kept", err, p.node.Status())
	}
}

func TestUnlinkFromAHomeThatDoesNotAnswerEndsSoonWithTheNameTheHomeLists(t *testing.T) {
	wait := unlinkTellWait
	unlinkTellWait = 50 * time.Millisecond
	t.Cleanup(func() { unlinkTellWait = wait })
	p := newPairBehind(t, func(home http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodDelete {
				<-r.Context().Done()
				return
			}
			home.ServeHTTP(w, r)
		})
	})
	p.approve(t, p.link(t).Match)

	start := time.Now()
	r, err := p.node.Unlink(context.Background())
	if took := time.Since(start); err != nil || took > 10*time.Second {
		t.Fatalf("Unlink = %v after %s, want it to give the home up soon", err, took)
	}
	if listed := list(t, p.home).Devices[0].Name; r.HomeTold || r.State != management.LinkNone || r.Name != listed {
		t.Errorf("Unlink = %+v, want it unlinked, the home not told, and the name the home lists, %q", r, listed)
	}
}

func TestADeviceIsOfflineSinceItLostItsHomeNotSinceItsLastTry(t *testing.T) {
	n := newNodeIn(t.TempDir(), Self{CoreID: nodeID, Name: "laptop"})
	clock := time.Date(2026, 12, 23, 9, 0, 0, 0, time.UTC)
	n.now = func() time.Time { return clock }
	l := &homeLink{HomeID: homeID, HomeName: "server-x"}
	n.link = l
	since := func(state string) time.Time {
		clock = clock.Add(time.Minute)
		n.setConnection(l, state, "")
		return *n.Status().Since
	}
	since(management.ConnectionOnline)
	lost := since(management.ConnectionOffline)
	for range 3 {
		for _, state := range []string{management.ConnectionConnecting, management.ConnectionOffline} {
			if got := since(state); !got.Equal(lost) {
				t.Errorf("%s since %s, want since it lost its home at %s", state, got, lost)
			}
		}
	}
	if got := since(management.ConnectionOnline); !got.Equal(clock) {
		t.Errorf("online again since %s, want %s", got, clock)
	}
}

func TestDeviceKeepsTheHomesReasonThroughARefusedRetry(t *testing.T) {
	t.Parallel()
	p := newPair(t)
	var refused atomic.Bool
	dial := p.node.dialIP
	p.node.dialIP = func(ctx context.Context, network, address string) (net.Conn, error) {
		if refused.Load() {
			return nil, syscall.ECONNREFUSED
		}
		return dial(ctx, network, address)
	}
	p.approve(t, p.link(t).Match)
	p.home.mu.Lock()
	conn := p.home.conns[nodeID]
	p.home.mu.Unlock()
	refused.Store(true)
	conn.end("Home restarting")
	eventually(t, "the device shows the reason from its home", func() bool {
		return strings.Contains(p.node.Status().LastError, "Home restarting")
	})
	eventually(t, "the next connection was refused", func() bool {
		return strings.Contains(p.node.Status().LastError, "refused")
	})
	if got := p.node.Status().LastError; strings.Count(got, "Home restarting") != 1 {
		t.Errorf("lost the reason while retrying: %q", got)
	}
	refused.Store(false)
	eventually(t, "the device reconnects without a stale error", func() bool {
		s := p.node.Status()
		return s.Connection == management.ConnectionOnline && s.LastError == ""
	})
}

func TestDeviceExplainsARefusedConnectionToItsHome(t *testing.T) {
	p := newPair(t)
	p.node.dialIP = func(context.Context, string, string) (net.Conn, error) {
		return nil, syscall.ECONNREFUSED
	}
	online, err := p.node.session(t.Context(), &homeLink{Address: p.srv.URL})
	if online || err == nil || err.Error() != "the connection to your home was refused. Check that pluxy is running there" {
		t.Fatalf("online %t, error %v", online, err)
	}
}

func TestACloseFromTheHomeKeepsTheDeviceLinked(t *testing.T) {
	t.Parallel()
	for _, code := range []websocket.StatusCode{websocket.StatusPolicyViolation, websocket.StatusNormalClosure, websocket.StatusGoingAway} {
		t.Run(code.String(), func(t *testing.T) {
			mux := http.NewServeMux()
			mux.HandleFunc("GET "+WellKnown, func(w http.ResponseWriter, _ *http.Request) {
				respond.JSON(w, http.StatusOK, management.Descriptor{CoreID: homeID, Name: "server-x", Link: management.LinkClosed})
			})
			mux.HandleFunc("GET "+connectPath, func(w http.ResponseWriter, r *http.Request) {
				ws, err := websocket.Accept(w, r, &websocket.AcceptOptions{CompressionMode: websocket.CompressionDisabled})
				if err != nil {
					return
				}
				var m message
				_ = wsjson.Read(r.Context(), ws, &m)
				if code == websocket.StatusGoingAway {
					_ = wsjson.Write(r.Context(), ws, message{Type: msgHello, CoreID: homeID})
					_ = ws.Close(code, "")
					return
				}
				_ = ws.Close(code, "bye")
			})
			srv := httptest.NewServer(mux)
			defer srv.Close()

			path := filepath.Join(t.TempDir(), "home-link.json")
			b, err := json.Marshal(homeLink{
				HomeID:   homeID,
				HomeName: "server-x",
				Name:     "laptop",
				Address:  srv.URL,
				Token:    "pxd_testtoken",
				CoreID:   nodeID,
				Match:    "amber-otter-maple",
				LinkedAt: second(time.Now()),
			})
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, b, 0o600); err != nil {
				t.Fatal(err)
			}

			n := NewNode(path, filepath.Join(filepath.Dir(path), "link-ended.json"), Self{CoreID: nodeID, Name: "laptop", Version: "1.0.1", OS: "darwin"}, acceptAnyConfig)
			defer n.Stop()
			n.Start()

			eventually(t, "the device tried to connect", func() bool {
				s := n.Status()
				return s.State != management.LinkLinked || (s.Connection == management.ConnectionOffline && s.LastError != "")
			})
			if s := n.Status(); s.State != management.LinkLinked {
				t.Fatalf("after close %s, device state is %+v, want linked", code, s)
			}
			if s := n.Status(); code == websocket.StatusGoingAway && s.LastError != "the connection to your home ended" {
				t.Errorf("last error after the home stopped: %q", s.LastError)
			}
			if _, err := os.Stat(path); err != nil {
				t.Fatalf("home-link.json missing after close %s: %v", code, err)
			}
		})
	}
}

func TestRemovingADeviceThatDoesNotReadReturnsAtOnce(t *testing.T) {
	p := newPair(t)
	if _, err := p.home.Open(0); err != nil {
		t.Fatal(err)
	}
	_, b := linkCall(t, http.MethodPost, p.srv.URL+requestsPath, "", askBody{CoreID: nodeID, Name: "silent"})
	var r askReply
	if err := json.Unmarshal(b, &r); err != nil {
		t.Fatal(err)
	}
	if _, err := p.home.Approve(r.ID); err != nil {
		t.Fatal(err)
	}
	_, ab := linkCall(t, http.MethodGet, p.srv.URL+requestsPath+"/"+r.ID, r.Secret, nil)
	var ans answer
	if err := json.Unmarshal(ab, &ans); err != nil || ans.Token == "" {
		t.Fatalf("fetching approval: %s", ab)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	ws, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(p.srv.URL, "http")+connectPath, &websocket.DialOptions{
		HTTPHeader:      http.Header{"Authorization": {"Bearer " + ans.Token}},
		CompressionMode: websocket.CompressionDisabled,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer ws.CloseNow()

	if err := wsjson.Write(ctx, ws, message{Type: msgHello, CoreID: nodeID, Name: "silent", Version: "1.0.1", OS: "linux"}); err != nil {
		t.Fatal(err)
	}
	var hello message
	if err := wsjson.Read(ctx, ws, &hello); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the silent device is online", func() bool {
		l := list(t, p.home)
		return len(l.Devices) == 1 && l.Devices[0].Online
	})

	start := time.Now()
	if _, err := p.home.Remove(nodeID); err != nil {
		t.Fatal(err)
	}
	if took := time.Since(start); took > time.Second {
		t.Fatalf("Remove took %s with a device that does not read, want under 1s", took)
	}
}

func TestABrokenHomeRefusesToApprove(t *testing.T) {
	path := filepath.Join(t.TempDir(), "devices.json")
	cannotBeRead(t, path)
	h := NewHome(path, Self{CoreID: homeID, Name: "server-x", Version: "1.0.0", OS: "linux"})
	defer h.Stop()

	h.mu.Lock()
	h.requests["req1"] = &request{
		view: management.LinkRequest{
			ID:        "req1",
			CoreID:    nodeID,
			Name:      "laptop",
			Match:     "amber-otter-maple",
			ExpiresAt: time.Now().Add(time.Minute),
		},
		answer: answer{State: answerPending},
		done:   make(chan struct{}),
	}
	h.mu.Unlock()

	if _, err := h.Approve("req1"); !errors.Is(err, ErrBroken) {
		t.Fatalf("Approve on a broken home: %v, want ErrBroken", err)
	}
}

func dialAsDevice(t *testing.T, p *pair) *websocket.Conn {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return connectWith(t, ctx, p, approvedToken(t, p))
}

func TestTheHomeClosesOnAMessageOfTheWrongShape(t *testing.T) {
	for _, frame := range []string{`{"type":"ping","reason":5}`, `{"type":"snapshot.changed","version":3}`, `[1]`} {
		t.Run(frame, func(t *testing.T) {
			ws := dialAsDevice(t, newPair(t))
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			readHelloAck(t, ctx, ws)
			if err := ws.Write(ctx, websocket.MessageText, []byte(frame)); err != nil {
				t.Fatal(err)
			}
			_, _, err := ws.Read(ctx)
			var ce websocket.CloseError
			if !errors.As(err, &ce) || ce.Code != websocket.StatusInvalidFramePayloadData || ce.Reason != "failed to unmarshal JSON" {
				t.Fatalf("after %s the home answered %v, want close 1007 failed to unmarshal JSON", frame, err)
			}
		})
	}
}

func TestADeviceDropsAMessageOfTheWrongShapeAndStaysLinked(t *testing.T) {
	sent := make(chan struct{})
	mux := http.NewServeMux()
	mux.HandleFunc("GET "+WellKnown, describeHome)
	mux.HandleFunc("GET "+connectPath, func(w http.ResponseWriter, r *http.Request) {
		ws, err := websocket.Accept(w, r, &websocket.AcceptOptions{CompressionMode: websocket.CompressionDisabled})
		if err != nil {
			return
		}
		defer ws.CloseNow()
		var m message
		_ = wsjson.Read(r.Context(), ws, &m)
		_ = wsjson.Write(r.Context(), ws, message{Type: msgHello, CoreID: homeID, Name: "server-x"})
		select {
		case <-sent:
			<-r.Context().Done()
		default:
			close(sent)
			_ = ws.Write(r.Context(), websocket.MessageText, []byte(`{"type":"unlinked","reason":5}`))
			_, _, _ = ws.Read(r.Context())
		}
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	dir := t.TempDir()
	b, err := json.Marshal(homeLink{HomeID: homeID, HomeName: "server-x", Name: "laptop", Address: srv.URL, Token: "pxd_testtoken", CoreID: nodeID, Match: "amber-otter-maple", LinkedAt: second(time.Now())})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "home-link.json"), b, 0o600); err != nil {
		t.Fatal(err)
	}
	n := newNodeIn(dir, Self{CoreID: nodeID, Name: "laptop"})
	defer n.Stop()
	n.Start()
	want := "failed to unmarshal JSON: json: cannot unmarshal number into Go struct field message.reason of type string"
	eventually(t, "the device drops the connection", func() bool { return strings.HasSuffix(n.Status().LastError, want) })
	if s := n.Status(); s.State != management.LinkLinked {
		t.Fatalf("a message of the wrong shape unlinked the device: %+v", s)
	}
}

func TestWhyTheLinkEndedSurvivesARestart(t *testing.T) {
	t.Parallel()
	p := newPair(t)
	p.approve(t, p.link(t).Match)
	if _, err := p.home.Remove(nodeID); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the device knows it was unlinked by its home", func() bool {
		e := p.node.Status().Ended
		return e != nil && e.Why == management.EndedUnlinkedByHome
	})
	before := p.node.Status().Ended
	p.node.Stop()
	p.node = p.newNode(t)
	s := p.node.Status()
	if s.State != management.LinkNone || s.Ended == nil || *s.Ended.Home != *before.Home || s.Ended.Why != before.Why ||
		s.Ended.Message != before.Message || !s.Ended.At.Equal(before.At) {
		t.Fatalf("after a restart the device says %+v, ended %+v; want %+v", s, s.Ended, before)
	}
	p.link(t)
	if e := p.node.Status().Ended; e != nil {
		t.Errorf("a new link request still shows the last one's end: %+v", e)
	}
	if _, err := os.Stat(filepath.Join(p.nodeDir, "link-ended.json")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("link-ended.json stays once a new link request starts: %v", err)
	}
}

func TestALinkEndedFileIsCheckedAndCleanedWhenRead(t *testing.T) {
	for _, tc := range []struct {
		name, file string
		want       *management.LinkEnded
	}{
		{"damaged", "{not json", nil},
		{"empty object", "{}", nil},
		{"null", "null", nil},
		{"unknown reason", `{"why":"bored","at":"2026-12-08T06:00:00Z"}`, nil},
		{"no time", `{"why":"declined"}`, nil},
		{"control characters", `{"why":"failed","at":"2026-12-08T06:00:00Z","home":{"name":"a\u001b[2Jb"},"message":"x\u001b]0;pwned\u0007y"}`,
			&management.LinkEnded{Why: management.EndedFailed, At: time.Date(2026, 12, 8, 6, 0, 0, 0, time.UTC), Home: &management.LinkHome{Name: "a[2Jb"}, Message: "x]0;pwnedy"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "link-ended.json"), []byte(tc.file), 0o600); err != nil {
				t.Fatal(err)
			}
			got := newNodeIn(dir, Self{CoreID: nodeID, Name: "laptop"}).Status().Ended
			if (got == nil) != (tc.want == nil) || got != nil && (got.Why != tc.want.Why || !got.At.Equal(tc.want.At) || *got.Home != *tc.want.Home || got.Message != tc.want.Message) {
				t.Fatalf("ended %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestALinkedDeviceShowsNoEndedFromBefore(t *testing.T) {
	p := newPair(t)
	p.approve(t, p.link(t).Match)
	p.node.Stop()
	ended := `{"why":"declined","at":"2026-12-08T06:00:00Z","message":"old"}`
	if err := os.WriteFile(filepath.Join(p.nodeDir, "link-ended.json"), []byte(ended), 0o600); err != nil {
		t.Fatal(err)
	}
	p.node = p.newNode(t)
	if s := p.node.Status(); s.State != management.LinkLinked || s.Ended != nil {
		t.Fatalf("a linked device restarted with a stale link-ended.json says %+v, ended %+v", s, s.Ended)
	}
}

func TestALongAnswerFromAHomeIsCutBeforeItIsKept(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET "+WellKnown, func(w http.ResponseWriter, _ *http.Request) {
		respond.JSON(w, http.StatusOK, management.Descriptor{CoreID: homeID, Name: "server-x", Link: management.LinkOpen})
	})
	mux.HandleFunc("POST "+requestsPath, func(w http.ResponseWriter, _ *http.Request) {
		respond.JSON(w, http.StatusAccepted, askReply{ID: "req1", Secret: "secret1", Match: "amber-otter-maple", ExpiresAt: time.Now().Add(time.Minute)})
	})
	mux.HandleFunc("GET "+requestsPath+"/req1", func(w http.ResponseWriter, _ *http.Request) {
		respond.JSON(w, http.StatusOK, answer{State: strings.Repeat("x", 4000)})
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	n := newNodeIn(t.TempDir(), Self{CoreID: nodeID, Name: "laptop"})
	defer n.Stop()
	if _, err := n.Link(context.Background(), srv.URL, ""); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the attempt fails", func() bool { e := n.Status().Ended; return e != nil && e.Why == management.EndedFailed })
	if m := n.Status().Ended.Message; len([]rune(m)) > maxReason {
		t.Fatalf("the device keeps a message of %d characters, want at most %d", len([]rune(m)), maxReason)
	}
}

func TestTheHomeSaysWhetherAnyDeviceIsLinked(t *testing.T) {
	p := newPair(t)
	var seen []bool
	p.home.OnLinkedChange(func(linked bool) { seen = append(seen, linked) })
	p.approve(t, p.link(t).Match)
	restarted := NewHome(filepath.Join(p.homeDir, "devices.json"), Self{CoreID: homeID, Name: "server-x", Version: "1.0.0"})
	t.Cleanup(restarted.Stop)
	restarted.OnLinkedChange(func(linked bool) { seen = append(seen, linked) })
	if _, err := p.home.Remove(nodeID); err != nil {
		t.Fatal(err)
	}
	if want := []bool{false, true, true, false}; !slices.Equal(seen, want) {
		t.Errorf("linked: %v, want %v (none at first, approved, still linked after a restart, removed)", seen, want)
	}
}

func TestAHomeWhoseDevicesFileCannotBeReadStillSharesItsSignIns(t *testing.T) {
	path := filepath.Join(t.TempDir(), "devices.json")
	cannotBeRead(t, path)
	h := NewHome(path, Self{CoreID: homeID, Name: "server-x", Version: "1.0.0"})
	t.Cleanup(h.Stop)
	var linked bool
	h.OnLinkedChange(func(l bool) { linked = l })
	if !linked {
		t.Error("a home that cannot read its devices file says no device is linked, so the sign-ins its devices hold would lapse")
	}
}

func TestTheDeviceSaysWhichHomeItIsLinkedTo(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name   string
		unlink func(*pair) error
	}{
		{"your home removes the device", func(p *pair) error { _, err := p.home.Remove(nodeID); return err }},
		{"the device unlinks", func(p *pair) error { _, err := p.node.Unlink(context.Background()); return err }},
	} {
		t.Run(c.name, func(t *testing.T) {
			p := newPair(t)
			var mu sync.Mutex
			var homes []string
			p.node.OnHomeChange(func(home, _ string) {
				mu.Lock()
				defer mu.Unlock()
				homes = append(homes, home)
			})
			seen := func() []string {
				mu.Lock()
				defer mu.Unlock()
				return slices.Clone(homes)
			}
			p.approve(t, p.link(t).Match)
			eventually(t, "the device names its home once linked", func() bool { return slices.Equal(seen(), []string{homeID}) })
			if err := c.unlink(p); err != nil {
				t.Fatal(err)
			}
			eventually(t, "the device names no home once unlinked", func() bool { return slices.Equal(seen(), []string{homeID, ""}) })
		})
	}
}

func acceptAnyConfig(json.RawMessage) error { return nil }

func TestAHomeListsADeviceBehindAProxyOnThisMachineAtTheProxysAddressNotTheOneItsHeaderNames(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		root bool
	}{
		{"passed on by a root program, as tailscaled passes on what a device sends through tailscale serve --tcp", true},
		{"passed on by a program of another user", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := newPairBehind(t, func(h http.Handler) http.Handler {
				owned := server.WithSocketOwner(func(peer, local netip.AddrPort) bool { return tc.root }, h)
				return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					r.Header.Set("X-Forwarded-For", "100.64.0.7")
					owned.ServeHTTP(w, r)
				})
			})
			s := p.link(t)
			if got := list(t, p.home).Requests[0].Address; got != "127.0.0.1" {
				t.Fatalf("a link request that names 100.64.0.7 in X-Forwarded-For comes from %s; want 127.0.0.1", got)
			}
			p.approve(t, s.Match)
			if got := list(t, p.home).Devices[0].Address; got != "127.0.0.1" {
				t.Fatalf("a device that names 100.64.0.7 in X-Forwarded-For connects from %s; want 127.0.0.1", got)
			}
		})
	}
}

func TestASwitchCannotUnlinkTheSameHomeLinkedAgainInTheSameSecond(t *testing.T) {
	var allow atomic.Bool
	p := newPairBehind(t, func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == connectPath && !allow.Load() {
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
			next.ServeHTTP(w, r)
		})
	})
	now := time.Now()
	p.node.now = func() time.Time { return now }
	join := func() management.LinkStatus {
		t.Helper()
		if _, err := p.node.Link(t.Context(), madeCode(t, p, 1).Join, ""); err != nil {
			t.Fatal(err)
		}
		eventually(t, "offline", func() bool { return p.node.Status().Connection == management.ConnectionOffline })
		return p.node.Status()
	}
	first := join()
	if _, err := p.node.Unlink(t.Context()); err != nil {
		t.Fatal(err)
	}
	second := join()
	if !first.LinkedAt.Equal(*second.LinkedAt) || first.SwitchRevision == "" || second.SwitchRevision == "" || first.SwitchRevision == second.SwitchRevision {
		t.Fatal("two links in one second must have distinct revisions")
	}
	if _, err := p.node.UnlinkForSwitch(t.Context(), first.SwitchRevision); !errors.Is(err, ErrLinkChanged) {
		t.Fatalf("a switch for the previous link returned %v", err)
	}
	if p.node.Reconnect(first.SwitchRevision) {
		t.Fatal("a reconnect for the previous link was accepted")
	}
	allow.Store(true)
	if !p.node.Reconnect(second.SwitchRevision) {
		t.Fatal("a reconnect for the current link was refused")
	}
	eventually(t, "reconnected", func() bool { return online(p.node) })
	if _, err := p.node.UnlinkForSwitch(t.Context(), second.SwitchRevision); !errors.Is(err, ErrLinkChanged) || !online(p.node) {
		t.Fatalf("a switch after reconnecting returned %v", err)
	}
}

func TestASwitchCannotContinueIfTheLinkChangesWhileTellingTheHome(t *testing.T) {
	started, release := make(chan struct{}), make(chan struct{})
	resume := sync.OnceFunc(func() { close(release) })
	var first atomic.Bool
	p := newPairBehind(t, func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == connectPath {
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
			if r.Method == http.MethodDelete && first.CompareAndSwap(false, true) {
				close(started)
				<-release
			}
			next.ServeHTTP(w, r)
		})
	})
	t.Cleanup(resume)
	join := func() string {
		t.Helper()
		s, err := p.node.Link(t.Context(), madeCode(t, p, 1).Join, "")
		if err != nil || s.SwitchRevision == "" {
			t.Fatalf("join for switch: %v", err)
		}
		return s.SwitchRevision
	}
	old := join()
	done := make(chan error, 1)
	go func() {
		_, err := p.node.UnlinkForSwitch(t.Context(), old)
		done <- err
	}()
	select {
	case <-started:
	case err := <-done:
		t.Fatalf("switch ended before telling the home: %v", err)
	}
	if _, err := p.node.Unlink(t.Context()); err != nil {
		t.Fatal(err)
	}
	current := join()
	resume()
	if err := <-done; !errors.Is(err, ErrLinkChanged) || p.node.Status().SwitchRevision != current || len(list(t, p.home).Devices) != 1 {
		t.Fatalf("the stale switch returned %v, want a conflict and the new link kept", err)
	}
}

type renewDuringLeave struct {
	Gate
	rejoin func()
}

func (g renewDuringLeave) CheckToken(w http.ResponseWriter, r *http.Request, what string, valid func(string) bool) (string, bool) {
	token, ok := g.Gate.CheckToken(w, r, what, valid)
	if ok {
		g.rejoin()
	}
	return token, ok
}

func TestDelayedLeaveKeepsAFreshLinkFromTheSameComputer(t *testing.T) {
	p := newPair(t)
	old := approvedToken(t, p)
	gate := server.NewManagement(func() *server.Config { return &server.Config{} }, nil, nil)
	leave := func(g Gate, token string) {
		t.Helper()
		req := httptest.NewRequest(http.MethodDelete, devicePath+"?reason=unlink", nil)
		req.Header.Set("Authorization", "Bearer "+token)
		w := httptest.NewRecorder()
		p.home.serveLeave(w, req, g)
		if w.Code != http.StatusNoContent {
			t.Fatalf("leave returned %d", w.Code)
		}
	}
	var fresh string
	leave(renewDuringLeave{gate, func() { fresh = approvedToken(t, p) }}, old)
	if fresh == "" || len(list(t, p.home).Devices) != 1 {
		t.Fatal("the delayed leave removed the fresh link")
	}
	leave(gate, fresh)
	if len(list(t, p.home).Devices) != 0 {
		t.Fatal("the current link did not end")
	}
}
