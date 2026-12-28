//go:build linux

package e2e

import (
	"bytes"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/internal/tailscale/tailscaletest"
	"github.com/stdotwork/pluxy/internal/testenv"
	mgmt "github.com/stdotwork/pluxy/management"
)

type terminalRun struct {
	t      *testing.T
	master *os.File
	cmd    *exec.Cmd
	mu     sync.Mutex
	seen   bytes.Buffer
	from   int
	done   chan error
}

func onTerminal(t *testing.T, env []string, args ...string) *terminalRun {
	t.Helper()
	return onTerminalAs(t, nil, env, args...)
}

func onOwnTerminal(t *testing.T, env []string, args ...string) *terminalRun {
	t.Helper()
	return onTerminalAs(t, &syscall.SysProcAttr{Setsid: true, Setctty: true}, env, args...)
}

func onTerminalAs(t *testing.T, attr *syscall.SysProcAttr, env []string, args ...string) *terminalRun {
	t.Helper()
	master, slave := openTerminal(t)
	cmd := exec.Command(filepath.Join(binDir, "pluxy"), args...)
	cmd.Env = env
	cmd.Dir = t.TempDir()
	cmd.SysProcAttr = attr
	cmd.Stdin, cmd.Stdout, cmd.Stderr = slave, slave, slave
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	slave.Close()
	r := &terminalRun{t: t, master: master, cmd: cmd, done: make(chan error, 1)}
	go func() {
		buf := make([]byte, 4096)
		for {
			n, err := master.Read(buf)
			r.mu.Lock()
			r.seen.Write(buf[:n])
			r.mu.Unlock()
			if err != nil {
				return
			}
		}
	}()
	go func() { r.done <- cmd.Wait() }()
	t.Cleanup(func() {
		select {
		case <-r.done:
		default:
			_ = cmd.Process.Kill()
			<-r.done
		}
	})
	return r
}

func (r *terminalRun) text() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return strings.ReplaceAll(r.seen.String(), "\r", "")
}

func (r *terminalRun) expect(re string) []string {
	r.t.Helper()
	want := regexp.MustCompile(re)
	for deadline := time.Now().Add(60 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		text := r.text()
		if loc := want.FindStringSubmatchIndex(text[r.from:]); loc != nil {
			var m []string
			for i := 0; i < len(loc); i += 2 {
				m = append(m, text[r.from+loc[i]:r.from+loc[i+1]])
			}
			r.from += loc[1]
			return m
		}
	}
	r.t.Fatalf("the terminal never showed %q:\n%s", re, r.text())
	return nil
}

func (r *terminalRun) send(s string) {
	r.t.Helper()
	if _, err := r.master.WriteString(s); err != nil {
		r.t.Fatal(err)
	}
}

func (r *terminalRun) exit() int {
	r.t.Helper()
	select {
	case err := <-r.done:
		r.done <- err
		if ee, ok := err.(*exec.ExitError); ok {
			return ee.ExitCode()
		}
		if err != nil {
			r.t.Fatal(err)
		}
		return 0
	case <-time.After(60 * time.Second):
		r.t.Fatalf("pluxy did not exit:\n%s", r.text())
		return -1
	}
}

func approveShown(t *testing.T, home linkCore, r *terminalRun) {
	t.Helper()
	match := r.expect(`match phrase: ([a-z]+-[a-z]+-[a-z]+)`)[1]
	if a := home.cli(t, "device", "approve", match); a.code != 0 {
		t.Fatalf("pluxy device approve %s: %+v", match, a)
	}
	r.expect(`linked to your home`)
}

func TestLinkWithoutAnAddressOffersTheHomesFoundAndLinksThePickedOne(t *testing.T) {
	t.Parallel()
	firstIP, secondIP := spareLoopback(t), spareLoopback(t)
	first, second := openHomeAt(t, firstIP), openHomeAt(t, secondIP)
	st := tailscaletest.Running("device", "tail.example", false).
		WithPeer("alpha", "linux", true, firstIP).
		WithPeer("beta", "linux", true, secondIP)
	dev := startNetworkCore(t, tailscaletest.State{Status: st}, "")

	r := onTerminal(t, append(os.Environ(), dev.env...), "link")
	r.expect(`1\. .* on alpha at http://` + regexp.QuoteMeta(firstIP) + `:7589, found through Tailscale`)
	r.expect(`2\. .* on beta at http://` + regexp.QuoteMeta(secondIP) + `:7589, found through Tailscale`)
	r.expect(`Which home\? \[1-2\]: `)
	r.send("3\n")
	r.expect(`Answer a number from 1 to 2\.`)
	r.send("2\n")
	approveShown(t, second, r)
	if code := r.exit(); code != 0 {
		t.Fatalf("pluxy link exited %d:\n%s", code, r.text())
	}
	s := dev.linkStatus(t)
	if s.State != mgmt.LinkLinked || s.Home == nil || s.Home.CoreID != coreIDOf(t, second.base) {
		t.Fatalf("the device's link: %+v; want it linked to the second home", s)
	}
	if len(first.devices(t).Requests) != 0 {
		t.Errorf("the home not picked got a link request")
	}
}

func setUpAsADeviceOf(t *testing.T, homeIP string) (r *terminalRun, onDevice func(args ...string) cliResult) {
	t.Helper()
	dir := t.TempDir()
	config := filepath.Join(dir, "pluxy", "config.json")
	fake := tailscaletest.NewAt(t, filepath.Join(binDir, testenv.Exe("testtailscale")), tailscaletest.State{
		Status: tailscaletest.Running("laptop", "tail.example", false).WithPeer("server", "linux", true, homeIP)})
	env := append(os.Environ(), testHomeEnv(dir)...)
	env = append(env, "PATH="+dir, "PLUXY_HOME="+filepath.Join(dir, "pluxy"), "XDG_RUNTIME_DIR="+filepath.Join(dir, "r"),
		"PLUXY_TAILSCALE="+fake.Program, tailscaletest.StateEnv+"="+fake.State)
	if r := runCLIIn(t, dir, env, "init", "-config", config, "-port", strconv.Itoa(freePort(t))); r.code != 0 {
		t.Fatalf("pluxy init: %s", r)
	}

	r = onTerminal(t, env, "setup", "--config", config, "--start", "process")
	r.expect(`How do you want to use pluxy\?`)
	r.expect(`2\. Use accounts from another computer`)
	r.expect(`Answer \[1/2/3, Enter for 1\]: `)
	r.send("2\n")
	pid, _ := strconv.Atoi(r.expect(`\(process (\d+)\)`)[1])
	t.Cleanup(func() {
		if p, err := os.FindProcess(pid); err == nil {
			_ = p.Signal(syscall.SIGTERM)
		}
		for deadline := time.Now().Add(15 * time.Second); syscall.Kill(pid, 0) == nil && time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		}
	})
	r.expect(`Link to your home`)
	r.expect(`Join code or address`)
	r.send("\n")
	r.expect(`on server at http://` + regexp.QuoteMeta(homeIP) + `:7589, found through Tailscale`)
	r.expect(`Link to .*\? \[Y/n\]: `)
	r.send("\n")
	return r, func(args ...string) cliResult {
		return runCLIIn(t, dir, env, append(args, "--config", config)...)
	}
}

func TestSetupAsADeviceOfMyHomeStartsPluxyLinksAndGoesOnToTools(t *testing.T) {
	t.Parallel()
	homeIP := spareLoopback(t)
	home := openHomeAt(t, homeIP)
	r, _ := setUpAsADeviceOf(t, homeIP)
	approveShown(t, home, r)
	r.expect(`1/2 Tools`)
	r.expect(`2/2 Done`)
	r.expect(`\[y/N\]: `)
	for range 4 {
		r.send("\n")
		time.Sleep(200 * time.Millisecond)
	}
	if code := r.exit(); code != 0 {
		t.Fatalf("pluxy setup exited %d:\n%s", code, r.text())
	}
	if steps := stepsShown(r.text()); !slices.Equal(steps, []string{"1/2 Tools", "2/2 Done"}) {
		t.Errorf("a device's setup showed the steps %q; want only Tools and Done, as its home provides the rest:\n%s", steps, r.text())
	}
	if strings.Contains(r.text(), "signing in to an account") {
		t.Errorf("a device's setup asked to sign in, which its home provides:\n%s", r.text())
	}
	if !strings.Contains(r.text(), "pluxy uses the accounts your home lends") {
		t.Errorf("setup did not say where a device's accounts come from:\n%s", r.text())
	}
	if !strings.Contains(r.text(), "Setup is finished.") || strings.Contains(r.text(), "Finish setup?") {
		t.Errorf("a linked device's setup did not end by itself:\n%s", r.text())
	}
	devices := home.devices(t).Devices
	if len(devices) != 1 {
		t.Fatalf("the home's devices: %+v; want the new device", devices)
	}
}

func stepsShown(text string) []string {
	var steps []string
	for _, m := range regexp.MustCompile(`(?m)^(\d+/\d+ \S+)`).FindAllStringSubmatch(text, -1) {
		steps = append(steps, m[1])
	}
	return steps
}

func TestLinkOnATerminalExitsAsTheDocsSay(t *testing.T) {
	t.Parallel()
	openIP, closedIP := spareLoopback(t), spareLoopback(t)
	home := openHomeAt(t, openIP)
	closed := startLinkCoreAt(t, net.JoinHostPort(closedIP, strconv.Itoa(homePort)))
	linkDevice(t, closed, startLinkCore(t))
	if r := closed.cli(t, "device", "close"); r.code != 0 {
		t.Fatalf("pluxy device close: %+v", r)
	}
	for _, tc := range []struct {
		name   string
		peers  []string
		answer string
		code   int
		says   string
	}{
		{"answering n", []string{openIP}, "n\n", 0, "nothing linked"},
		{"no home found", nil, "", 5, "found no home to link to"},
		{"no home taking link requests", []string{closedIP}, "", 6, "no home found takes link requests now"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			st := tailscaletest.Running("device", "tail.example", false).WithPeer("printer", "linux", true, spareLoopback(t))
			for i, ip := range tc.peers {
				st.WithPeer(fmt.Sprintf("server%d", i), "linux", true, ip)
			}
			dev := startNetworkCore(t, tailscaletest.State{Status: st}, "")
			r := onTerminal(t, append(os.Environ(), dev.env...), "link")
			if tc.answer != "" {
				r.expect(`Link to .*\? \[Y/n\]: `)
				r.send(tc.answer)
			}
			r.expect(regexp.QuoteMeta(tc.says))
			if code := r.exit(); code != tc.code {
				t.Errorf("pluxy link exited %d, want %d:\n%s", code, tc.code, r.text())
			}
			if s := dev.linkStatus(t); s.State != mgmt.LinkNone {
				t.Errorf("the device's link: %+v; want nothing linked", s)
			}
		})
	}
	if reqs := home.devices(t).Requests; len(reqs) != 0 {
		t.Errorf("the home got link requests %+v, though no answer linked to it", reqs)
	}
	if reqs := closed.devices(t).Requests; len(reqs) != 0 {
		t.Errorf("the closed home got link requests %+v", reqs)
	}
}

func TestSetupAsADeviceStopsWhenThisPluxyIsAHome(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	config := filepath.Join(dir, "pluxy", "config.json")
	fake := tailscaletest.NewAt(t, filepath.Join(binDir, testenv.Exe("testtailscale")), tailscaletest.State{
		Status: tailscaletest.Running("laptop", "tail.example", false)})
	env := append(os.Environ(), testHomeEnv(dir)...)
	env = append(env, "PATH="+dir, "PLUXY_HOME="+filepath.Join(dir, "pluxy"), "XDG_RUNTIME_DIR="+filepath.Join(dir, "r"),
		"PLUXY_TAILSCALE="+fake.Program, tailscaletest.StateEnv+"="+fake.State)
	port := freePort(t)
	run := func(args ...string) cliResult { return runCLIIn(t, dir, env, append(args, "--config", config)...) }
	if r := runCLIIn(t, dir, env, "init", "-config", config, "-port", strconv.Itoa(port)); r.code != 0 {
		t.Fatalf("pluxy init: %s", r)
	}
	t.Cleanup(func() { run("stop") })
	if r := run("setup", "--yes", "--start", "process"); !strings.Contains(r.stdout, "(process ") {
		t.Fatalf("setup --yes --start process: %s", r)
	}
	if r := run("device", "add"); r.code != 0 {
		t.Fatalf("pluxy device add: %s", r)
	}
	dev := startLinkCore(t)
	l := onTerminal(t, append(os.Environ(), dev.env...), "link", fmt.Sprintf("http://127.0.0.1:%d", port))
	match := l.expect(`match phrase: ([a-z]+-[a-z]+-[a-z]+)`)[1]
	if r := run("device", "approve", match); r.code != 0 {
		t.Fatalf("pluxy device approve: %s", r)
	}
	l.expect(`linked to your home`)
	if r := run("stop"); r.code != 0 {
		t.Fatalf("pluxy stop: %s", r)
	}

	r := onTerminal(t, env, "setup", "--config", config, "--start", "process")
	r.expect(`Answer \[1/2/3, Enter for 1\]: `)
	r.send("2\n")
	r.expect(`Link to your home`)
	r.expect(`this pluxy is a home`)
	r.expect(`pluxy link status shows this pluxy's link, and a pluxy that is a home cannot also be a device`)
	if code := r.exit(); code != 6 {
		t.Errorf("pluxy setup exited %d, want 6:\n%s", code, r.text())
	}
	if strings.Contains(r.text(), "Join code or address") {
		t.Errorf("setup asked for a home's address on a pluxy that is a home:\n%s", r.text())
	}
}

func TestSetupLinksARunningCoreWithAJoinCode(t *testing.T) {
	t.Parallel()
	home := startLinkCore(t)
	join := joinCodeOf(t, home, 1)
	dev := startLinkCoreAt(t, fmt.Sprintf("127.0.0.1:%d", freePort(t)))
	env := append(os.Environ(), testHomeEnv(t.TempDir())...)
	env = append(env, "PLUXY_HOME="+filepath.Dir(dev.state), "PLUXY_MANAGEMENT_KEY="+managementKey)
	r := onTerminal(t, env, "setup")
	r.expect(`2\. Use accounts from another computer`)
	r.send("2\n")
	r.expect(`pluxy device add`)
	r.expect(`Join code or address`)
	r.send("back\n")
	r.expect(`2\. Use accounts from another computer`)
	if s := dev.linkStatus(t); s.State != mgmt.LinkNone {
		t.Fatalf("going back left a link: %+v", s)
	}
	r.send("2\n")
	r.expect(`Join code or address`)
	r.send("pluxy link " + join + "\n")
	r.expect(`linked to your home`)
	r.expect(`1/2 Tools`)
	if strings.Contains(r.text(), join) || strings.Contains(r.text(), "1/5 Found") {
		t.Fatal("setup displayed the join code or asked for local setup")
	}
	if s := dev.linkStatus(t); s.State != mgmt.LinkLinked || s.Home == nil || s.Home.CoreID != coreIDOf(t, home.base) {
		t.Fatalf("after setup the device was not linked to the chosen home: %+v", s)
	}
}
