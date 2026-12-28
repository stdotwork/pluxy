package e2e

import (
	"encoding/json"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/internal/tailscale/tailscaletest"
	"github.com/stdotwork/pluxy/internal/testenv"
	mgmt "github.com/stdotwork/pluxy/management"
)

type networkCore struct {
	linkCore
	fake    *tailscaletest.Fake
	path    string
	coreEnv []string
	stop    func()
}

func startNetworkCore(t *testing.T, st tailscaletest.State, program string) networkCore {
	t.Helper()
	return startNetworkCoreOn(t, st, program, "127.0.0.1:0")
}

func startNetworkCoreOn(t *testing.T, st tailscaletest.State, program, listen string) networkCore {
	t.Helper()
	fake := tailscaletest.NewAt(t, filepath.Join(binDir, testenv.Exe("testtailscale")), st)
	if program == "" {
		program = fake.Program
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	b, _ := json.Marshal(map[string]any{"listen": listen, "client_keys": []string{clientKey}, "management_key": managementKeyHash})
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatal(err)
	}
	env := append(os.Environ(), testHomeEnv(t.TempDir())...)
	env = append(env, "PLUXY_TAILSCALE="+program, tailscaletest.StateEnv+"="+fake.State)
	c := networkCore{fake: fake, path: path, coreEnv: env, linkCore: linkCore{state: filepath.Join(dir, "state")}}
	c.start(t)
	return c
}

func (c *networkCore) start(t *testing.T) {
	t.Helper()
	base, _, stop, err := startCoreEnv(t, c.coreEnv, filepath.Join(binDir, "pluxy"), "-config", c.path)
	if err != nil {
		t.Fatal(err)
	}
	c.base, c.stop = base, stop
	c.env = []string{"PLUXY_URL=" + base, "PLUXY_MANAGEMENT_KEY=" + managementKey}
}

func (c networkCore) onlyRead(t *testing.T) {
	t.Helper()
	calls := c.fake.Calls()
	if len(calls) == 0 {
		t.Fatal("core never ran the tailscale program")
	}
	for _, call := range calls {
		if !slices.Equal(call, []string{"status", "--json"}) && !slices.Equal(call, []string{"serve", "status", "--json"}) {
			t.Fatalf("reading Tailscale ran tailscale %s", strings.Join(call, " "))
		}
	}
}

func methodOf(t *testing.T, s mgmt.NetworkStatus, id string) mgmt.NetworkMethod {
	t.Helper()
	for _, m := range s.Methods {
		if m.ID == id {
			return m
		}
	}
	t.Fatalf("no %s method in %+v", id, s.Methods)
	return mgmt.NetworkMethod{}
}

func TestNetworkStatusShowsEachMethodThroughCLIAndAPI(t *testing.T) {
	t.Parallel()
	st := tailscaletest.Running("home", "tail.example", false).WithPeer("laptop", "macOS", true, "100.64.0.2")
	c := startNetworkCore(t, tailscaletest.State{Status: st, Serve: tailscaletest.ServeConfig{
		TCP: map[string]tailscaletest.TCP{"8080": {HTTP: true}},
		Web: map[string]tailscaletest.Web{"home.tail.example:8080": {Handlers: map[string]tailscaletest.Handler{"/": {Proxy: "http://127.0.0.1:3000"}}}},
	}}, "")

	r := c.cli(t, "network")
	if r.code != 0 {
		t.Fatalf("pluxy network: %+v", r)
	}
	for _, want := range []string{"Local network: loopback, core listens on 127.0.0.1:", "Tailscale: running (version 1.104.7-fake)", "tailnet: tail.example, MagicDNS on, HTTPS certificates off",
		"this computer: home (home.tail.example) 100.64.0.1", "8080", "http://127.0.0.1:3000", "other machines Tailscale sees:", "laptop.tail.example, 100.64.0.2"} {
		if !strings.Contains(r.stdout, want) {
			t.Fatalf("stdout lacks %q:\n%s", want, r.stdout)
		}
	}
	for _, want := range []string{"warning: Local network: pluxy listens only on this computer", "to fix: open it to other computers in Settings, Access, or run pluxy settings set listen=0.0.0.0:",
		"note: Tailscale: HTTPS certificates are off", "to fix: to share over https"} {
		if !strings.Contains(r.stderr, want) {
			t.Fatalf("stderr lacks %q:\n%s", want, r.stderr)
		}
	}
	if strings.Contains(r.stderr, "warning: Tailscale") {
		t.Fatalf("stderr warns about Tailscale:\n%s", r.stderr)
	}

	r = c.cli(t, "network", "status", "--json")
	var s mgmt.NetworkStatus
	if r.code != 0 || json.Unmarshal([]byte(r.stdout), &s) != nil {
		t.Fatalf("pluxy network status --json: %+v", r)
	}
	if len(s.Methods) != 2 || s.Methods[0].ID != mgmt.NetworkLocal || s.Methods[1].ID != mgmt.NetworkTailscale {
		t.Fatalf("methods %+v", s.Methods)
	}
	local := methodOf(t, s, mgmt.NetworkLocal)
	if local.State != mgmt.LocalLoopback || local.Problem == nil || local.Problem.Code != mgmt.LocalLoopback || len(local.Addresses) != 0 {
		t.Fatalf("local %+v", local)
	}
	ts := methodOf(t, s, mgmt.NetworkTailscale)
	var d mgmt.TailscaleDetail
	if ts.State != mgmt.TailscaleRunning || json.Unmarshal(ts.Detail, &d) != nil || d.Self == nil || d.Self.DNSName != "home.tail.example" || len(ts.Peers) != 1 || len(d.Serve) != 1 || d.Serve[0].Port != 8080 {
		t.Fatalf("tailscale %+v detail %+v", ts, d)
	}

	req, _ := http.NewRequest(http.MethodGet, c.base+"/v0/management/network", nil)
	req.Header.Set("Authorization", "Bearer "+managementKey)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), `"magic_dns":true`) || !strings.Contains(string(body), `"id":"local"`) {
		t.Fatalf("GET /network: %d %s", resp.StatusCode, body)
	}
	resp, err = http.Get(c.base + "/v0/management/network")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("GET /network without a key: %d", resp.StatusCode)
	}
	c.onlyRead(t)
}

func TestNetworkStatusSaysCoreListensOnEveryAddressAsConfigured(t *testing.T) {
	c := startNetworkCoreOn(t, tailscaletest.State{Status: tailscaletest.Running("home", "tail.example", true)}, "", "0.0.0.0:0")
	var s mgmt.NetworkStatus
	r := c.cli(t, "network", "status", "--json")
	if r.code != 0 || json.Unmarshal([]byte(r.stdout), &s) != nil {
		t.Fatalf("pluxy network status --json: %+v", r)
	}
	var d mgmt.LocalDetail
	local := methodOf(t, s, mgmt.NetworkLocal)
	if json.Unmarshal(local.Detail, &d) != nil || !strings.HasPrefix(d.Listen, "0.0.0.0:") || d.Listen == "0.0.0.0:0" {
		t.Fatalf("detail.listen %q, want 0.0.0.0 and the port core picked", d.Listen)
	}
	r = c.cli(t, "network")
	if r.code != 0 || !strings.Contains(r.stdout, "core listens on "+d.Listen+" over http") {
		t.Fatalf("pluxy network: %+v", r)
	}
}

func TestNetworkStatusGivesTheFixForEachTailscaleProblem(t *testing.T) {
	t.Parallel()
	missing := filepath.Join(t.TempDir(), "tailscale")
	for _, tc := range []struct {
		name, program, state, want string
		st                         tailscaletest.State
	}{
		{"not installed", missing, mgmt.TailscaleNotInstalled, "PLUXY_TAILSCALE names " + missing, tailscaletest.State{}},
		{"service stopped", "", mgmt.TailscaleNotRunning, "to fix: ",
			tailscaletest.State{StatusFail: &tailscaletest.Fail{Stderr: "failed to connect to local tailscaled; it doesn't appear to be running"}}},
		{"signed out", "", mgmt.TailscaleLoggedOut, "to fix: sign in at https://login.example/a/1",
			tailscaletest.State{Status: &tailscaletest.Status{BackendState: "NeedsLogin", AuthURL: "https://login.example/a/1"}, StatusExit: 1}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := startNetworkCore(t, tc.st, tc.program)
			r := c.cli(t, "network")
			if r.code != 0 || !strings.Contains(r.stdout, "Tailscale: "+strings.ReplaceAll(tc.state, "_", " ")) || !strings.Contains(r.stderr, "warning: Tailscale: ") || !strings.Contains(r.stderr, tc.want) {
				t.Fatalf("pluxy network: %+v", r)
			}
			r = c.cli(t, "network", "--json")
			var s mgmt.NetworkStatus
			if r.code != 0 || json.Unmarshal([]byte(r.stdout), &s) != nil {
				t.Fatalf("pluxy network --json: %+v", r)
			}
			if ts := methodOf(t, s, mgmt.NetworkTailscale); ts.State != tc.state || ts.Problem == nil || ts.Problem.Fix == "" {
				t.Fatalf("tailscale %+v", ts)
			}
		})
	}
}

func (c networkCore) served(t *testing.T, port string) string {
	t.Helper()
	return c.fake.Get().Serve.Web["home.tail.example:"+port].Handlers["/"].Proxy
}

func TestNetworkShareGivesDevicesTheTailnetAddressAndComesBackAfterARestart(t *testing.T) {
	t.Parallel()
	c := startNetworkCore(t, tailscaletest.State{Status: tailscaletest.Running("home", "tail.example", true)}, "")

	r := c.cli(t, "device", "add")
	if r.code != 0 || !strings.Contains(r.stderr, "pluxy network share tailscale") {
		t.Fatalf("pluxy device add before sharing: %+v", r)
	}

	r = c.cli(t, "network", "share", "tailscale")
	if r.code != 0 || !strings.Contains(r.stdout, "core is shared through Tailscale at https://home.tail.example (it forwards to "+c.base+")") ||
		!strings.Contains(r.stdout, "devices link with: pluxy link https://home.tail.example") {
		t.Fatalf("pluxy network share tailscale: %+v", r)
	}
	if got := c.served(t, "443"); got != c.base {
		t.Fatalf("Tailscale serves %q on 443; want %q", got, c.base)
	}

	r = c.cli(t, "network")
	if r.code != 0 || !strings.Contains(r.stdout, "core is shared at https://home.tail.example, forwarded to "+c.base+": works") ||
		!strings.Contains(r.stdout, "core's addresses through it: https://home.tail.example (tailnet)") {
		t.Fatalf("pluxy network while shared: %+v", r)
	}

	r = c.cli(t, "device", "add")
	if r.code != 0 || !strings.Contains(r.stdout, "on the device, run: pluxy link https://home.tail.example (tailnet)") || strings.Contains(r.stderr, "warning") {
		t.Fatalf("pluxy device add while shared: %+v", r)
	}
	d := c.devices(t)
	if !d.Reachable || len(d.Addresses) == 0 || d.Addresses[0] != (mgmt.HomeAddress{URL: "https://home.tail.example", Kind: mgmt.AddressTailnet}) {
		t.Fatalf("GET /devices addresses %+v", d.HomeAddresses)
	}

	c.stop()
	st := c.fake.Get()
	st.Serve = tailscaletest.ServeConfig{}
	c.fake.Set(st)
	c.start(t)
	deadline := time.Now().Add(20 * time.Second)
	for c.served(t, "443") != c.base && time.Now().Before(deadline) {
		time.Sleep(100 * time.Millisecond)
	}
	if got := c.served(t, "443"); got != c.base {
		t.Fatalf("after a restart with the route gone, Tailscale serves %q on 443; want core's new address %q", got, c.base)
	}

	r = c.cli(t, "network", "unshare", "tailscale")
	if r.code != 0 || !strings.Contains(r.stdout, "core is not shared through Tailscale") || c.served(t, "443") != "" {
		t.Fatalf("pluxy network unshare tailscale: %+v", r)
	}
	if d := c.devices(t); d.Reachable || d.Why != mgmt.WhyLoopback {
		t.Fatalf("GET /devices after unsharing: %+v", d.HomeAddresses)
	}
	for _, call := range c.fake.Calls() {
		if slices.Contains(call, "funnel") {
			t.Fatalf("core ran tailscale %s", strings.Join(call, " "))
		}
	}
}

func TestNetworkShareRefusalCarriesItsFix(t *testing.T) {
	t.Parallel()
	c := startNetworkCore(t, tailscaletest.State{Status: tailscaletest.Running("home", "tail.example", true),
		WriteFail: &tailscaletest.Fail{Stderr: "sending serve config: Access denied: serve config denied"}}, "")
	r := c.cli(t, "network", "share", "tailscale")
	if r.code != 6 || !strings.Contains(r.stderr, "lets only an administrator change what it shares") || !strings.Contains(r.stderr, "to fix: ") {
		t.Fatalf("pluxy network share tailscale: %+v", r)
	}
	r = c.cli(t, "network", "share", "tailscale", "--json")
	var body struct {
		Error mgmt.NetworkProblem `json:"error"`
	}
	if r.code != 6 || json.Unmarshal([]byte(r.stderr), &body) != nil || body.Error.Code != mgmt.TailscaleProblemNeedsOperator || body.Error.Fix == "" {
		t.Fatalf("pluxy network share tailscale --json: %+v", r)
	}
	if c.fake.Get().Serve.Web != nil {
		t.Fatal("a refused share changed what Tailscale serves")
	}
}

func TestNetworkShareNamesAMethodThatCannotShare(t *testing.T) {
	t.Parallel()
	c := startNetworkCore(t, tailscaletest.State{Status: tailscaletest.Running("home", "tail.example", true)}, "")
	for _, tc := range []struct{ method, want string }{
		{"zerotier", "no network method zerotier"},
		{"local", "Local network cannot share core"},
	} {
		r := c.cli(t, "network", "share", tc.method)
		if r.code == 0 || !strings.Contains(r.stderr, tc.want) {
			t.Fatalf("pluxy network share %s: %+v", tc.method, r)
		}
	}
	if calls := c.fake.Calls(); len(calls) != 0 {
		t.Fatalf("refusing an unknown method ran tailscale %v", calls)
	}
}

func statusRuns(f *tailscaletest.Fake) int {
	n := 0
	for _, c := range f.Calls() {
		if slices.Equal(c, []string{"status", "--json"}) {
			n++
		}
	}
	return n
}

func TestDevicesWaitAtMostTwoSecondsForTailscaleAndReuseARecentReading(t *testing.T) {
	c := startNetworkCore(t, tailscaletest.State{Status: tailscaletest.Running("home", "tail.example", true), HangMillis: 3000}, "")
	began := time.Now()
	code, body := managedJSON(t, c.base, managementKey, http.MethodGet, "/devices", nil)
	took := time.Since(began)
	var d mgmt.DevicesReply
	if code != http.StatusOK || json.Unmarshal(body, &d) != nil {
		t.Fatalf("GET /devices: %d %s", code, body)
	}
	if took > 4500*time.Millisecond {
		t.Fatalf("GET /devices took %v while Tailscale took 3 s for each command; want about 2 s", took)
	}
	if d.Reachable || d.Why != mgmt.WhyLoopback {
		t.Fatalf("GET /devices without Tailscale's answer: %+v", d.HomeAddresses)
	}

	c = startNetworkCore(t, tailscaletest.State{Status: tailscaletest.Running("home", "tail.example", true)}, "")
	before := statusRuns(c.fake)
	for range 3 {
		if code, body := managedJSON(t, c.base, managementKey, http.MethodGet, "/devices", nil); code != http.StatusOK {
			t.Fatalf("GET /devices: %d %s", code, body)
		}
	}
	if n := statusRuns(c.fake) - before; n > 1 {
		t.Fatalf("three GET /devices in a row ran tailscale status %d times; want one reading reused", n)
	}
}

func TestShareOptionsAreAJSONObjectTheMethodKnows(t *testing.T) {
	t.Parallel()
	c := startNetworkCore(t, tailscaletest.State{Status: tailscaletest.Running("home", "tail.example", true)}, "")
	for _, tc := range []struct {
		body any
		code int
	}{
		{map[string]any{"token": "x"}, http.StatusBadRequest},
		{[]int{1}, http.StatusBadRequest},
		{json.RawMessage("null"), http.StatusBadRequest},
		{map[string]any{}, http.StatusOK},
	} {
		code, body := managedJSON(t, c.base, managementKey, http.MethodPost, "/network/tailscale/share", tc.body)
		var refusal struct {
			Error mgmt.NetworkProblem `json:"error"`
		}
		if code != tc.code || (code != http.StatusOK && (json.Unmarshal(body, &refusal) != nil || refusal.Error.Code != "invalid_request" || refusal.Error.Fix == "")) {
			t.Fatalf("POST /network/tailscale/share with %v: %d %s; want %d", tc.body, code, body, tc.code)
		}
	}
	if got := c.served(t, "443"); got != c.base {
		t.Fatalf("Tailscale serves %q on 443; want %q", got, c.base)
	}
}

func TestShareForwardsToCoresLoopbackAddress(t *testing.T) {
	t.Parallel()
	for _, listen := range []string{"localhost:0", "0.0.0.0:0"} {
		t.Run(listen, func(t *testing.T) {
			c := startNetworkCoreOn(t, tailscaletest.State{Status: tailscaletest.Running("home", "tail.example", true)}, "", listen)
			if r := c.cli(t, "network", "share", "tailscale"); r.code != 0 {
				t.Fatalf("pluxy network share tailscale with core on %s: %+v", listen, r)
			}
			if got := c.served(t, "443"); !strings.HasPrefix(got, "http://127.0.0.1:") {
				t.Fatalf("with core listening on %s, Tailscale forwards to %q; want 127.0.0.1", listen, got)
			}
		})
	}
}

func TestUninstallTakesCoreOffTheTailnet(t *testing.T) {
	t.Parallel()
	down := &tailscaletest.Fail{Stderr: "failed to connect to local tailscaled; it doesn't appear to be running"}
	byHand := "tailscale serve --https=443 --set-path=/ off"
	for _, tc := range []struct {
		name               string
		running, portTaken bool
		tailscaleDown      bool
		program            string
	}{
		{name: "core running", running: true},
		{name: "core stopped"},
		{name: "core cannot start, another program holds its port", portTaken: true},
		{name: "tailscaled down, core running", running: true, tailscaleDown: true},
		{name: "tailscaled down, core stopped", tailscaleDown: true},
		{name: "PLUXY_TAILSCALE names a program that is not there", program: "/nonexistent/tailscale"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			addr := "127.0.0.1:" + strconv.Itoa(freePort(t))
			c := startNetworkCoreOn(t, tailscaletest.State{Status: tailscaletest.Running("home", "tail.example", true)}, "", addr)
			if r := c.cli(t, "network", "share", "tailscale"); r.code != 0 {
				t.Fatalf("pluxy network share tailscale: %+v", r)
			}
			shared := c.served(t, "443")
			if !tc.running {
				c.stop()
			}
			if tc.portTaken {
				l, err := net.Listen("tcp", addr)
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { l.Close() })
			}
			if tc.tailscaleDown {
				st := c.fake.Get()
				st.ServeFail = down
				c.fake.Set(st)
			}
			env := append(slices.Clone(c.coreEnv), "PATH="+t.TempDir(), "XDG_RUNTIME_DIR="+t.TempDir())
			if tc.program != "" {
				env = append(env, "PLUXY_TAILSCALE="+tc.program)
			}
			r := runCLIIn(t, t.TempDir(), env, "uninstall", "--yes", "--config", c.path)
			if tc.tailscaleDown || tc.program != "" {
				if r.code != 1 || !strings.Contains(r.stderr, "saved address https://home.tail.example") ||
					!strings.Contains(r.stderr, "pluxy uninstall --config") || strings.Contains(r.stderr, byHand) || strings.Contains(r.stderr, "still serves core") {
					t.Fatalf("pluxy uninstall that cannot remove the share: %s", r)
				}
				if c.served(t, "443") != shared {
					t.Fatalf("Tailscale serves %q on 443; want the share left as it was", c.served(t, "443"))
				}
				if _, err := os.Stat(c.path); err != nil {
					t.Fatalf("uninstall removed the config though it could not remove the share: %v", err)
				}
				return
			}
			if r.code != 0 || !strings.Contains(r.stdout, "Stopped sharing core through Tailscale") {
				t.Fatalf("pluxy uninstall: %s", r)
			}
			if got := c.served(t, "443"); got != "" {
				t.Fatalf("after pluxy uninstall, Tailscale still serves %q on 443", got)
			}
		})
	}
}

func TestUninstallKeepsARouteThatWasThereBeforeTheShare(t *testing.T) {
	t.Parallel()
	addr := "127.0.0.1:" + strconv.Itoa(freePort(t))
	theirs := tailscaletest.ServeConfig{
		TCP: map[string]tailscaletest.TCP{"443": {HTTPS: true}},
		Web: map[string]tailscaletest.Web{"home.tail.example:443": {Handlers: map[string]tailscaletest.Handler{"/": {Proxy: "http://" + addr}}}},
	}
	c := startNetworkCoreOn(t, tailscaletest.State{Status: tailscaletest.Running("home", "tail.example", true), Serve: theirs}, "", addr)
	if r := c.cli(t, "network", "share", "tailscale"); r.code != 0 {
		t.Fatalf("pluxy network share tailscale: %+v", r)
	}
	env := append(slices.Clone(c.coreEnv), "PATH="+t.TempDir(), "XDG_RUNTIME_DIR="+t.TempDir())
	r := runCLIIn(t, t.TempDir(), env, "uninstall", "--yes", "--config", c.path)
	if r.code != 0 || strings.Contains(r.stdout, "Stopped sharing") ||
		!strings.Contains(r.stdout, "Kept the Tailscale route at https://home.tail.example: it was there before pluxy shared core") {
		t.Fatalf("pluxy uninstall: %s", r)
	}
	if got := c.served(t, "443"); got != "http://"+addr {
		t.Fatalf("after pluxy uninstall, Tailscale serves %q on 443; want the route that was there before, to %s", got, addr)
	}
}

func TestNetworkShareThatFailedAfterTailscaleServedItIsStillPluxys(t *testing.T) {
	t.Parallel()
	c := startNetworkCore(t, tailscaletest.State{Status: tailscaletest.Running("home", "tail.example", true),
		ReadsFailAfterWrite: &tailscaletest.Fail{Stderr: "error: something odd"}}, "")
	r := c.cli(t, "network", "share", "tailscale")
	if r.code != 1 || c.served(t, "443") != c.base {
		t.Fatalf("pluxy network share tailscale, with Tailscale failing after it served core: %+v, serving %q", r, c.served(t, "443"))
	}
	st := c.fake.Get()
	st.ServeFail = nil
	c.fake.Set(st)
	if r := c.cli(t, "network", "share", "tailscale"); r.code != 0 {
		t.Fatalf("pluxy network share tailscale again: %+v", r)
	}
	if r := c.cli(t, "network", "unshare", "tailscale"); r.code != 0 {
		t.Fatalf("pluxy network unshare tailscale: %+v", r)
	}
	if got := c.served(t, "443"); got != "" {
		t.Fatalf("after unshare, Tailscale still serves %q on 443: pluxy took its own route for someone else's", got)
	}
}

func TestNetworkSaysCoreOnLoopbackIsStillReachedOnTheTailnetWhereTailscaleRunsInUserspaceNetworking(t *testing.T) {
	t.Parallel()
	st := tailscaletest.Running("home", "tail.example", false)
	st.TUN = false
	c := startNetworkCore(t, tailscaletest.State{Status: st}, "")
	port := c.base[strings.LastIndex(c.base, ":")+1:]

	r := c.cli(t, "network")
	if r.code != 0 {
		t.Fatalf("pluxy network: %+v", r)
	}
	for _, want := range []string{"core's addresses through it: http://home.tail.example:" + port + " (tailnet)", "http://100.64.0.1:" + port + " (tailnet)"} {
		if !strings.Contains(r.stdout, want) {
			t.Errorf("stdout lacks %q:\n%s", want, r.stdout)
		}
	}
	for _, want := range []string{"note: Tailscale: Tailscale here runs in userspace networking", "never reach the tailnet from here", "Other machines on the tailnet still reach core at this computer's tailnet addresses", "to fix: to link to a home on the tailnet from this computer, run Tailscale with its own network interface"} {
		if !strings.Contains(r.stderr, want) {
			t.Errorf("stderr lacks %q:\n%s", want, r.stderr)
		}
	}

	r = c.cli(t, "device", "add")
	if r.code != 0 || !strings.Contains(r.stdout, "pluxy link http://home.tail.example:"+port+" (tailnet)") || strings.Contains(r.stderr, "listens only on this computer") {
		t.Errorf("pluxy device add: %+v; want the tailnet address to link with, and no warning that no device can link", r)
	}
	c.onlyRead(t)
}
