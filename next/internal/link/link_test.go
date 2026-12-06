package link

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/next/internal/server"
	"github.com/stdotwork/pluxy/next/management"
)

const (
	homeID = "11111111111111111111111111111111"
	nodeID = "22222222222222222222222222222222"
)

type pair struct {
	home    *Home
	node    *Node
	srv     *httptest.Server
	homeDir string
	nodeDir string
}

func newPair(t *testing.T) *pair {
	t.Helper()
	p := &pair{homeDir: t.TempDir(), nodeDir: t.TempDir()}
	p.home = NewHome(filepath.Join(p.homeDir, "devices.json"), Self{CoreID: homeID, Name: "server-x", Version: "1.0.0", OS: "linux"})
	gate := server.NewManagement(func() *server.Config { return &server.Config{} }, nil, nil)
	mux := http.NewServeMux()
	mux.Handle(Prefix, p.home.Handler(gate))
	mux.HandleFunc("GET "+WellKnown, p.home.ServeDescriptor)
	p.srv = httptest.NewServer(mux)
	t.Cleanup(p.srv.Close)
	t.Cleanup(func() { p.home.Stop() })
	p.node = p.newNode(t)
	return p
}

func (p *pair) newNode(t *testing.T) *Node {
	n := NewNode(filepath.Join(p.nodeDir, "home-link.json"), Self{CoreID: nodeID, Name: "laptop", Version: "1.0.1", OS: "darwin"})
	n.SetIsHome(func() bool { return false })
	n.Start()
	t.Cleanup(n.Stop)
	return n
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
		t.Fatalf("the home lists no request with match %q: %+v", match, p.home.List())
	}
	if _, err := p.home.Approve(q.ID); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the device is online", func() bool {
		s := p.node.Status()
		l := p.home.List()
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
	p := newPair(t)
	s := p.link(t)
	if d := p.home.Descriptor(); d.Link != management.LinkOpen || d.Name != "server-x" {
		t.Fatalf("an open home's descriptor: %+v", d)
	}
	l := p.home.List()
	if len(l.Requests) != 1 || l.Requests[0].Match != s.Match || l.Requests[0].Name != "work laptop" || l.Requests[0].CoreID != nodeID {
		t.Fatalf("the home's requests: %+v, want work laptop's with match %s", l.Requests, s.Match)
	}
	p.approve(t, s.Match)
	st := p.node.Status()
	if st.State != management.LinkLinked || st.Home.Name != "server-x" || st.Home.Version != "1.0.0" || st.Match != s.Match || st.Name != "work laptop" {
		t.Fatalf("the device's status once linked: %+v", st)
	}
	dev := p.home.List().Devices[0]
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
		if fi, err := os.Stat(f); err != nil || fi.Mode().Perm() != 0o600 {
			t.Errorf("%s: %v, mode %v; want 0600", f, err, fi.Mode().Perm())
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
	if l := p.home.List(); len(l.Devices) != 0 {
		t.Fatalf("the home still lists %+v", l.Devices)
	}
}

func TestLinkSurvivesRestartOfBoth(t *testing.T) {
	p := newPair(t)
	p.approve(t, p.link(t).Match)
	p.node.Stop()
	p.home.Stop()
	p.home = NewHome(filepath.Join(p.homeDir, "devices.json"), Self{CoreID: homeID, Name: "server-x", Version: "1.0.0"})
	gate := server.NewManagement(func() *server.Config { return &server.Config{} }, nil, nil)
	mux := http.NewServeMux()
	mux.Handle(Prefix, p.home.Handler(gate))
	mux.HandleFunc("GET "+WellKnown, p.home.ServeDescriptor)
	p.srv.Config.Handler = mux
	p.node = p.newNode(t)
	eventually(t, "the device reconnects after both restart", func() bool {
		l := p.home.List()
		return p.node.Status().Connection == management.ConnectionOnline && len(l.Devices) == 1 && l.Devices[0].Online
	})
	if l := p.home.List(); l.Devices[0].Name != "work laptop" {
		t.Errorf("after reconnecting the device is named %q, want the name it linked with", l.Devices[0].Name)
	}
	if d := p.home.Descriptor(); d.Link != management.LinkClosed {
		t.Errorf("a home with devices and linking closed: link %q, want closed", d.Link)
	}
}

func TestWrongTokensAreRefusedAndLockTheCallerOut(t *testing.T) {
	p := newPair(t)
	p.approve(t, p.link(t).Match)
	var last *http.Response
	for range 6 {
		req, _ := http.NewRequest(http.MethodGet, p.srv.URL+connectPath, nil)
		req.Header.Set("Authorization", "Bearer pxd_wrong")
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
	n2 := NewNode(filepath.Join(t.TempDir(), "home-link.json"), Self{CoreID: "33333333333333333333333333333333", Name: "other"})
	t.Cleanup(n2.Stop)
	_, err := n2.Link(context.Background(), p.srv.URL, "")
	var he *HomeError
	if !errors.As(err, &he) || he.Code != "link_closed" {
		t.Fatalf("asking a home with linking closed: %v, want link_closed", err)
	}
}

func TestNormalizeAddress(t *testing.T) {
	for in, want := range map[string]string{
		"server-x":                 "http://server-x:8317",
		"192.168.1.2:9000":         "http://192.168.1.2:9000",
		"http://[::1]":             "http://[::1]:8317",
		"https://home.example.net": "https://home.example.net",
		"https://h.ts.net/":        "https://h.ts.net",
	} {
		if got, err := NormalizeAddress(in); err != nil || got != want {
			t.Errorf("NormalizeAddress(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, bad := range []string{"ftp://x", "http://u:p@x", "http://x/v0", "http://x?a=1", ""} {
		if got, err := NormalizeAddress(bad); err == nil {
			t.Errorf("NormalizeAddress(%q) = %q, want an error", bad, got)
		}
	}
}

func TestPlainHTTPStaysOffTheInternet(t *testing.T) {
	for addr, want := range map[string]bool{
		"127.0.0.1": true, "::1": true, "192.168.1.20": true, "10.0.0.5": true, "100.101.102.103": true,
		"fd7a:115c:a1e0::1": true, "fe80::1": true, "8.8.8.8": false, "2001:4860:4860::8888": false, "100.128.0.1": false,
	} {
		if got := plainAllowed(netip.MustParseAddr(addr)); got != want {
			t.Errorf("plainAllowed(%s) = %v, want %v", addr, got, want)
		}
	}
	err := call(context.Background(), http.MethodGet, "http://8.8.8.8:8317"+WellKnown, "", nil, nil)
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
