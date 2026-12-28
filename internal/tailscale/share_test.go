package tailscale

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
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

const coreTarget = "http://127.0.0.1:7589"

type shareLab struct {
	fake   *tailscaletest.Fake
	m      *Method
	record string
	mu     sync.Mutex
	listen string
	logs   []string
	ended  int
}

func newShareLab(t *testing.T, st tailscaletest.State) *shareLab {
	t.Helper()
	l := &shareLab{listen: "127.0.0.1:7589"}
	l.fake = tailscaletest.New(t, st)
	l.record = filepath.Join(t.TempDir(), "tailscale-share.json")
	l.m = l.method()
	return l
}

func (l *shareLab) method() *Method {
	return NewMethod(Options{
		Getenv:     envWith(l.fake.Program),
		Listen:     func() (string, bool) { l.mu.Lock(); defer l.mu.Unlock(); return l.listen, false },
		ShareFile:  l.record,
		ShareEnded: func() { l.mu.Lock(); defer l.mu.Unlock(); l.ended++ },
		Logf: func(f string, a ...any) {
			l.mu.Lock()
			defer l.mu.Unlock()
			l.logs = append(l.logs, fmt.Sprintf(f, a...))
		},
	})
}

func (l *shareLab) share() (management.NetworkShare, error) {
	err := l.m.Share(context.Background(), nil)
	return l.m.currentShare(), err
}

func (l *shareLab) unshare() (management.NetworkShare, error) {
	err := l.m.Unshare(context.Background())
	return l.m.currentShare(), err
}

func (l *shareLab) endedShares() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.ended
}

func (l *shareLab) changes() [][]string {
	var out [][]string
	for _, c := range l.fake.Calls() {
		if !slices.Equal(c, []string{"status", "--json"}) && !slices.Equal(c, []string{"serve", "status", "--json"}) {
			out = append(out, c)
		}
	}
	return out
}

func (l *shareLab) clearCalls(t *testing.T) {
	t.Helper()
	if err := os.Remove(l.fake.State + ".calls"); err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
}

func handlers(st tailscaletest.State, host string, port int) map[string]tailscaletest.Handler {
	return st.Serve.Web[fmt.Sprintf("%s:%d", host, port)].Handlers
}

func web(host string, port int, https bool, h map[string]tailscaletest.Handler) tailscaletest.ServeConfig {
	key := fmt.Sprint(port)
	return tailscaletest.ServeConfig{
		TCP: map[string]tailscaletest.TCP{key: {HTTP: !https, HTTPS: https}},
		Web: map[string]tailscaletest.Web{fmt.Sprintf("%s:%d", host, port): {Handlers: h}},
	}
}

func shareRefused(t *testing.T, err error, code string, status int) {
	t.Helper()
	var se *network.Refusal
	if !errors.As(err, &se) || se.Problem.Code != code || se.Status != status || se.Problem.Fix == "" {
		t.Fatalf("error %v; want %d %s with a fix", err, status, code)
	}
}

func TestShareUsesHTTPSOn443WhenTheTailnetHasCertificates(t *testing.T) {
	l := newShareLab(t, tailscaletest.State{Status: tailscaletest.Running("home", "tail.example", true)})
	st, err := l.share()
	if err != nil {
		t.Fatal(err)
	}
	if st.State != management.ShareOn || st.URL != "https://home.tail.example" || st.Target != coreTarget {
		t.Fatalf("share %+v", st)
	}
	if want := [][]string{{"serve", "--bg", "--https=443", coreTarget}}; !slices.EqualFunc(l.changes(), want, slices.Equal) {
		t.Fatalf("changes %q; want %q", l.changes(), want)
	}
	if _, err := os.Stat(l.record); err != nil {
		t.Fatalf("no record of the share: %v", err)
	}
	if again := l.method().currentShare(); again.URL != "https://home.tail.example" {
		t.Fatalf("a restarted core reads the share as %+v", again)
	}
}

func TestShareFallsBackToHTTPOn80WithoutCertificates(t *testing.T) {
	l := newShareLab(t, tailscaletest.State{Status: tailscaletest.Running("home", "tail.example", false)})
	st, err := l.share()
	if err != nil {
		t.Fatal(err)
	}
	if st.URL != "http://home.tail.example:80" {
		t.Fatalf("share %+v", st)
	}
	if want := [][]string{{"serve", "--bg", "--http=80", coreTarget}}; !slices.EqualFunc(l.changes(), want, slices.Equal) {
		t.Fatalf("changes %q", l.changes())
	}
}

func TestShareLeavesAnotherRouteAndMovesToTheNextPort(t *testing.T) {
	other := web("home.tail.example", 443, true, map[string]tailscaletest.Handler{"/": {Proxy: "http://127.0.0.1:3000"}})
	l := newShareLab(t, tailscaletest.State{Status: tailscaletest.Running("home", "tail.example", true), Serve: other})
	st, err := l.share()
	if err != nil {
		t.Fatal(err)
	}
	if st.URL != "https://home.tail.example:8443" {
		t.Fatalf("share %+v", st)
	}
	if h := handlers(l.fake.Get(), "home.tail.example", 443); h["/"].Proxy != "http://127.0.0.1:3000" {
		t.Fatalf("port 443 now %+v", h)
	}

	both := web("home.tail.example", 443, true, map[string]tailscaletest.Handler{"/": {Proxy: "http://127.0.0.1:3000"}})
	both.TCP["8443"] = tailscaletest.TCP{HTTPS: true}
	both.Web["home.tail.example:8443"] = tailscaletest.Web{Handlers: map[string]tailscaletest.Handler{"/grafana": {Proxy: "http://127.0.0.1:3001"}}}
	l = newShareLab(t, tailscaletest.State{Status: tailscaletest.Running("home", "tail.example", true), Serve: both})
	_, err = l.share()
	shareRefused(t, err, management.TailscaleProblemPortTaken, http.StatusConflict)
	if len(l.changes()) != 0 {
		t.Fatalf("a refused share changed Tailscale: %q", l.changes())
	}
}

func TestShareRefusesAPortWithFunnelOn(t *testing.T) {
	ours := web("home.tail.example", 443, true, map[string]tailscaletest.Handler{"/": {Proxy: coreTarget}})
	ours.AllowFunnel = map[string]bool{"home.tail.example:443": true}
	l := newShareLab(t, tailscaletest.State{Status: tailscaletest.Running("home", "tail.example", true), Serve: ours})
	_, err := l.share()
	shareRefused(t, err, management.TailscaleProblemFunnelOn, http.StatusConflict)
	if len(l.changes()) != 0 {
		t.Fatalf("changes %q", l.changes())
	}
	if _, err := os.Stat(l.record); !os.IsNotExist(err) {
		t.Fatal("a refused share was recorded")
	}
}

func TestShareTwiceChangesNothingTheSecondTime(t *testing.T) {
	l := newShareLab(t, tailscaletest.State{Status: tailscaletest.Running("home", "tail.example", true)})
	first, err := l.share()
	if err != nil {
		t.Fatal(err)
	}
	l.clearCalls(t)
	second, err := l.share()
	if err != nil || len(l.changes()) != 0 || *second.Since != *first.Since {
		t.Fatalf("second share: %v, changes %q, since %v then %v", err, l.changes(), first.Since, second.Since)
	}
}

func TestShareSaysWhatToFixAndChangesNothing(t *testing.T) {
	noDNS := tailscaletest.Running("home", "tail.example", true)
	noDNS.CurrentTailnet.MagicDNSEnabled = false
	for _, tc := range []struct {
		name, code string
		status     int
		st         tailscaletest.State
	}{
		{"not an operator", management.TailscaleProblemNeedsOperator, http.StatusConflict, tailscaletest.State{Status: tailscaletest.Running("home", "tail.example", true),
			WriteFail: &tailscaletest.Fail{Stderr: "sending serve config: Access denied: serve config denied\n\nUse 'sudo tailscale serve --bg --https=443 http://127.0.0.1:7589'."}}},
		{"MagicDNS off", management.TailscaleProblemMagicDNSOff, http.StatusConflict, tailscaletest.State{Status: noDNS}},
		{"signed out", management.TailscaleProblemLoggedOut, http.StatusConflict, tailscaletest.State{Status: &tailscaletest.Status{BackendState: "NeedsLogin"}, StatusExit: 1}},
		{"refused", management.TailscaleProblemFailed, http.StatusBadGateway, tailscaletest.State{Status: tailscaletest.Running("home", "tail.example", true),
			WriteFail: &tailscaletest.Fail{Stderr: "error: something odd"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			l := newShareLab(t, tc.st)
			_, err := l.share()
			shareRefused(t, err, tc.code, tc.status)
			if _, err := os.Stat(l.record); !os.IsNotExist(err) {
				t.Fatal("a refused share was recorded")
			}
			if l.m.currentShare().State != management.ShareOff {
				t.Fatalf("share %+v", l.m.currentShare())
			}
		})
	}
}

func TestARouteFromAShareThatFailedAfterServingIsPluxysToRemove(t *testing.T) {
	for _, tc := range []struct {
		name  string
		st    tailscaletest.State
		block bool
	}{
		{"Tailscale fails to list what it serves after the change", tailscaletest.State{Status: tailscaletest.Running("home", "tail.example", true),
			ReadsFailAfterWrite: &tailscaletest.Fail{Stderr: "error: something odd"}}, false},
		{"the record cannot be written", tailscaletest.State{Status: tailscaletest.Running("home", "tail.example", true)}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			l := newShareLab(t, tc.st)
			folder := filepath.Join(t.TempDir(), "state")
			if tc.block {
				if err := os.WriteFile(folder, nil, 0o600); err != nil {
					t.Fatal(err)
				}
				l.record = filepath.Join(folder, "tailscale-share.json")
				l.m = l.method()
			}
			if _, err := l.share(); err == nil {
				t.Fatal("the first share did not fail")
			}
			ok := l.fake.Get()
			ok.ServeFail = nil
			l.fake.Set(ok)
			if tc.block {
				if err := os.Remove(folder); err != nil {
					t.Fatal(err)
				}
				if err := os.Mkdir(folder, 0o700); err != nil {
					t.Fatal(err)
				}
			}
			if st, err := l.share(); err != nil || st.State != management.ShareOn {
				t.Fatalf("share again: %v %+v", err, st)
			}
			if _, err := l.unshare(); err != nil {
				t.Fatal(err)
			}
			if got := handlers(l.fake.Get(), "home.tail.example", 443); len(got) != 0 {
				t.Fatalf("unshare left pluxy's own route as if someone else had made it: %+v", got)
			}
		})
	}
}

func TestUnshareRemovesOnlyPluxysRoute(t *testing.T) {
	l := newShareLab(t, tailscaletest.State{Status: tailscaletest.Running("home", "tail.example", true)})
	if _, err := l.share(); err != nil {
		t.Fatal(err)
	}
	st := l.fake.Get()
	st.Serve.Web["home.tail.example:443"].Handlers["/grafana"] = tailscaletest.Handler{Proxy: "http://127.0.0.1:3001"}
	st.Serve.TCP["8080"] = tailscaletest.TCP{HTTP: true}
	st.Serve.Web["home.tail.example:8080"] = tailscaletest.Web{Handlers: map[string]tailscaletest.Handler{"/": {Proxy: "http://127.0.0.1:3002"}}}
	l.fake.Set(st)
	l.clearCalls(t)
	if l.endedShares() != 0 {
		t.Fatalf("sharing ended the share's connections %d times", l.endedShares())
	}
	out, err := l.unshare()
	if err != nil || out.State != management.ShareOff {
		t.Fatalf("unshare: %v %+v", err, out)
	}
	if l.endedShares() != 1 {
		t.Fatalf("unshare ended the share's connections %d times, want once", l.endedShares())
	}
	if want := [][]string{{"serve", "--https=443", "--set-path=/", "off"}}; !slices.EqualFunc(l.changes(), want, slices.Equal) {
		t.Fatalf("changes %q", l.changes())
	}
	after := l.fake.Get()
	if _, ok := handlers(after, "home.tail.example", 443)["/grafana"]; !ok || handlers(after, "home.tail.example", 8080)["/"].Proxy == "" {
		t.Fatalf("unshare touched other routes: %+v", after.Serve)
	}
	if _, err := os.Stat(l.record); !os.IsNotExist(err) {
		t.Fatal("the record is still there")
	}
}

func TestUnshareLeavesARouteSomeoneElseReplaced(t *testing.T) {
	l := newShareLab(t, tailscaletest.State{Status: tailscaletest.Running("home", "tail.example", true)})
	if _, err := l.share(); err != nil {
		t.Fatal(err)
	}
	st := l.fake.Get()
	st.Serve.Web["home.tail.example:443"].Handlers["/"] = tailscaletest.Handler{Proxy: "http://127.0.0.1:3000"}
	l.fake.Set(st)
	l.clearCalls(t)
	if _, err := l.unshare(); err != nil {
		t.Fatal(err)
	}
	if len(l.changes()) != 0 || handlers(l.fake.Get(), "home.tail.example", 443)["/"].Proxy != "http://127.0.0.1:3000" {
		t.Fatalf("changes %q", l.changes())
	}
}

func TestUnshareWhileTailscaleIsDownFinishesOnceItIsBack(t *testing.T) {
	l := newShareLab(t, tailscaletest.State{Status: tailscaletest.Running("home", "tail.example", true)})
	if _, err := l.share(); err != nil {
		t.Fatal(err)
	}
	up := l.fake.Get()
	down := up
	down.ServeFail = &tailscaletest.Fail{Stderr: "failed to connect to local tailscaled; it doesn't appear to be running"}
	l.fake.Set(down)
	_, err := l.unshare()
	shareRefused(t, err, management.TailscaleProblemNotRunning, http.StatusConflict)
	l.m.Check(context.Background())
	if l.m.currentShare().State != management.ShareTrouble || l.endedShares() != 0 {
		t.Fatalf("share %+v, its connections ended %d times while the route stays", l.m.currentShare(), l.endedShares())
	}
	l.fake.Set(up)
	l.m.Check(context.Background())
	if l.m.currentShare().State != management.ShareOff || len(handlers(l.fake.Get(), "home.tail.example", 443)) != 0 {
		t.Fatalf("share %+v, serve %+v", l.m.currentShare(), l.fake.Get().Serve)
	}
	if l.endedShares() != 1 {
		t.Fatalf("finishing the unshare ended the share's connections %d times, want once", l.endedShares())
	}
	if _, err := os.Stat(l.record); !os.IsNotExist(err) {
		t.Fatal("the record is still there")
	}
}

func TestCheckPutsAMissingShareBackAndLeavesAWorkingOneAlone(t *testing.T) {
	l := newShareLab(t, tailscaletest.State{Status: tailscaletest.Running("home", "tail.example", true)})
	if _, err := l.share(); err != nil {
		t.Fatal(err)
	}
	l.clearCalls(t)
	l.m.Check(context.Background())
	if len(l.changes()) != 0 || l.m.currentShare().State != management.ShareOn {
		t.Fatalf("a working share was changed: %q", l.changes())
	}

	st := l.fake.Get()
	st.Serve = tailscaletest.ServeConfig{}
	l.fake.Set(st)
	l.m.Check(context.Background())
	if h := handlers(l.fake.Get(), "home.tail.example", 443); h["/"].Proxy != coreTarget {
		t.Fatalf("not put back: %+v", l.fake.Get().Serve)
	}
	if !slices.ContainsFunc(l.logs, func(s string) bool { return strings.Contains(s, "was gone; pluxy put it back") }) {
		t.Fatalf("logs %q", l.logs)
	}

	l.mu.Lock()
	l.listen = "127.0.0.1:7600"
	l.mu.Unlock()
	l.m.Check(context.Background())
	if h := handlers(l.fake.Get(), "home.tail.example", 443); h["/"].Proxy != "http://127.0.0.1:7600" || l.m.currentShare().Target != "http://127.0.0.1:7600" {
		t.Fatalf("not moved to core's new address: %+v", h)
	}
}

func TestCheckNeverTakesAPortBackAndStepsOffFunnel(t *testing.T) {
	l := newShareLab(t, tailscaletest.State{Status: tailscaletest.Running("home", "tail.example", true)})
	if _, err := l.share(); err != nil {
		t.Fatal(err)
	}
	st := l.fake.Get()
	st.Serve.Web["home.tail.example:443"].Handlers["/"] = tailscaletest.Handler{Proxy: "http://127.0.0.1:3000"}
	l.fake.Set(st)
	l.clearCalls(t)
	l.m.Check(context.Background())
	if len(l.changes()) != 0 || l.m.currentShare().Problem == nil || l.m.currentShare().Problem.Code != management.TailscaleProblemPortTaken {
		t.Fatalf("changes %q share %+v", l.changes(), l.m.currentShare())
	}

	l = newShareLab(t, tailscaletest.State{Status: tailscaletest.Running("home", "tail.example", true)})
	if _, err := l.share(); err != nil {
		t.Fatal(err)
	}
	st = l.fake.Get()
	st.Serve.AllowFunnel = map[string]bool{"home.tail.example:443": true}
	l.fake.Set(st)
	l.m.Check(context.Background())
	if len(handlers(l.fake.Get(), "home.tail.example", 443)) != 0 || l.m.currentShare().Problem == nil || l.m.currentShare().Problem.Code != management.TailscaleProblemFunnelOn {
		t.Fatalf("serve %+v share %+v", l.fake.Get().Serve, l.m.currentShare())
	}
	l.clearCalls(t)
	l.m.Check(context.Background())
	if len(l.changes()) != 0 {
		t.Fatalf("put pluxy back on a Funnel port: %q", l.changes())
	}
	for _, c := range l.fake.Calls() {
		if slices.Contains(c, "funnel") {
			t.Fatalf("ran %q", c)
		}
	}
}

func TestStatusGivesTheShareAndItsAddressFirst(t *testing.T) {
	l := newShareLab(t, tailscaletest.State{Status: tailscaletest.Running("home", "tail.example", true)})
	before := network.StatusOf(context.Background(), l.m)
	if before.Share == nil || before.Share.State != management.ShareOff || len(before.Addresses) != 0 {
		t.Fatalf("before sharing: share %+v addresses %+v", before.Share, before.Addresses)
	}
	if _, err := l.share(); err != nil {
		t.Fatal(err)
	}
	after := network.StatusOf(context.Background(), l.m)
	want := management.NetworkAddress{URL: "https://home.tail.example", Kind: management.AddressTailnet}
	if after.Share == nil || after.Share.State != management.ShareOn || after.Share.URL != want.URL || len(after.Addresses) == 0 || after.Addresses[0] != want {
		t.Fatalf("after sharing: share %+v addresses %+v", after.Share, after.Addresses)
	}
}

func TestTargetIsALoopbackAddressTailscaleForwardsTo(t *testing.T) {
	for _, tc := range []struct {
		listen    string
		tls, dual bool
		want      string
	}{
		{"127.0.0.1:7589", false, true, "http://127.0.0.1:7589"},
		{"0.0.0.0:7589", false, true, "http://127.0.0.1:7589"},
		{":7589", false, true, "http://127.0.0.1:7589"},
		{"[::]:7589", false, true, "http://127.0.0.1:7589"},
		{"[::]:7589", false, false, "http://localhost:7589"},
		{"[::1]:7589", true, true, "https+insecure://localhost:7589"},
		{"localhost:7589", false, true, "http://localhost:7589"},
	} {
		if got, p := Target(tc.listen, tc.tls, tc.dual); p != nil || got != tc.want {
			t.Errorf("Target(%q, tls %v, dual stack %v) = %q, %+v; want %q", tc.listen, tc.tls, tc.dual, got, p, tc.want)
		}
	}
	for _, tc := range []struct{ listen, fix string }{
		{"192.168.1.5:8400", "pluxy settings set listen=127.0.0.1:8400"},
		{"[fd7a:115c:a1e0::1]:8400", "pluxy settings set listen=127.0.0.1:8400"},
		{"127.0.0.2:8400", "pluxy settings set listen=127.0.0.1:8400"},
		{"127.0.0.1:0", "give core an address with a port"},
	} {
		got, p := Target(tc.listen, false, true)
		if p == nil || p.Code != management.TailscaleProblemUnshareable || !strings.Contains(p.Fix, tc.fix) {
			t.Errorf("Target(%q) = %q, %+v; want unshareable with the fix %q", tc.listen, got, p, tc.fix)
		}
	}
}

func TestShareRefusesAnAddressTailscaleCannotForwardTo(t *testing.T) {
	l := newShareLab(t, tailscaletest.State{Status: tailscaletest.Running("home", "tail.example", true)})
	l.listen = "192.168.1.5:7589"
	_, err := l.share()
	shareRefused(t, err, management.TailscaleProblemUnshareable, http.StatusConflict)
	if len(l.changes()) != 0 {
		t.Fatalf("a share pluxy cannot forward ran %q", l.changes())
	}
}

func TestTheShareAddressIsOfferedOnlyWhileTailscaleRuns(t *testing.T) {
	l := newShareLab(t, tailscaletest.State{Status: tailscaletest.Running("home", "tail.example", true)})
	if _, err := l.share(); err != nil {
		t.Fatal(err)
	}
	st := l.fake.Get()
	st.Status.BackendState = "Stopped"
	l.fake.Set(st)
	s := network.StatusOf(context.Background(), l.m)
	if s.State != management.TailscaleStopped || len(s.Addresses) != 0 {
		t.Fatalf("with Tailscale stopped: state %s addresses %+v", s.State, s.Addresses)
	}
	l.m.Check(context.Background())
	if sh := l.m.currentShare(); sh.State != management.ShareTrouble || sh.Problem == nil || sh.Problem.Code != management.TailscaleProblemStopped {
		t.Fatalf("share with Tailscale stopped: %+v", sh)
	}
	if d := (network.Methods{l.m}).ForDevices(context.Background(), 0); d.Reachable || len(d.Addresses) != 0 {
		t.Fatalf("devices are given %+v while Tailscale is stopped", d.Addresses)
	}
}

func TestCheckFollowsARenamedMachine(t *testing.T) {
	l := newShareLab(t, tailscaletest.State{Status: tailscaletest.Running("home", "tail.example", true)})
	if _, err := l.share(); err != nil {
		t.Fatal(err)
	}
	st := l.fake.Get()
	st.Status.Self.DNSName = "studio.tail.example."
	l.fake.Set(st)
	l.m.Check(context.Background())
	if sh := l.m.currentShare(); sh.State != management.ShareOn || sh.URL != "https://studio.tail.example" {
		t.Fatalf("share after the rename: %+v", sh)
	}
	if got := handlers(l.fake.Get(), "studio.tail.example", 443)["/"].Proxy; got != coreTarget {
		t.Fatalf("Tailscale serves %q under the new name, which is the one it answers to; want %q", got, coreTarget)
	}
	if again := l.method().currentShare(); again.URL != "https://studio.tail.example" {
		t.Fatalf("a restarted core reads the share as %+v", again)
	}
	s := network.StatusOf(context.Background(), l.m)
	if len(s.Addresses) == 0 || s.Addresses[0].URL != "https://studio.tail.example" {
		t.Fatalf("addresses %+v", s.Addresses)
	}
}

func (l *shareLab) withProgram(program string) {
	l.m = NewMethod(Options{Getenv: envWith(program), Listen: l.m.listen, ShareFile: l.record, ShareEnded: l.m.ended, Logf: l.m.logf})
}

func TestUnshareForgetsTheShareOnceTailscaleIsUninstalled(t *testing.T) {
	l := newShareLab(t, tailscaletest.State{Status: tailscaletest.Running("home", "tail.example", true)})
	if _, err := l.share(); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", t.TempDir())
	was := installPlaces
	installPlaces = func(string, func(string) string) []string { return nil }
	t.Cleanup(func() { installPlaces = was })
	l.withProgram("")
	out, err := l.unshare()
	if err != nil || out.State != management.ShareOff {
		t.Fatalf("unshare with Tailscale gone: %v %+v", err, out)
	}
	if _, err := os.Stat(l.record); !os.IsNotExist(err) {
		t.Fatal("the record is still there")
	}
	if l.endedShares() != 0 {
		t.Fatalf("forgetting a share whose route Tailscale took with it ended its connections %d times", l.endedShares())
	}
}

func TestUnshareKeepsTheShareWhilePluxyTailscaleNamesAProgramThatIsNotThere(t *testing.T) {
	l := newShareLab(t, tailscaletest.State{Status: tailscaletest.Running("home", "tail.example", true)})
	if _, err := l.share(); err != nil {
		t.Fatal(err)
	}
	l.withProgram(l.fake.Program + ".moved")
	_, err := l.unshare()
	shareRefused(t, err, management.TailscaleProblemNotInstalled, http.StatusConflict)
	if _, err := os.Stat(l.record); err != nil {
		t.Fatalf("unshare forgot the share while Tailscale still serves it: %v", err)
	}
	l.withProgram(l.fake.Program)
	if _, err := l.unshare(); err != nil {
		t.Fatal(err)
	}
	if got := handlers(l.fake.Get(), "home.tail.example", 443); len(got) != 0 {
		t.Fatalf("Tailscale still serves %+v after unshare with the right program", got)
	}
}

func TestARouteThatWasThereBeforeTheShareStaysAfterUnshare(t *testing.T) {
	theirs := web("home.tail.example", 443, true, map[string]tailscaletest.Handler{"/": {Proxy: coreTarget}})
	l := newShareLab(t, tailscaletest.State{Status: tailscaletest.Running("home", "tail.example", true), Serve: theirs})
	st, err := l.share()
	if err != nil || st.State != management.ShareOn || st.URL != "https://home.tail.example" || len(l.changes()) != 0 {
		t.Fatalf("share over an existing route: %v %+v changes %q", err, st, l.changes())
	}
	if _, err := l.unshare(); err != nil {
		t.Fatal(err)
	}
	if len(l.changes()) != 0 || handlers(l.fake.Get(), "home.tail.example", 443)["/"].Proxy != coreTarget {
		t.Fatalf("unshare removed a route pluxy did not make: changes %q", l.changes())
	}
	if l.endedShares() != 0 {
		t.Fatalf("unshare ended the connections of a route that stays %d times", l.endedShares())
	}

	l.clearCalls(t)
	if _, err := l.share(); err != nil {
		t.Fatal(err)
	}
	cleared := l.fake.Get()
	cleared.Serve = tailscaletest.ServeConfig{}
	l.fake.Set(cleared)
	l.m.Check(context.Background())
	if _, err := l.unshare(); err != nil {
		t.Fatal(err)
	}
	if len(handlers(l.fake.Get(), "home.tail.example", 443)) != 0 {
		t.Fatalf("a route pluxy put back itself stayed after unshare: %+v", l.fake.Get().Serve)
	}
	if l.endedShares() != 1 {
		t.Fatalf("removing the route ended its connections %d times, want once", l.endedShares())
	}
}

func TestARouteThatWasThereBeforeTheShareBecomesPluxysOnceCoreMoves(t *testing.T) {
	theirs := web("home.tail.example", 443, true, map[string]tailscaletest.Handler{"/": {Proxy: coreTarget}})
	l := newShareLab(t, tailscaletest.State{Status: tailscaletest.Running("home", "tail.example", true), Serve: theirs})
	if _, err := l.share(); err != nil {
		t.Fatal(err)
	}
	l.mu.Lock()
	l.listen = "127.0.0.1:7590"
	l.mu.Unlock()
	l.m.Check(context.Background())
	if got := handlers(l.fake.Get(), "home.tail.example", 443)["/"].Proxy; got != "http://127.0.0.1:7590" {
		t.Fatalf("after core moved, the route forwards to %q", got)
	}
	said := false
	for _, line := range l.logs {
		said = said || strings.Contains(line, "was there before pluxy shared core") && strings.Contains(line, "counts it as its own")
	}
	if !said {
		t.Fatalf("core took over a route it did not set up without saying so: %q", l.logs)
	}
	if _, err := l.unshare(); err != nil {
		t.Fatal(err)
	}
	if got := handlers(l.fake.Get(), "home.tail.example", 443); len(got) != 0 {
		t.Fatalf("unshare left the route pluxy took over: %+v", got)
	}
}

func TestShareTakesNoOptionsItDoesNotKnow(t *testing.T) {
	l := newShareLab(t, tailscaletest.State{Status: tailscaletest.Running("home", "tail.example", true)})
	err := l.m.Share(context.Background(), json.RawMessage(`{"token":"x"}`))
	shareRefused(t, err, management.TailscaleProblemInvalidOptions, http.StatusBadRequest)
	if len(l.fake.Calls()) != 0 {
		t.Fatalf("a share with unknown options ran tailscale %q", l.fake.Calls())
	}
	if err := l.m.Share(context.Background(), json.RawMessage(`{}`)); err != nil {
		t.Fatalf("share with no options: %v", err)
	}
}

func TestAShareSaysWhereDevicesShowWhenCoreCannotSeeThroughTailscaleServe(t *testing.T) {
	l := newShareLab(t, tailscaletest.State{Status: tailscaletest.Running("home", "tail.example", true)})
	if _, err := l.share(); err != nil {
		t.Fatal(err)
	}
	hasNote := func() bool {
		return slices.ContainsFunc(network.StatusOf(context.Background(), l.m).Notes, func(p management.NetworkProblem) bool {
			return p.Code == management.TailscaleProblemDevicesAtLoopback
		})
	}
	was := seesDevicesBehindServe
	t.Cleanup(func() { seesDevicesBehindServe = was })
	var asked []string
	seesDevicesBehindServe = func(_ context.Context, program string) bool { asked = append(asked, program); return false }
	if !hasNote() {
		t.Fatal("no note that devices show at 127.0.0.1 where core cannot see through tailscale serve")
	}
	if len(asked) == 0 || asked[len(asked)-1] != l.fake.Program {
		t.Fatalf("asked about %q, want the tailscale core runs, %s", asked, l.fake.Program)
	}
	seesDevicesBehindServe = func(context.Context, string) bool { return true }
	if hasNote() {
		t.Fatal("the note shows where core sees each device's tailnet address")
	}
}

func TestDeviceAddressesReuseARecentReading(t *testing.T) {
	l := newShareLab(t, tailscaletest.State{Status: tailscaletest.Running("home", "tail.example", true)})
	statusRuns := func() int {
		n := 0
		for _, c := range l.fake.Calls() {
			if slices.Equal(c, []string{"status", "--json"}) {
				n++
			}
		}
		return n
	}
	ms := network.Methods{l.m}
	ms.ForDevices(context.Background(), time.Minute)
	ms.ForDevices(context.Background(), time.Minute)
	if n := statusRuns(); n != 1 {
		t.Fatalf("two device address lists within a minute ran tailscale status %d times", n)
	}
	network.StatusOf(context.Background(), l.m)
	if n := statusRuns(); n != 2 {
		t.Fatalf("GET /network reused a reading: tailscale status ran %d times", n)
	}
}

func TestMoveKeepsTheEarlierShareWhenRemovalFails(t *testing.T) {
	const host = "home.tail.example"
	l := newShareLab(t, tailscaletest.State{Status: tailscaletest.Running("home", "tail.example", false)})
	first, err := l.share()
	if err != nil {
		t.Fatal(err)
	}

	st := l.fake.Get()
	st.Status = tailscaletest.Running("home", "tail.example", true)
	st.Serve.TCP["443"] = tailscaletest.TCP{HTTPS: true}
	st.Serve.Web[host+":443"] = tailscaletest.Web{Handlers: map[string]tailscaletest.Handler{"/": {Proxy: coreTarget}}}
	st.WriteFail = &tailscaletest.Fail{Stderr: "error: cannot remove the earlier route"}
	l.fake.Set(st)
	l.clearCalls(t)
	got, err := l.share()
	if want := [][]string{{"serve", "--http=80", "--set-path=/", "off"}}; !slices.EqualFunc(l.changes(), want, slices.Equal) {
		t.Fatalf("changes %q; want %q", l.changes(), want)
	}
	l.m = l.method()
	if saved, ok := l.m.Shared(); !ok || saved.URL != first.URL || saved.Adopted {
		t.Errorf("earlier share after restart: %+v, present %v", saved, ok)
	}
	shareRefused(t, err, management.TailscaleProblemFailed, http.StatusBadGateway)
	if got.State != management.ShareTrouble || got.Problem == nil || got.Problem.Code != management.TailscaleProblemFailed || got.URL != first.URL {
		t.Fatalf("share after failed move: %+v", got)
	}

	st = l.fake.Get()
	st.WriteFail = nil
	l.fake.Set(st)
	if _, err := l.unshare(); err != nil {
		t.Fatal(err)
	}
	after := l.fake.Get()
	if len(handlers(after, host, 80)) != 0 || handlers(after, host, 443)["/"].Proxy != coreTarget || l.endedShares() != 1 {
		t.Fatalf("unshare after restart: %+v, ended %d times", after.Serve, l.endedShares())
	}
}

func TestMoveRetriesRemovalOnlyIfTheEarlierRouteIsStillOurs(t *testing.T) {
	const host = "home.tail.example"
	for _, tc := range []struct {
		name, replacement string
	}{
		{"still ours", ""},
		{"someone changed the target", "http://127.0.0.1:3000"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			l := newShareLab(t, tailscaletest.State{Status: tailscaletest.Running("home", "tail.example", true)})
			if _, err := l.share(); err != nil {
				t.Fatal(err)
			}
			st := l.fake.Get()
			st.Status = tailscaletest.Running("home", "tail.example", false)
			st.RemoveFail = &tailscaletest.Fail{Stderr: "failed to connect to local tailscaled"}
			l.fake.Set(st)
			l.clearCalls(t)
			_, err := l.share()
			shareRefused(t, err, management.TailscaleProblemNotRunning, http.StatusConflict)
			off := []string{"serve", "--https=443", "--set-path=/", "off"}
			if !slices.EqualFunc(l.changes(), [][]string{{"serve", "--bg", "--http=80", coreTarget}, off}, slices.Equal) {
				t.Fatalf("changes while removal failed: %q", l.changes())
			}

			l.m = l.method()
			st = l.fake.Get()
			st.RemoveFail = nil
			if tc.replacement != "" {
				st.Serve.Web[host+":443"].Handlers["/"] = tailscaletest.Handler{Proxy: tc.replacement}
			}
			l.fake.Set(st)
			l.clearCalls(t)
			got, err := l.share()
			if err != nil || got.State != management.ShareOn || got.URL != "http://home.tail.example:80" {
				t.Fatalf("retry: %v %+v", err, got)
			}
			var want [][]string
			if tc.replacement == "" {
				want = [][]string{off}
			}
			if !slices.EqualFunc(l.changes(), want, slices.Equal) {
				t.Fatalf("retry changes %q; want %q", l.changes(), want)
			}
			if _, err := l.unshare(); err != nil {
				t.Fatal(err)
			}
			after := l.fake.Get()
			if len(handlers(after, host, 80)) != 0 || handlers(after, host, 443)["/"].Proxy != tc.replacement {
				t.Fatalf("routes after unshare: %+v", after.Serve)
			}
		})
	}
}

func TestMoveLeavesTheWorkingShareWhenCreationFails(t *testing.T) {
	const host = "home.tail.example"
	l := newShareLab(t, tailscaletest.State{Status: tailscaletest.Running("home", "tail.example", true)})
	first, err := l.share()
	if err != nil {
		t.Fatal(err)
	}
	st := l.fake.Get()
	st.Status = tailscaletest.Running("home", "tail.example", false)
	st.WriteFail = &tailscaletest.Fail{Stderr: "error: cannot create replacement"}
	l.fake.Set(st)
	l.clearCalls(t)
	_, err = l.share()
	shareRefused(t, err, management.TailscaleProblemFailed, http.StatusBadGateway)
	if want := [][]string{{"serve", "--bg", "--http=80", coreTarget}}; !slices.EqualFunc(l.changes(), want, slices.Equal) {
		t.Fatalf("failed move changed the earlier share: %q", l.changes())
	}
	st = l.fake.Get()
	st.WriteFail = nil
	l.fake.Set(st)
	l.m = l.method()
	l.m.Check(t.Context())
	if got := l.m.currentShare(); got.State != management.ShareOn || got.URL != first.URL || handlers(l.fake.Get(), host, 443)["/"].Proxy != coreTarget {
		t.Fatalf("share after restart: %+v, served %+v", got, l.fake.Get().Serve)
	}
}

func TestInterruptedMoveKeepsBothRoutesAccountedFor(t *testing.T) {
	const host = "home.tail.example"
	for _, tc := range []struct {
		name        string
		check       bool
		replacement string
	}{
		{"unshare", false, ""},
		{"unshare leaves replaced destination", false, "http://127.0.0.1:3000"},
		{"finish on restart", true, ""},
		{"keep original if destination replaced", true, "http://127.0.0.1:3000"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			l := newShareLab(t, tailscaletest.State{Status: tailscaletest.Running("home", "tail.example", false)})
			first, err := l.share()
			if err != nil {
				t.Fatal(err)
			}
			st := l.fake.Get()
			st.Status = tailscaletest.Running("home", "tail.example", true)
			st.ReadsFailAfterWrite = &tailscaletest.Fail{Stderr: "error: cannot verify replacement"}
			l.fake.Set(st)
			_, err = l.share()
			shareRefused(t, err, management.TailscaleProblemFailed, http.StatusBadGateway)
			st = l.fake.Get()
			if handlers(st, host, 80)["/"].Proxy != coreTarget || handlers(st, host, 443)["/"].Proxy != coreTarget {
				t.Fatalf("routes before verification: %+v", st.Serve)
			}
			st.ServeFail = nil
			if tc.replacement != "" {
				st.Serve.Web[host+":443"].Handlers["/"] = tailscaletest.Handler{Proxy: tc.replacement}
			}
			l.fake.Set(st)
			l.m = l.method()
			if tc.check {
				l.m.Check(t.Context())
				url := "https://" + host
				if tc.replacement != "" {
					url = first.URL
				}
				if got := l.m.currentShare(); got.State != management.ShareOn || got.URL != url {
					t.Fatalf("after check: %+v, want %s", got, url)
				}
				if len(l.fake.Get().Serve.Web) != 1 && tc.replacement == "" {
					t.Fatalf("check left both routes: %+v", l.fake.Get().Serve)
				}
			}
			if _, err := l.unshare(); err != nil {
				t.Fatal(err)
			}
			after := l.fake.Get()
			if len(handlers(after, host, 80)) != 0 || handlers(after, host, 443)["/"].Proxy != tc.replacement {
				t.Fatalf("routes after restart and unshare: %+v", after.Serve)
			}
		})
	}
}

func TestShareWaitsForTheOriginalMachine(t *testing.T) {
	const home = "home.tail.example"
	for _, pending := range []bool{false, true} {
		for _, tc := range []string{"no DNS name", "no node ID", "different profile", "different ID at same address"} {
			t.Run(fmt.Sprintf("pending=%t/%s", pending, tc), func(t *testing.T) {
				l := newShareLab(t, tailscaletest.State{Status: tailscaletest.Running("home", "tail.example", false)})
				first, err := l.share()
				if err != nil {
					t.Fatal(err)
				}
				if pending {
					st := l.fake.Get()
					st.Status = tailscaletest.Running("home", "tail.example", true)
					st.ReadsFailAfterWrite = &tailscaletest.Fail{Stderr: "error: cannot verify replacement"}
					l.fake.Set(st)
					if _, err := l.share(); err == nil {
						t.Fatal("expected an interrupted move")
					}
				}
				original := l.fake.Get()
				original.ServeFail = nil
				st := l.fake.Get()
				st.ServeFail = nil
				switch tc {
				case "no DNS name":
					st.Status.Self.DNSName = ""
				case "no node ID":
					st.Status.Self.ID = ""
				case "different profile":
					st.Status = tailscaletest.Running("work", "other.example", true)
					st.Serve = web("work.other.example", 80, false, map[string]tailscaletest.Handler{"/": {Proxy: coreTarget}})
					st.Serve.TCP["443"] = tailscaletest.TCP{HTTPS: true}
					st.Serve.Web["work.other.example:443"] = tailscaletest.Web{Handlers: map[string]tailscaletest.Handler{"/": {Proxy: coreTarget}}}
				case "different ID at same address":
					st.Status.Self.ID = "other"
				}
				l.fake.Set(st)
				l.clearCalls(t)
				l.m = l.method()
				l.m.Check(t.Context())
				if got := l.m.currentShare(); got.State != management.ShareTrouble || got.Problem == nil {
					t.Errorf("check: %+v", got)
				}
				if _, err := l.share(); err == nil {
					t.Error("share accepted another machine")
				}
				if _, err := l.unshare(); err == nil {
					t.Error("unshare forgot the original machine")
				}
				if got := l.changes(); len(got) != 0 {
					t.Errorf("changed routes without identifying the original machine: %q", got)
				}
				l.m = l.method()
				if sh, ok := l.m.Shared(); !ok || sh.URL != first.URL {
					t.Fatalf("lost earlier share: %+v, present %v", sh, ok)
				}
				l.fake.Set(original)
				l.m.Check(t.Context())
				after := l.fake.Get()
				if len(handlers(after, home, 80)) != 0 || len(handlers(after, home, 443)) != 0 || l.m.currentShare().State != management.ShareOff {
					t.Errorf("unshare on original machine: %+v", after.Serve)
				}
			})
		}
	}
}

func TestUnshareWithAnOlderTailscaleOrMagicDNSOff(t *testing.T) {
	for _, older := range []bool{false, true} {
		t.Run(fmt.Sprintf("no_node_id=%t", older), func(t *testing.T) {
			status := tailscaletest.Running("home", "tail.example", true)
			if older {
				status.Self.ID = ""
			}
			l := newShareLab(t, tailscaletest.State{Status: status})
			if _, err := l.share(); err != nil {
				t.Fatal(err)
			}
			l.m = l.method()
			l.clearCalls(t)
			st := l.fake.Get()
			if older {
				st.Status.Self.DNSName = "another.tail.example."
				l.fake.Set(st)
				l.m.Check(t.Context())
				if len(l.changes()) != 0 || l.m.currentShare().State != management.ShareTrouble {
					t.Fatalf("followed a different name without a node ID: %q", l.changes())
				}
				st.Status.Self.DNSName = "home.tail.example."
			} else {
				st.Status.CurrentTailnet.MagicDNSEnabled = false
			}
			l.fake.Set(st)
			if _, err := l.unshare(); err != nil {
				t.Fatal(err)
			}
			if len(l.fake.Get().Serve.Web) != 0 {
				t.Fatalf("left routes: %+v", l.fake.Get().Serve)
			}
		})
	}
}
