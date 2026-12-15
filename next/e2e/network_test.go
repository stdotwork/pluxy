package e2e

import (
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/internal/tailscale/tailscaletest"
	"github.com/stdotwork/pluxy/next/internal/testenv"
	mgmt "github.com/stdotwork/pluxy/next/management"
)

type networkCore struct {
	linkCore
	fake    *tailscaletest.Fake
	path    string
	coreEnv []string
}

func startNetworkCore(t *testing.T, st tailscaletest.State, program string) networkCore {
	t.Helper()
	fake := tailscaletest.NewAt(t, filepath.Join(binDir, testenv.Exe("testtailscale")), st)
	if program == "" {
		program = fake.Program
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	b, _ := json.Marshal(map[string]any{"listen": "127.0.0.1:0", "client_keys": []string{clientKey}, "management_key": managementKeyHash})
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
	base, _, _, err := startCoreEnv(t, c.coreEnv, filepath.Join(binDir, "pluxy"), "-config", c.path)
	if err != nil {
		t.Fatal(err)
	}
	c.base = base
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
	for _, want := range []string{"warning: Local network: pluxy listens only on this computer", "to fix: open it to other computers in Settings, Network, or run pluxy settings set listen=0.0.0.0:",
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

func TestNetworkStatusGivesTheFixForEachTailscaleProblem(t *testing.T) {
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
