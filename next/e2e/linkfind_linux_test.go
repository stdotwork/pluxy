//go:build linux

package e2e

import (
	"bytes"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/next/internal/tailscale/tailscaletest"
	"github.com/stdotwork/pluxy/next/internal/testenv"
	mgmt "github.com/stdotwork/pluxy/next/management"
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
	master, slave := openTerminal(t)
	cmd := exec.Command(filepath.Join(binDir, "pluxy"), args...)
	cmd.Env = env
	cmd.Dir = t.TempDir()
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

func openHomeAt(t *testing.T, ip string) linkCore {
	t.Helper()
	h := startLinkCoreAt(t, net.JoinHostPort(ip, strconv.Itoa(homePort)))
	if r := h.cli(t, "device", "add"); r.code != 0 {
		t.Fatalf("pluxy device add: %+v", r)
	}
	return h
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

func TestSetupAsADeviceOfMyHomeStartsPluxyLinksAndGoesOnToTools(t *testing.T) {
	homeIP := spareLoopback(t)
	home := openHomeAt(t, homeIP)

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

	r := onTerminal(t, env, "setup", "--config", config, "--start", "process")
	r.expect(`Where should pluxy run\?`)
	r.expect(`3\. On this computer, as a device of my home`)
	r.expect(`Answer \[1/2/3, Enter for 1\]: `)
	r.send("3\n")
	pid, _ := strconv.Atoi(r.expect(`\(process (\d+)\)`)[1])
	t.Cleanup(func() {
		if p, err := os.FindProcess(pid); err == nil {
			_ = p.Signal(syscall.SIGTERM)
		}
		for deadline := time.Now().Add(15 * time.Second); syscall.Kill(pid, 0) == nil && time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		}
	})
	r.expect(`Link to your home`)
	r.expect(`on server at http://` + regexp.QuoteMeta(homeIP) + `:7589, found through Tailscale`)
	r.expect(`Link to .*\? \[Y/n\]: `)
	r.send("\n")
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
	if strings.Contains(r.text(), "Install") || strings.Contains(r.text(), "/2 Accounts") || strings.Contains(r.text(), "signing in to an account") {
		t.Errorf("a device's setup went through Install or Accounts, which its home provides:\n%s", r.text())
	}
	if !strings.Contains(r.text(), "pluxy uses the accounts your home lends") {
		t.Errorf("setup did not say where a device's accounts come from:\n%s", r.text())
	}
	devices := home.devices(t).Devices
	if len(devices) != 1 {
		t.Fatalf("the home's devices: %+v; want the new device", devices)
	}
}
