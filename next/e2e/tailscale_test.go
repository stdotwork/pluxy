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

type tailscaleCore struct {
	linkCore
	fake *tailscaletest.Fake
}

func startTailscaleCore(t *testing.T, st tailscaletest.State, program string) tailscaleCore {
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
	base, _, _, err := startCoreEnv(t, env, filepath.Join(binDir, "pluxy"), "-config", path)
	if err != nil {
		t.Fatal(err)
	}
	return tailscaleCore{
		linkCore: linkCore{base: base, state: filepath.Join(dir, "state"), env: []string{"PLUXY_URL=" + base, "PLUXY_MANAGEMENT_KEY=" + managementKey}},
		fake:     fake,
	}
}

func (c tailscaleCore) onlyRead(t *testing.T) {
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

func TestTailscaleStatusShowsTheTailnetThroughCLIAndAPI(t *testing.T) {
	st := tailscaletest.Running("home", "tail.example", false).WithPeer("laptop", "macOS", true, "100.64.0.2")
	c := startTailscaleCore(t, tailscaletest.State{Status: st, Serve: tailscaletest.ServeConfig{
		TCP: map[string]tailscaletest.TCP{"8080": {HTTP: true}},
		Web: map[string]tailscaletest.Web{"home.tail.example:8080": {Handlers: map[string]tailscaletest.Handler{"/": {Proxy: "http://127.0.0.1:3000"}}}},
	}}, "")

	r := c.cli(t, "tailscale", "status")
	if r.code != 0 {
		t.Fatalf("pluxy tailscale status: %+v", r)
	}
	for _, want := range []string{"tailscale: running (version 1.104.7-fake)", "tailnet: tail.example, MagicDNS on, HTTPS certificates off", "this computer: home (home.tail.example) 100.64.0.1", "8080", "http://127.0.0.1:3000", "laptop", "laptop.tail.example"} {
		if !strings.Contains(r.stdout, want) {
			t.Fatalf("stdout lacks %q:\n%s", want, r.stdout)
		}
	}
	if !strings.Contains(r.stderr, "note: HTTPS certificates are off") || !strings.Contains(r.stderr, "to fix: to share over https") || strings.Contains(r.stderr, "warning:") {
		t.Fatalf("stderr:\n%s", r.stderr)
	}

	r = c.cli(t, "tailscale", "status", "--json")
	var s mgmt.TailscaleStatus
	if r.code != 0 || json.Unmarshal([]byte(r.stdout), &s) != nil {
		t.Fatalf("pluxy tailscale status --json: %+v", r)
	}
	if s.State != mgmt.TailscaleRunning || s.Self == nil || s.Self.DNSName != "home.tail.example" || len(s.Peers) != 1 || len(s.Serve) != 1 || s.Serve[0].Port != 8080 {
		t.Fatalf("status %+v", s)
	}

	req, _ := http.NewRequest(http.MethodGet, c.base+"/v0/management/tailscale", nil)
	req.Header.Set("Authorization", "Bearer "+managementKey)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), `"magic_dns":true`) {
		t.Fatalf("GET /tailscale: %d %s", resp.StatusCode, body)
	}
	resp, err = http.Get(c.base + "/v0/management/tailscale")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("GET /tailscale without a key: %d", resp.StatusCode)
	}
	c.onlyRead(t)
}

func TestTailscaleStatusGivesTheFixForEachProblem(t *testing.T) {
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
			c := startTailscaleCore(t, tc.st, tc.program)
			r := c.cli(t, "tailscale", "status")
			if r.code != 0 || !strings.Contains(r.stdout, "tailscale: "+strings.ReplaceAll(tc.state, "_", " ")) || !strings.Contains(r.stderr, "warning: ") || !strings.Contains(r.stderr, tc.want) {
				t.Fatalf("pluxy tailscale status: %+v", r)
			}
			r = c.cli(t, "tailscale", "status", "--json")
			var s mgmt.TailscaleStatus
			if r.code != 0 || json.Unmarshal([]byte(r.stdout), &s) != nil || s.State != tc.state || s.Problem == nil || s.Problem.Fix == "" {
				t.Fatalf("pluxy tailscale status --json: %+v", r)
			}
		})
	}
}
