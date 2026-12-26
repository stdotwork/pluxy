package e2e

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	mgmt "github.com/stdotwork/pluxy/management"
)

type linkCore struct {
	base        string
	state       string
	credentials string
	env         []string
}

func startLinkCore(t *testing.T) linkCore {
	t.Helper()
	base, path, _ := runCoreArgs(t, map[string]any{"listen": "127.0.0.1:0", "client_keys": []string{clientKey}, "management_key": managementKeyHash,
		"models": map[string]any{"catalogue_refresh": false}})
	return linkCore{base: base, state: filepath.Join(filepath.Dir(path), "state"),
		env: []string{"PLUXY_URL=" + base, "PLUXY_MANAGEMENT_KEY=" + managementKey}}
}

func (c linkCore) files(t *testing.T) []string {
	t.Helper()
	entries, err := os.ReadDir(c.state)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		if !strings.HasPrefix(e.Name(), "local-management-key") {
			names = append(names, e.Name())
		}
	}
	return names
}

func (c linkCore) cli(t *testing.T, args ...string) cliResult {
	t.Helper()
	return runCLI(t, c.env, args...)
}

func (c linkCore) linkStatus(t *testing.T) mgmt.LinkStatus {
	t.Helper()
	r := c.cli(t, "link", "status", "--json")
	var s mgmt.LinkStatus
	if r.code != 0 || json.Unmarshal([]byte(r.stdout), &s) != nil {
		t.Fatalf("pluxy link status: %+v", r)
	}
	return s
}

func (c linkCore) devices(t *testing.T) mgmt.DevicesReply {
	t.Helper()
	r := c.cli(t, "devices", "--json")
	var d mgmt.DevicesReply
	if r.code != 0 || json.Unmarshal([]byte(r.stdout), &d) != nil {
		t.Fatalf("pluxy devices: %+v", r)
	}
	return d
}

func linkGet(t *testing.T, url, token string) *http.Response {
	t.Helper()
	req, _ := http.NewRequest(http.MethodGet, url, nil)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	return resp
}

func within(t *testing.T, d time.Duration, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(d)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatalf("not within %s: %s", d, what)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func linkDevice(t *testing.T, home, dev linkCore) {
	t.Helper()
	if r := home.cli(t, "devices", "add"); r.code != 0 || strings.Contains(r.stdout, "on the device, run") || !strings.Contains(r.stderr, "no other computer can reach it") {
		t.Fatalf("pluxy devices add: %+v", r)
	}
	linkDeviceAt(t, home, dev, home.base)
}

func linkDeviceAt(t *testing.T, home, dev linkCore, address string, flags ...string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, filepath.Join(binDir, "pluxy"), append([]string{"link", address}, flags...)...)
	cmd.Env = append([]string{"HOME=" + t.TempDir(), "PATH=" + os.Getenv("PATH")}, dev.env...)
	stderr, _ := cmd.StderrPipe()
	var stdout strings.Builder
	cmd.Stdout = &stdout
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	match := ""
	sc := bufio.NewScanner(stderr)
	for match == "" && sc.Scan() {
		if m := matchShown.FindStringSubmatch(sc.Text()); m != nil {
			match = m[1]
		}
	}
	go func() {
		for sc.Scan() {
		}
	}()
	if match == "" {
		t.Fatal("pluxy link printed no match phrase")
	}
	reqs := home.devices(t).Requests
	if len(reqs) != 1 || reqs[0].Match != match {
		t.Fatalf("the home's requests: %+v, want one with match %s", reqs, match)
	}
	if r := home.cli(t, "devices", "approve", match); r.code != 0 {
		t.Fatalf("pluxy devices approve: %+v", r)
	}
	if err := cmd.Wait(); err != nil || !strings.Contains(stdout.String(), "linked to your home") {
		t.Fatalf("pluxy link: %v, %q", err, stdout.String())
	}
}

var matchShown = regexp.MustCompile(`match phrase: ([a-z]+-[a-z]+-[a-z]+)`)

func TestLinkTwoCoresThroughTheCLI(t *testing.T) {
	t.Parallel()
	home, dev := startLinkCore(t), startLinkCore(t)
	waitForSetupScan(t, &mgmt.Client{URL: home.base, Key: managementKey})
	before := home.files(t)
	if r := linkGet(t, home.base+"/v0/link/connect", "pxd_x"); r.StatusCode != http.StatusNotFound {
		t.Fatalf("a standalone core under /v0/link/: %d, want 404", r.StatusCode)
	}
	var d mgmt.Descriptor
	resp, err := http.Get(home.base + "/.well-known/pluxy")
	if err != nil {
		t.Fatal(err)
	}
	err = json.NewDecoder(resp.Body).Decode(&d)
	resp.Body.Close()
	if err != nil || len(d.CoreID) != 32 || d.Link != "" {
		t.Fatalf("a standalone core's descriptor: %+v, %v", d, err)
	}
	if after := home.files(t); !slices.Equal(before, after) || slices.Contains(after, "devices.json") || slices.Contains(after, "home-link.json") {
		t.Fatalf("a standalone core's state: %v, then %v", before, after)
	}

	linkDevice(t, home, dev)
	within(t, 5*time.Second, "your home shows the device online", func() bool {
		l := home.devices(t).Devices
		return len(l) == 1 && l[0].Online && l[0].Version != ""
	})
	s := dev.linkStatus(t)
	if s.State != mgmt.LinkLinked || s.Home.CoreID != d.CoreID || s.Connection != mgmt.ConnectionOnline {
		t.Fatalf("the device's link: %+v", s)
	}
	raw, err := os.ReadFile(filepath.Join(dev.state, "home-link.json"))
	if err != nil {
		t.Fatal(err)
	}
	var saved struct{ Token string }
	_ = json.Unmarshal(raw, &saved)
	if r := dev.cli(t, "status", "--key", saved.Token); r.code != 4 {
		t.Fatalf("the link token as a management key: %+v, want exit 4", r)
	}

	name := home.devices(t).Devices[0].Name
	start := time.Now()
	if r := home.cli(t, "devices", "remove", name); r.code != 0 {
		t.Fatalf("pluxy devices remove: %+v", r)
	}
	within(t, 5*time.Second, "the device says it was unlinked by its home", func() bool {
		r := dev.cli(t, "link", "status")
		return strings.Contains(r.stdout, "unlinked by home")
	})
	t.Logf("unlinked by home after %s", time.Since(start))
	if slices.Contains(dev.files(t), "home-link.json") {
		t.Error("home-link.json stays on the unlinked device")
	}
	if r := home.cli(t, "devices", "close"); r.code != 0 {
		t.Fatalf("pluxy devices close: %+v", r)
	}
	if r := linkGet(t, home.base+"/v0/link/connect", saved.Token); r.StatusCode != http.StatusNotFound {
		t.Fatalf("a home left with no devices and linking closed: %d, want 404", r.StatusCode)
	}

	if r := home.cli(t, "devices", "add"); r.code != 0 {
		t.Fatal(r)
	}
	if r := linkGet(t, home.base+"/v0/link/connect", saved.Token); r.StatusCode != http.StatusUnauthorized {
		t.Fatalf("the removed device's token: %d, want 401", r.StatusCode)
	}
	for i := range 4 {
		if r := linkGet(t, home.base+"/v0/link/connect", fmt.Sprintf("pxd_wrong%d", i)); r.StatusCode != http.StatusUnauthorized {
			t.Fatalf("wrong token %d: %d, want 401", i+2, r.StatusCode)
		}
	}
	if r := linkGet(t, home.base+"/v0/link/connect", "pxd_wrong"); r.StatusCode != http.StatusForbidden || r.Header.Get("Retry-After") == "" {
		t.Fatalf("a token after five wrong ones: %d, want 403 blocked with Retry-After", r.StatusCode)
	}
}

func TestLinkSeveralCoresWithOneJoinCode(t *testing.T) {
	t.Parallel()
	home, first, second := startLinkCore(t), startLinkCore(t), startLinkCore(t)
	r := home.cli(t, "device", "add", "--computers", "2", "--address", home.base, "--json")
	var made mgmt.JoinCodeReply
	if r.code != 0 || json.Unmarshal([]byte(r.stdout), &made) != nil || made.Join == "" {
		t.Fatalf("pluxy device add --computers 2: %+v", r)
	}
	if r := first.cli(t, "link", made.Join); r.code != 0 || !strings.Contains(r.stdout, "linked to your home") {
		t.Fatalf("pluxy link <join code>: %+v", r)
	}
	if r := runCLIStdin(t, second.env, made.Join+"\n", "link", "-", "--name", "second", "--json"); r.code != 0 || !strings.Contains(r.stdout, `"state":"linked"`) {
		t.Fatalf("pluxy link - --json: %+v", r)
	}
	within(t, 20*time.Second, "both devices are online", func() bool {
		d := home.devices(t)
		return len(d.Devices) == 2 && d.Devices[0].Online && d.Devices[1].Online
	})
	d := home.devices(t)
	if len(d.Requests) != 0 || len(d.Codes) != 0 || d.Devices[0].Code != made.Code.ID || d.Devices[1].Code != made.Code.ID || d.Devices[1].Name != "second" {
		t.Errorf("the home lists %+v, want both devices with the code they joined with, and the code used up", d)
	}
	if r := startLinkCore(t).cli(t, "link", made.Join); r.code == 0 || !strings.Contains(r.stderr, "linked every computer it was made for") || strings.Contains(r.stderr, "pxj_") {
		t.Errorf("a third computer with a code for two: %+v", r)
	}
	stored, err := os.ReadFile(filepath.Join(home.state, "devices.json"))
	if err != nil || strings.Contains(string(stored), made.Join) {
		t.Errorf("the home's devices file: %v, or it holds the join code", err)
	}
}
