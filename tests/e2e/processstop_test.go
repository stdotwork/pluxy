//go:build unix

package e2e

import (
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestSetupInAProcessThenStatusAndStopNeedNoPIDFile(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	config := filepath.Join(home, "pluxy", "config.json")
	port := freePort(t)
	env := []string{
		"HOME=" + home, "XDG_CONFIG_HOME=" + filepath.Join(home, "c"), "XDG_DATA_HOME=" + filepath.Join(home, "d"),
		"XDG_RUNTIME_DIR=" + filepath.Join(home, "r"), "PLUXY_HOME=" + filepath.Join(home, "pluxy"), "PATH=" + home,
	}
	run := func(args ...string) cliResult {
		return runCLIIn(t, home, env, append(args, "--config", config)...)
	}
	if r := runCLIIn(t, home, env, "init", "-config", config, "-port", strconv.Itoa(port)); r.code != 0 {
		t.Fatalf("init: %s", r)
	}
	t.Cleanup(func() { run("stop") })

	r := run("setup", "--yes", "--start", "process")
	m := regexp.MustCompile(`\(process (\d+)\)`).FindStringSubmatch(r.stdout)
	if r.code != 7 || m == nil {
		t.Fatalf("setup --yes --start process: %s", r)
	}
	pid, _ := strconv.Atoi(m[1])
	if r := run("status"); r.code != 0 || !strings.Contains(r.stdout, fmt.Sprintf("answers at 127.0.0.1:%d", port)) {
		t.Fatalf("status while it runs: %s", r)
	}
	if r := run("stop"); r.code != 0 || !strings.Contains(r.stdout, "is stopped") {
		t.Fatalf("stop: %s", r)
	}
	deadline := time.Now().Add(15 * time.Second)
	for syscall.Kill(pid, 0) == nil {
		if time.Now().After(deadline) {
			t.Fatalf("process %d still runs after pluxy stop", pid)
		}
		time.Sleep(50 * time.Millisecond)
	}
	if c, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", port), time.Second); err == nil {
		c.Close()
		t.Errorf("port %d still answers after pluxy stop", port)
	}
}

func TestTheLogOfABackgroundPluxyIsCutWhileItRunsAndGoesOn(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	config := filepath.Join(home, "pluxy", "config.json")
	port := freePort(t)
	env := []string{
		"HOME=" + home, "XDG_CONFIG_HOME=" + filepath.Join(home, "c"), "XDG_DATA_HOME=" + filepath.Join(home, "d"),
		"XDG_RUNTIME_DIR=" + filepath.Join(home, "r"), "PLUXY_HOME=" + filepath.Join(home, "pluxy"), "PATH=" + home,
	}
	run := func(args ...string) cliResult {
		return runCLIIn(t, home, env, append(args, "--config", config)...)
	}
	if r := runCLIIn(t, home, env, "init", "-config", config, "-port", strconv.Itoa(port)); r.code != 0 {
		t.Fatalf("init: %s", r)
	}
	t.Cleanup(func() { run("stop") })
	if r := run("setup", "--yes", "--start", "process"); !strings.Contains(r.stdout, "(process ") {
		t.Fatalf("setup --yes --start process: %s", r)
	}
	path := filepath.Join(home, "pluxy", "logs", "background.log")
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err := f.WriteString(strings.Repeat(strings.Repeat("x", 99)+"\n", 9<<20/100)); err != nil {
		t.Fatal(err)
	}
	for _, asked := range []string{"/v1/models/first", "/v1/models/second"} {
		resp, err := http.Get(fmt.Sprintf("http://127.0.0.1:%d%s", port, asked))
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		within(t, 5*time.Second, "background.log is short and names "+asked, func() bool {
			b, err := os.ReadFile(path)
			return err == nil && len(b) < 2<<20 && strings.Contains(string(b), asked)
		})
	}
}

func TestUninstallOfARunningCoreLeavesNoHome(t *testing.T) {
	t.Parallel()
	for i := range 3 {
		t.Run(strconv.Itoa(i), func(t *testing.T) {
			home := t.TempDir()
			pluxyHome := filepath.Join(home, "pluxy")
			config := filepath.Join(pluxyHome, "config.json")
			env := []string{
				"HOME=" + home, "XDG_CONFIG_HOME=" + filepath.Join(home, "c"), "XDG_DATA_HOME=" + filepath.Join(home, "d"),
				"XDG_RUNTIME_DIR=" + filepath.Join(home, "r"), "PLUXY_HOME=" + pluxyHome, "PATH=" + home,
			}
			run := func(args ...string) cliResult {
				return runCLIIn(t, home, env, append(args, "--config", config)...)
			}
			if r := runCLIIn(t, home, env, "init", "-config", config, "-port", strconv.Itoa(freePort(t))); r.code != 0 {
				t.Fatalf("init: %s", r)
			}
			r := run("setup", "--yes", "--start", "process")
			m := regexp.MustCompile(`\(process (\d+)\)`).FindStringSubmatch(r.stdout)
			if m == nil {
				t.Fatalf("setup --yes --start process: %s", r)
			}
			pid, _ := strconv.Atoi(m[1])
			t.Cleanup(func() { _ = syscall.Kill(pid, syscall.SIGKILL) })
			if r := run("uninstall", "--yes"); r.code != 0 || !strings.Contains(r.stdout, "Stopped pluxy") {
				t.Fatalf("uninstall: %s", r)
			}
			deadline := time.Now().Add(15 * time.Second)
			for syscall.Kill(pid, 0) == nil {
				if time.Now().After(deadline) {
					t.Fatalf("process %d still runs after pluxy uninstall", pid)
				}
				time.Sleep(20 * time.Millisecond)
			}
			if left, err := filepath.Glob(filepath.Join(pluxyHome, "*", "*")); err != nil || len(left) > 0 {
				t.Errorf("pluxy's home after uninstall holds %v (%v)", left, err)
			}
			if _, err := os.Stat(pluxyHome); !os.IsNotExist(err) {
				t.Errorf("pluxy's home %s is still there after uninstall: %v", pluxyHome, err)
			}
		})
	}
}
