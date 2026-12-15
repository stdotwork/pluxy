package tailscale

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/next/internal/tailscale/tailscaletest"
	"github.com/stdotwork/pluxy/next/management"
)

func TestMain(m *testing.M) {
	tailscaletest.MainIfRunAsFake()
	os.Exit(m.Run())
}

func fakeCLI(t *testing.T, st tailscaletest.State) (CLI, *tailscaletest.Fake) {
	t.Helper()
	f := tailscaletest.New(t, st)
	return CLI{Program: f.Program}, f
}

func onlyReads(t *testing.T, f *tailscaletest.Fake) {
	t.Helper()
	for _, c := range f.Calls() {
		if !slices.Equal(c, []string{"status", "--json"}) && !slices.Equal(c, []string{"serve", "status", "--json"}) {
			t.Fatalf("a status read ran tailscale %q, which changes Tailscale", strings.Join(c, " "))
		}
	}
}

func TestStatusOfARunningNodeListsItsTailnetPeersAndRoutes(t *testing.T) {
	st := tailscaletest.Running("home", "tail.example", true).
		WithPeer("zed", "windows", false, "100.64.0.9").
		WithPeer("laptop", "macOS", true, "100.64.0.2", "fd7a:115c:a1e0::2")
	st.Peer["nodekey:exit"] = tailscaletest.Node{HostName: "se-sto-wg-001", DNSName: "se-sto-wg-001.mullvad.ts.net.", OS: "linux", Online: true, ExitNodeOption: true, TailscaleIPs: []string{"100.90.0.1"}}
	c, f := fakeCLI(t, tailscaletest.State{Status: st, Serve: tailscaletest.ServeConfig{
		TCP: map[string]tailscaletest.TCP{"443": {HTTPS: true}},
		Web: map[string]tailscaletest.Web{"home.tail.example:443": {Handlers: map[string]tailscaletest.Handler{"/": {Proxy: "http://127.0.0.1:7589"}}}},
	}})
	s := c.Status(context.Background())
	if s.State != management.TailscaleRunning || s.Problem != nil || len(s.Notes) != 0 {
		t.Fatalf("state %q, problem %+v, notes %+v; want running with nothing to fix", s.State, s.Problem, s.Notes)
	}
	if s.Tailnet != "tail.example" || !s.MagicDNS || !s.HTTPS || s.Version != "1.104.7-fake" || s.Program != c.Program {
		t.Fatalf("tailnet %q magic_dns %v https %v version %q program %q", s.Tailnet, s.MagicDNS, s.HTTPS, s.Version, s.Program)
	}
	if s.Self == nil || s.Self.Name != "home" || s.Self.DNSName != "home.tail.example" || !slices.Equal(s.Self.IPs, []string{"100.64.0.1", "fd7a:115c:a1e0::1"}) {
		t.Fatalf("self %+v", s.Self)
	}
	var names []string
	for _, p := range s.Peers {
		names = append(names, p.Name)
	}
	if !slices.Equal(names, []string{"laptop", "zed"}) {
		t.Fatalf("peers %v; want online first, then by name, and no Mullvad exit node", names)
	}
	if s.Peers[0].DNSName != "laptop.tail.example" || s.Peers[0].OS != "macOS" || !s.Peers[0].Online {
		t.Fatalf("peer %+v", s.Peers[0])
	}
	want := []management.TailscaleRoute{{Port: 443, Scheme: "https", Path: "/", Target: "http://127.0.0.1:7589"}}
	if !slices.Equal(s.Serve, want) {
		t.Fatalf("serve %+v; want %+v", s.Serve, want)
	}
	onlyReads(t, f)
}

func TestStatusSaysWhatToFixWhenTailscaleCannotShare(t *testing.T) {
	loggedOut := &tailscaletest.Status{BackendState: "NeedsLogin", AuthURL: "https://login.example/a/123"}
	noDNS := tailscaletest.Running("home", "tail.example", false)
	noDNS.CurrentTailnet.MagicDNSEnabled = false
	for _, tc := range []struct {
		name, state, code, fix string
		st                     tailscaletest.State
	}{
		{"logged out, exit 1 with its status", management.TailscaleLoggedOut, management.TailscaleProblemLoggedOut, "sign in at https://login.example/a/123",
			tailscaletest.State{Status: loggedOut, StatusExit: 1}},
		{"stopped", management.TailscaleStopped, management.TailscaleProblemStopped, "",
			tailscaletest.State{Status: &tailscaletest.Status{BackendState: "Stopped"}}},
		{"waiting for approval", management.TailscaleNeedsApproval, management.TailscaleProblemNeedsApproval, MachinesPage,
			tailscaletest.State{Status: &tailscaletest.Status{BackendState: "NeedsMachineAuth"}}},
		{"daemon not running", management.TailscaleNotRunning, management.TailscaleProblemNotRunning, "",
			tailscaletest.State{StatusFail: &tailscaletest.Fail{Stderr: "failed to connect to local tailscaled; it doesn't appear to be running (sudo systemctl start tailscaled ?)"}}},
		{"socket not open to pluxy's user", management.TailscaleNoAccess, management.TailscaleProblemNoAccess, "",
			tailscaletest.State{StatusFail: &tailscaletest.Fail{Stderr: "failed to connect to local tailscaled (which appears to be running as tailscaled, pid 15). Got error: Failed to connect to local Tailscale daemon for /localapi/v0/status; not running? Error: dial unix /var/run/tailscale/tailscaled.sock: connect: permission denied"}}},
		{"MagicDNS off", management.TailscaleRunning, management.TailscaleProblemMagicDNSOff, DNSSettings,
			tailscaletest.State{Status: noDNS}},
		{"something else", management.TailscaleUnknown, management.TailscaleProblemFailed, "tailscale status",
			tailscaletest.State{StatusFail: &tailscaletest.Fail{Stderr: "\x1b[31mboom\x1b[0m: odd\n# a note\nmore"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, f := fakeCLI(t, tc.st)
			s := c.Status(context.Background())
			if s.State != tc.state || s.Problem == nil || s.Problem.Code != tc.code {
				t.Fatalf("state %q problem %+v; want state %q code %q", s.State, s.Problem, tc.state, tc.code)
			}
			if s.Problem.Message == "" || s.Problem.Fix == "" || !strings.Contains(s.Problem.Fix, tc.fix) {
				t.Fatalf("problem %+v; want a message and a fix with %q", s.Problem, tc.fix)
			}
			if strings.ContainsAny(s.Problem.Message, "\x1b\n") {
				t.Fatalf("message %q carries Tailscale's raw output", s.Problem.Message)
			}
			onlyReads(t, f)
		})
	}
}

func TestStatusNotesHTTPSOffWithoutBlockingASharing(t *testing.T) {
	c, _ := fakeCLI(t, tailscaletest.State{Status: tailscaletest.Running("home", "tail.example", false)})
	s := c.Status(context.Background())
	if s.Problem != nil || s.HTTPS || len(s.Notes) != 1 || s.Notes[0].Code != management.TailscaleProblemHTTPSOff || !strings.Contains(s.Notes[0].Fix, DNSSettings) {
		t.Fatalf("problem %+v https %v notes %+v; want one https_off note and no problem", s.Problem, s.HTTPS, s.Notes)
	}
}

func TestStatusStopsWaitingForATailscaleThatHangs(t *testing.T) {
	defer func(d time.Duration) { readLimit = d }(readLimit)
	readLimit = 300 * time.Millisecond
	c, _ := fakeCLI(t, tailscaletest.State{Status: tailscaletest.Running("home", "tail.example", true), HangMillis: 5000})
	began := time.Now()
	s := c.Status(context.Background())
	if took := time.Since(began); took > 4*time.Second {
		t.Fatalf("status took %v", took)
	}
	if s.Problem == nil || s.Problem.Code != management.TailscaleProblemNoAnswer {
		t.Fatalf("problem %+v; want no_answer", s.Problem)
	}
}

func TestStatusNamesTheProgramPluxyCannotRun(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "tailscale")
	s := Status(context.Background(), func(k string) string {
		if k == Env {
			return missing
		}
		return ""
	})
	if s.State != management.TailscaleNotInstalled || s.Problem == nil || !strings.Contains(s.Problem.Message, missing) || !strings.Contains(s.Problem.Fix, Env) {
		t.Fatalf("state %q problem %+v", s.State, s.Problem)
	}
	s = Status(context.Background(), func(k string) string {
		if k == Env {
			return "tailscale"
		}
		return ""
	})
	if s.State != management.TailscaleNotInstalled {
		t.Fatalf("a relative %s ran %q", Env, s.Program)
	}
}

func TestFindLooksOnPathBeforeTheUsualPlaces(t *testing.T) {
	f := tailscaletest.New(t, tailscaletest.State{})
	t.Setenv("PATH", filepath.Dir(f.Program))
	c, err := Find(func(string) string { return "" })
	if err != nil || c.Program != f.Program {
		t.Fatalf("found %q, %v; want the one on PATH, %q", c.Program, err, f.Program)
	}
	if runtime.GOOS == "windows" {
		return
	}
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
		{Port: 80, Scheme: "http", Path: "/", Target: "http://127.0.0.1:7001"},
		{Port: 80, Scheme: "http", Path: "/x", Target: "http://127.0.0.1:7002"},
		{Port: 443, Scheme: "https", Path: "/", Target: "http://127.0.0.1:3000", Funnel: true},
		{Port: 8080, Scheme: "tcp", Target: "127.0.0.1:7003"},
		{Port: 8443, Scheme: "https", Path: "/", Target: "http://127.0.0.1:7589", Foreground: true},
	}
	if !slices.Equal(got, want) {
		t.Fatalf("routes\n got %+v\nwant %+v", got, want)
	}
	for _, empty := range []string{"{}", "null"} {
		if got, ok := parseServe([]byte(empty)); !ok || len(got) != 0 || got == nil {
			t.Fatalf("%s: %+v %v", empty, got, ok)
		}
	}
}

func TestServeStatusThatFailsIsANoteNotAProblem(t *testing.T) {
	c, _ := fakeCLI(t, tailscaletest.State{Status: tailscaletest.Running("home", "tail.example", true), ServeFail: &tailscaletest.Fail{Stderr: "getting serve config: boom"}})
	s := c.Status(context.Background())
	if s.Problem != nil || len(s.Notes) != 1 || s.Notes[0].Code != management.TailscaleProblemFailed || len(s.Serve) != 0 {
		t.Fatalf("problem %+v notes %+v serve %+v", s.Problem, s.Notes, s.Serve)
	}
}

func TestClassifyAccessDeniedAsNeedingTheOperatorSetting(t *testing.T) {
	defer func(f func() string) { currentUser = f }(currentUser)
	currentUser = func() string { return "pluxy-svc" }
	p := classify(ran{stderr: "sending serve config: Access denied: serve config denied\n\nUse 'sudo tailscale serve --bg --http=80 http://127.0.0.1:7000'.", err: os.ErrPermission}, 10)
	if p.Code != management.TailscaleProblemNeedsOperator || !strings.Contains(p.Message, "pluxy-svc") {
		t.Fatalf("%+v", p)
	}
	if runtime.GOOS == "linux" && p.Fix != "sudo tailscale set --operator=pluxy-svc" {
		t.Fatalf("fix %q", p.Fix)
	}
}
