package tailscale

import (
	"context"
	"encoding/json"
	"errors"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/internal/network"
	"github.com/stdotwork/pluxy/internal/tailscale/tailscaletest"
	"github.com/stdotwork/pluxy/management"
)

func TestMain(m *testing.M) {
	tailscaletest.MainIfRunAsFake()
	os.Exit(m.Run())
}

var _ network.Method = (*Method)(nil)

func envWith(program string) func(string) string {
	return func(k string) string {
		if k == Env {
			return program
		}
		return ""
	}
}

func fakeMethod(t *testing.T, st tailscaletest.State, listen string) (*Method, *tailscaletest.Fake) {
	t.Helper()
	f := tailscaletest.New(t, st)
	return newMethod(t, envWith(f.Program), listen), f
}

func newMethod(t *testing.T, getenv func(string) string, listen string) *Method {
	t.Helper()
	return NewMethod(Options{Getenv: getenv, Listen: func() (string, bool) { return listen, false }, DualStack: true, ShareFile: filepath.Join(t.TempDir(), "tailscale-share.json"), Logf: t.Logf})
}

func status(t *testing.T, m *Method) (management.NetworkMethod, management.TailscaleDetail) {
	t.Helper()
	s := network.StatusOf(context.Background(), m)
	var d management.TailscaleDetail
	if err := json.Unmarshal(s.Detail, &d); err != nil {
		t.Fatalf("detail %s: %v", s.Detail, err)
	}
	return s, d
}

func onlyReads(t *testing.T, f *tailscaletest.Fake) {
	t.Helper()
	for _, c := range f.Calls() {
		if !slices.Equal(c, []string{"status", "--json"}) && !slices.Equal(c, []string{"serve", "status", "--json"}) {
			t.Fatalf("a status read ran tailscale %q, which changes Tailscale", strings.Join(c, " "))
		}
	}
}

func TestPeersOfAStoppedNodeAreNotShownOnline(t *testing.T) {
	st := tailscaletest.Running("home", "tail.example", true).WithPeer("laptop", "macOS", true, "100.64.0.2")
	st.BackendState = "Stopped"
	m, _ := fakeMethod(t, tailscaletest.State{Status: st}, "127.0.0.1:7589")
	s, _ := status(t, m)
	if s.State != management.TailscaleStopped || len(s.Peers) != 1 || s.Peers[0].Name != "laptop" || s.Peers[0].Online {
		t.Fatalf("state %q peers %+v; want stopped with laptop listed and not online", s.State, s.Peers)
	}
}

func TestStatusOfARunningNodeListsItsTailnetPeersRoutesAndAddresses(t *testing.T) {
	st := tailscaletest.Running("home", "tail.example", true).
		WithPeer("zed", "windows", false, "100.64.0.9").
		WithPeer("laptop", "macOS", true, "100.64.0.2", "fd7a:115c:a1e0::2")
	st.Peer["nodekey:exit"] = tailscaletest.Node{HostName: "se-sto-wg-001", DNSName: "se-sto-wg-001.mullvad.ts.net.", OS: "linux", Online: true, ExitNodeOption: true, TailscaleIPs: []string{"100.90.0.1"}}
	m, f := fakeMethod(t, tailscaletest.State{Status: st, Serve: tailscaletest.ServeConfig{
		TCP: map[string]tailscaletest.TCP{"443": {HTTPS: true}},
		Web: map[string]tailscaletest.Web{"home.tail.example:443": {Handlers: map[string]tailscaletest.Handler{"/": {Proxy: "http://127.0.0.1:7589"}}}},
	}}, "[::]:7589")
	s, d := status(t, m)
	if s.ID != "tailscale" || s.Label != "Tailscale" || s.State != management.TailscaleRunning || s.Problem != nil || len(s.Notes) != 0 {
		t.Fatalf("method %+v; want tailscale running with nothing to fix", s)
	}
	if d.Tailnet != "tail.example" || !d.MagicDNS || !d.HTTPS || d.Version != "1.104.7-fake" || d.Program != f.Program {
		t.Fatalf("detail %+v", d)
	}
	if d.Self == nil || d.Self.Name != "home" || d.Self.DNSName != "home.tail.example" || !slices.Equal(d.Self.IPs, []string{"100.64.0.1", "fd7a:115c:a1e0::1"}) {
		t.Fatalf("self %+v", d.Self)
	}
	wantPeers := []management.NetworkPeer{
		{Name: "laptop", Addresses: []string{"laptop.tail.example", "100.64.0.2", "fd7a:115c:a1e0::2"}, Online: true, OS: "macOS"},
		{Name: "zed", Addresses: []string{"zed.tail.example", "100.64.0.9"}, OS: "windows"},
	}
	if len(s.Peers) != len(wantPeers) {
		t.Fatalf("peers %+v; want online first, then by name, and no Mullvad exit node", s.Peers)
	}
	for i := range wantPeers {
		if p, w := s.Peers[i], wantPeers[i]; p.Name != w.Name || p.Online != w.Online || p.OS != w.OS || !slices.Equal(p.Addresses, w.Addresses) {
			t.Fatalf("peer %d %+v; want %+v", i, p, w)
		}
	}
	wantRoutes := []management.TailscaleRoute{{Port: 443, Scheme: "https", Host: "home.tail.example", Path: "/", Target: "http://127.0.0.1:7589"}}
	if !slices.Equal(d.Serve, wantRoutes) {
		t.Fatalf("serve %+v; want %+v", d.Serve, wantRoutes)
	}
	wantAddrs := []management.NetworkAddress{
		{URL: "http://home.tail.example:7589", Kind: management.AddressTailnet},
		{URL: "http://100.64.0.1:7589", Kind: management.AddressTailnet},
		{URL: "http://[fd7a:115c:a1e0::1]:7589", Kind: management.AddressTailnet},
	}
	if !slices.Equal(s.Addresses, wantAddrs) {
		t.Fatalf("addresses %+v; want %+v", s.Addresses, wantAddrs)
	}
	onlyReads(t, f)
}

func TestAddressesAreOnlyThoseTheTailnetReachesCoreAt(t *testing.T) {
	noDNS := tailscaletest.Running("home", "tail.example", true)
	noDNS.CurrentTailnet.MagicDNSEnabled = false
	for _, tc := range []struct {
		name, listen string
		st           *tailscaletest.Status
		want         []string
	}{
		{"loopback", "127.0.0.1:7589", tailscaletest.Running("home", "tail.example", true), nil},
		{"another interface's address", "192.168.1.5:7589", tailscaletest.Running("home", "tail.example", true), nil},
		{"the tailnet address itself", "100.64.0.1:9000", tailscaletest.Running("home", "tail.example", true), []string{"http://home.tail.example:9000", "http://100.64.0.1:9000"}},
		{"every IPv4 address", "0.0.0.0:7589", tailscaletest.Running("home", "tail.example", true), []string{"http://home.tail.example:7589", "http://100.64.0.1:7589"}},
		{"MagicDNS off gives no name", "0.0.0.0:7589", noDNS, []string{"http://100.64.0.1:7589"}},
		{"signed out", "0.0.0.0:7589", &tailscaletest.Status{BackendState: "NeedsLogin", Self: &tailscaletest.Node{HostName: "home", TailscaleIPs: []string{"100.64.0.1"}}}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, _ := fakeMethod(t, tailscaletest.State{Status: tc.st}, tc.listen)
			s, _ := status(t, m)
			var got []string
			for _, a := range s.Addresses {
				if a.Kind != management.AddressTailnet {
					t.Errorf("%s is kind %q", a.URL, a.Kind)
				}
				got = append(got, a.URL)
			}
			if !slices.Equal(got, tc.want) {
				t.Fatalf("addresses %v; want %v", got, tc.want)
			}
		})
	}
}

func TestUserspaceNetworkingSaysWhatItMeansForReachingCoreAndForLinking(t *testing.T) {
	both := []string{"http://home.tail.example:7589", "http://100.64.0.1:7589"}
	for _, tc := range []struct {
		name, listen string
		tun          bool
		want         []string
		says         []string
		fix          string
	}{
		{"core on loopback is reached through tailscaled", "127.0.0.1:7589", false, both,
			[]string{"runs in userspace networking", "own connections to tailnet addresses do not go through Tailscale", "never reach the tailnet from here", "pluxy sends no plain http to them", "still reach core at this computer's tailnet addresses", "passes their connections on to core at 127.0.0.1"},
			"run Tailscale with its own network interface"},
		{"core on every address is reached through tailscaled", "0.0.0.0:7589", false, both,
			[]string{"still reach core at this computer's tailnet addresses"}, "such as an https:// one"},
		{"core on another interface's address is not", "192.168.1.5:7589", false, nil,
			[]string{"passes the tailnet's connections on only to 127.0.0.1", "core listens on 192.168.1.5:7589", "no tailnet address reaches core"},
			"pluxy settings set listen=0.0.0.0:7589"},
		{"core on localhost is not, as tailscaled dials 127.0.0.1", "localhost:7589", false, nil, []string{"core listens on localhost:7589"}, "pluxy settings set listen=0.0.0.0:7589"},
		{"Tailscale with its own interface says nothing and gives nothing on loopback", "127.0.0.1:7589", true, nil, nil, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			st := tailscaletest.Running("home", "tail.example", true)
			st.TUN = tc.tun
			m, _ := fakeMethod(t, tailscaletest.State{Status: st}, tc.listen)
			s, _ := status(t, m)
			var got []string
			for _, a := range s.Addresses {
				got = append(got, a.URL)
			}
			if !slices.Equal(got, tc.want) {
				t.Errorf("addresses %v; want %v", got, tc.want)
			}
			var note *management.NetworkProblem
			for _, n := range s.Notes {
				if n.Code == management.TailscaleProblemUserspace {
					note = &n
				}
			}
			if tc.tun {
				if note != nil {
					t.Errorf("note %+v while Tailscale has its own network interface", note)
				}
				return
			}
			if note == nil {
				t.Fatalf("notes %+v; want the userspace_networking note", s.Notes)
			}
			for _, w := range tc.says {
				if !strings.Contains(note.Message, w) {
					t.Errorf("note %q lacks %q", note.Message, w)
				}
			}
			if !strings.Contains(note.Fix, tc.fix) {
				t.Errorf("fix %q lacks %q", note.Fix, tc.fix)
			}
		})
	}
}

func TestStatusSaysWhatToFixWhenTailscaleCannotShare(t *testing.T) {
	defer func(f func() string) { currentUser = f }(currentUser)
	currentUser = func() string { return "pluxy-svc" }
	loggedOut := &tailscaletest.Status{BackendState: "NeedsLogin", AuthURL: "https://login.example/a/123"}
	noDNS := tailscaletest.Running("home", "tail.example", false)
	noDNS.CurrentTailnet.MagicDNSEnabled = false
	for _, tc := range []struct {
		name, state, code, message, fix string
		st                              tailscaletest.State
	}{
		{"logged out, exit 1 with its status", management.TailscaleLoggedOut, management.TailscaleProblemLoggedOut, "not signed in", "sign in at https://login.example/a/123",
			tailscaletest.State{Status: loggedOut, StatusExit: 1}},
		{"stopped", management.TailscaleStopped, management.TailscaleProblemStopped, "turned off", "",
			tailscaletest.State{Status: &tailscaletest.Status{BackendState: "Stopped"}}},
		{"waiting for approval", management.TailscaleNeedsApproval, management.TailscaleProblemNeedsApproval, "approve", MachinesPage,
			tailscaletest.State{Status: &tailscaletest.Status{BackendState: "NeedsMachineAuth"}}},
		{"in use by another Windows user", management.TailscaleOtherUser, management.TailscaleProblemOtherUser, "another of its users", "as pluxy-svc",
			tailscaletest.State{Status: &tailscaletest.Status{BackendState: "InUseOtherUser"}}},
		{"a state pluxy does not know", management.TailscaleUnknown, management.TailscaleProblemFailed, "does not know", "tailscale status",
			tailscaletest.State{Status: &tailscaletest.Status{BackendState: "SomethingNew"}}},
		{"daemon not running", management.TailscaleNotRunning, management.TailscaleProblemNotRunning, "not running", "",
			tailscaletest.State{StatusFail: &tailscaletest.Fail{Stderr: "failed to connect to local tailscaled; it doesn't appear to be running (sudo systemctl start tailscaled ?)"}}},
		{"socket not open to pluxy's user", management.TailscaleNoAccess, management.TailscaleProblemNoAccess, "pluxy-svc", "socket",
			tailscaletest.State{StatusFail: &tailscaletest.Fail{Stderr: "failed to connect to local tailscaled (which appears to be running as tailscaled, pid 15). Got error: Failed to connect to local Tailscale daemon for /localapi/v0/status; not running? Error: dial unix /var/run/tailscale/tailscaled.sock: connect: permission denied"}}},
		{"access denied on a read", management.TailscaleNoAccess, management.TailscaleProblemNoAccess, "pluxy-svc", "socket",
			tailscaletest.State{StatusFail: &tailscaletest.Fail{Stderr: "Access denied: status access denied"}}},
		{"MagicDNS off", management.TailscaleRunning, management.TailscaleProblemMagicDNSOff, "MagicDNS is off", DNSSettings,
			tailscaletest.State{Status: noDNS}},
		{"something else, after the client version warning", management.TailscaleUnknown, management.TailscaleProblemFailed, "Tailscale refused: boom: odd", "tailscale status",
			tailscaletest.State{StatusFail: &tailscaletest.Fail{Stderr: "Warning: client version \"1.104.7\" != tailscaled server version \"1.102.0\"\n\x1b[31mboom\x1b[0m: odd\n# a note\nmore"}}},
		{"status that is not JSON", management.TailscaleUnknown, management.TailscaleProblemFailed, "answer to tailscale status is not in a form pluxy reads", "tailscale status",
			tailscaletest.State{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, f := fakeMethod(t, tc.st, "0.0.0.0:7589")
			s, _ := status(t, m)
			if s.State != tc.state || s.Problem == nil || s.Problem.Code != tc.code {
				t.Fatalf("state %q problem %+v; want state %q code %q", s.State, s.Problem, tc.state, tc.code)
			}
			if !strings.Contains(s.Problem.Message, tc.message) || s.Problem.Fix == "" || !strings.Contains(s.Problem.Fix, tc.fix) {
				t.Fatalf("problem %+v; want a message with %q and a fix with %q", s.Problem, tc.message, tc.fix)
			}
			if strings.ContainsAny(s.Problem.Message, "\x1b\n") {
				t.Fatalf("message %q carries Tailscale's raw output", s.Problem.Message)
			}
			if tc.state != management.TailscaleRunning && len(s.Addresses) != 0 {
				t.Fatalf("addresses %+v while Tailscale is %s", s.Addresses, s.State)
			}
			onlyReads(t, f)
		})
	}
}

func TestStatusNotesHTTPSOffWithoutBlockingASharing(t *testing.T) {
	m, _ := fakeMethod(t, tailscaletest.State{Status: tailscaletest.Running("home", "tail.example", false)}, "127.0.0.1:7589")
	s, d := status(t, m)
	if s.Problem != nil || d.HTTPS || len(s.Notes) != 1 || s.Notes[0].Code != management.TailscaleProblemHTTPSOff || !strings.Contains(s.Notes[0].Fix, DNSSettings) {
		t.Fatalf("problem %+v https %v notes %+v; want one https_off note and no problem", s.Problem, d.HTTPS, s.Notes)
	}
}

func TestServeStatusThatFailsIsANoteNotAProblem(t *testing.T) {
	m, _ := fakeMethod(t, tailscaletest.State{Status: tailscaletest.Running("home", "tail.example", true), ServeFail: &tailscaletest.Fail{Stderr: "getting serve config: boom"}}, "127.0.0.1:7589")
	s, d := status(t, m)
	if s.Problem != nil || len(s.Notes) != 1 || s.Notes[0].Code != management.TailscaleProblemFailed || len(d.Serve) != 0 {
		t.Fatalf("problem %+v notes %+v serve %+v", s.Problem, s.Notes, d.Serve)
	}
}

func withReadLimit(t *testing.T, d time.Duration) {
	t.Helper()
	was := readLimit
	readLimit = d
	t.Cleanup(func() { readLimit = was })
}

func TestStatusStopsWaitingForATailscaleThatHangs(t *testing.T) {
	withReadLimit(t, 300*time.Millisecond)
	m, f := fakeMethod(t, tailscaletest.State{Status: tailscaletest.Running("home", "tail.example", true), HangMillis: 5000}, "127.0.0.1:7589")
	began := time.Now()
	s, d := status(t, m)
	if took := time.Since(began); took > 2*time.Second {
		t.Fatalf("status took %v", took)
	}
	if s.Problem == nil || s.Problem.Code != management.TailscaleProblemNoAnswer {
		t.Fatalf("problem %+v; want no_answer", s.Problem)
	}
	if d.Program != f.Program {
		t.Fatalf("detail.program %q; want the program that did not answer, %q", d.Program, f.Program)
	}
}

func TestAFindThatHangsIsCoveredByTheReadDeadline(t *testing.T) {
	withReadLimit(t, 300*time.Millisecond)
	getenv := envWith(tailscaletest.New(t, tailscaletest.State{}).Program)
	release := make(chan struct{})
	hangs := func(k string) string {
		<-release
		return getenv(k)
	}
	m := settledAtEnd(t, newMethod(t, hangs, "127.0.0.1:7589"))
	t.Cleanup(func() { close(release) })
	var wg sync.WaitGroup
	problems := make([]*management.NetworkProblem, 3)
	for i := range problems {
		wg.Go(func() { problems[i] = m.Status(context.Background()).Problem })
	}
	answered := make(chan struct{})
	go func() {
		wg.Wait()
		close(answered)
	}()
	select {
	case <-answered:
	case <-time.After(2 * time.Second):
		t.Fatal("three reads still waited 2 s after a 300 ms read limit while finding tailscale hung")
	}
	for _, p := range problems {
		if p == nil || p.Code != management.TailscaleProblemNoAnswer {
			t.Fatalf("problem %+v; want no_answer", p)
		}
	}
}

func TestOneDeadlineCoversTheWholeRead(t *testing.T) {
	withReadLimit(t, 400*time.Millisecond)
	m, _ := fakeMethod(t, tailscaletest.State{Status: tailscaletest.Running("home", "tail.example", true), HangMillis: 250}, "127.0.0.1:7589")
	began := time.Now()
	s, _ := status(t, m)
	took := time.Since(began)
	noAnswer := s.Problem != nil && s.Problem.Code == management.TailscaleProblemNoAnswer
	for _, n := range s.Notes {
		noAnswer = noAnswer || n.Code == management.TailscaleProblemNoAnswer
	}
	if !noAnswer {
		t.Fatalf("two calls of 250 ms each answered within a 400 ms read (took %v): problem %+v notes %+v", took, s.Problem, s.Notes)
	}
	if took > 2*time.Second {
		t.Fatalf("the read took %v", took)
	}
}

func TestReadsThatArriveTogetherShareOneRun(t *testing.T) {
	m, f := fakeMethod(t, tailscaletest.State{Status: tailscaletest.Running("home", "tail.example", true), HangMillis: 300}, "127.0.0.1:7589")
	var wg sync.WaitGroup
	states := make([]string, 5)
	for i := range states {
		wg.Go(func() { states[i] = m.Status(context.Background()).State })
	}
	wg.Wait()
	for _, s := range states {
		if s != management.TailscaleRunning {
			t.Fatalf("states %v", states)
		}
	}
	if calls := f.Calls(); len(calls) != 2 {
		t.Fatalf("5 reads at once ran tailscale %d times: %v; want status and serve status once", len(calls), calls)
	}
	m.Status(context.Background())
	if calls := f.Calls(); len(calls) != 4 {
		t.Fatalf("a read after the shared one ran tailscale %d times in all; want it to read again", len(calls))
	}
}

func TestAnAnswerLargerThanPluxyReadsIsNotARefusal(t *testing.T) {
	st := tailscaletest.Running("home", "tail.example", true)
	m, _ := fakeMethod(t, tailscaletest.State{Status: st, StatusPadding: stdoutCap}, "127.0.0.1:7589")
	s, _ := status(t, m)
	if s.Problem == nil || s.Problem.Code != management.TailscaleProblemFailed || !strings.Contains(s.Problem.Message, "larger than") || strings.Contains(s.Problem.Message, "refused") {
		t.Fatalf("problem %+v; want one that says the answer was too large", s.Problem)
	}
}

func TestStatusNamesTheProgramPluxyCannotRun(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "tailscale")
	s, _ := status(t, newMethod(t, envWith(missing), "127.0.0.1:7589"))
	if s.State != management.TailscaleNotInstalled || s.Problem == nil || !strings.Contains(s.Problem.Message, missing) || !strings.Contains(s.Problem.Fix, Env) {
		t.Fatalf("state %q problem %+v", s.State, s.Problem)
	}
}

func TestARelativeProgramIsNeverRun(t *testing.T) {
	f := tailscaletest.New(t, tailscaletest.State{Status: tailscaletest.Running("home", "tail.example", true)})
	t.Chdir(filepath.Dir(f.Program))
	name := filepath.Base(f.Program)
	if !runnable(name) {
		t.Fatalf("the test needs %s runnable in the current folder", name)
	}
	s, _ := status(t, newMethod(t, envWith(name), "127.0.0.1:7589"))
	if s.State != management.TailscaleNotInstalled || !strings.Contains(s.Problem.Message, Env+" names "+name) {
		t.Fatalf("a relative %s gave state %q problem %+v", Env, s.State, s.Problem)
	}
	if calls := f.Calls(); len(calls) != 0 {
		t.Fatalf("a relative %s ran %v", Env, calls)
	}
}

func TestFindOrder(t *testing.T) {
	a := tailscaletest.New(t, tailscaletest.State{}).Program
	b := tailscaletest.New(t, tailscaletest.State{}).Program
	c := tailscaletest.New(t, tailscaletest.State{}).Program
	missing := filepath.Join(t.TempDir(), "tailscale")
	onPath := func(p string) func(string) (string, error) {
		return func(string) (string, error) {
			if p == "" {
				return "", errors.New("not on PATH")
			}
			return p, nil
		}
	}
	for _, tc := range []struct {
		name, env, path string
		places          []string
		want            string
	}{
		{"the variable wins over PATH and the usual places", a, b, []string{c}, a},
		{"PATH comes before the usual places", "", b, []string{c}, b},
		{"a relative PATH entry is skipped", "", "tailscale", []string{missing, c}, c},
		{"the usual places in order", "", "", []string{missing, c, b}, c},
		{"none", "", "", []string{missing}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := finder{getenv: envWith(tc.env), lookPath: onPath(tc.path), places: tc.places}.find()
			if got.Program != tc.want || (tc.want == "") != (err != nil) {
				t.Fatalf("found %q, %v; want %q", got.Program, err, tc.want)
			}
		})
	}
}

func TestKnownPlacesPerSystem(t *testing.T) {
	if got := knownPlaces("darwin", os.Getenv); !slices.Contains(got, "/Applications/Tailscale.app/Contents/MacOS/Tailscale") {
		t.Fatalf("macOS places %v", got)
	}
	if got := knownPlaces("windows", func(k string) string {
		if k == "ProgramFiles" {
			return `D:\Apps`
		}
		return ""
	}); len(got) != 2 || !strings.Contains(got[0], "Apps") {
		t.Fatalf("Windows places %v", got)
	}
	if got := knownPlaces("linux", os.Getenv); got[0] != "/usr/bin/tailscale" {
		t.Fatalf("Linux places %v", got)
	}
}

func TestEncryptsOnlyToMachinesOnTheTailnet(t *testing.T) {
	st := tailscaletest.Running("home", "tail.example", true).WithPeer("laptop", "macOS", false, "100.64.0.2", "fd7a:115c:a1e0::2")
	m, _ := fakeMethod(t, tailscaletest.State{Status: st}, "127.0.0.1:7589")
	for addr, want := range map[string]bool{
		"100.64.0.2":        true,
		"fd7a:115c:a1e0::2": true,
		"::ffff:100.64.0.2": true,
		"100.64.0.1":        true,
		"100.100.1.1":       false,
		"192.168.1.20":      false,
		"8.8.8.8":           false,
	} {
		if got := m.Encrypts(context.Background(), netip.MustParseAddr(addr)); got != want {
			t.Errorf("Encrypts(%s) = %v, want %v", addr, got, want)
		}
	}
	off, _ := fakeMethod(t, tailscaletest.State{Status: &tailscaletest.Status{BackendState: "Stopped", Peer: map[string]tailscaletest.Node{"k": {HostName: "laptop", TailscaleIPs: []string{"100.64.0.2"}}}}}, "127.0.0.1:7589")
	if off.Encrypts(context.Background(), netip.MustParseAddr("100.64.0.2")) {
		t.Error("a stopped Tailscale encrypts traffic to its peers")
	}
	userspace := tailscaletest.Running("home", "tail.example", true).WithPeer("laptop", "macOS", true, "100.64.0.2")
	userspace.TUN = false
	plain, _ := fakeMethod(t, tailscaletest.State{Status: userspace}, "127.0.0.1:7589")
	if plain.Encrypts(context.Background(), netip.MustParseAddr("100.64.0.2")) {
		t.Error("a Tailscale in userspace networking, whose peers' addresses this machine's own connections reach without it, encrypts traffic to them")
	}
}

func TestEncryptsReadsTailscaleAgainAfterASecond(t *testing.T) {
	st := tailscaletest.Running("home", "tail.example", true).WithPeer("laptop", "macOS", true, "100.64.0.2")
	m, f := fakeMethod(t, tailscaletest.State{Status: st}, "127.0.0.1:7589")
	peer := netip.MustParseAddr("100.64.0.2")
	if !m.Encrypts(context.Background(), peer) {
		t.Fatal("a running Tailscale does not encrypt traffic to its peer")
	}
	f.Set(tailscaletest.State{Status: &tailscaletest.Status{BackendState: "Stopped"}})
	time.Sleep(1100 * time.Millisecond)
	if m.Encrypts(context.Background(), peer) {
		t.Error("Tailscale stopped over a second ago still encrypts traffic to its peer")
	}
}

func TestServeRoutesReadEveryKindOfRoute(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("testdata", "serve-mixed.json"))
	if err != nil {
		t.Fatal(err)
	}
	got, ok := parseServe(b)
	if !ok {
		t.Fatal("did not parse")
	}
	want := []management.TailscaleRoute{
		{Port: 80, Scheme: "http", Host: "home.tail.lab", Path: "/", Target: "http://127.0.0.1:7001"},
		{Port: 80, Scheme: "http", Host: "home.tail.lab", Path: "/x", Target: "http://127.0.0.1:7002"},
		{Port: 443, Scheme: "https", Host: "home.tail.lab", Path: "/", Target: "http://127.0.0.1:3000", Funnel: true},
		{Port: 8080, Scheme: "tcp", Target: "127.0.0.1:7003"},
		{Port: 8443, Scheme: "https", Host: "home.tail.lab", Path: "/", Target: "http://127.0.0.1:7589", Foreground: true},
	}
	if !slices.Equal(got, want) {
		t.Fatalf("routes\n got %+v\nwant %+v", got, want)
	}
	if got, _ := parseServe([]byte(`{"AllowFunnel":{"home.tail.lab:443":true}}`)); !slices.Equal(got, []management.TailscaleRoute{{Port: 443, Scheme: "https", Funnel: true}}) {
		t.Fatalf("a port with Funnel on and no route reads as %+v", got)
	}
	for _, empty := range []string{"{}", "null"} {
		if got, ok := parseServe([]byte(empty)); !ok || len(got) != 0 || got == nil {
			t.Fatalf("%s: %+v %v", empty, got, ok)
		}
	}
}
