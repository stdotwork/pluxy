//go:build unix

package e2e

import (
	"bufio"
	"encoding/json"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/next/internal/testenv"
)

func loggingConfig(t *testing.T, env []string) (string, string) {
	t.Helper()
	config := filepath.Join(t.TempDir(), "config.json")
	r := runCLIIn(t, t.TempDir(), env, "init", "-config", config, "-port", "0", "-json")
	var written struct {
		Listen string `json:"listen"`
	}
	if r.code != 0 || json.Unmarshal([]byte(r.stdout), &written) != nil || written.Listen == "" {
		t.Fatalf("pluxy init: %s", r)
	}
	b, err := os.ReadFile(config)
	if err != nil {
		t.Fatal(err)
	}
	var cfg map[string]any
	if err := json.Unmarshal(b, &cfg); err != nil {
		t.Fatal(err)
	}
	cfg["logs"] = map[string]any{"to_file": true}
	writeConfig(t, config, cfg)
	return config, "http://" + written.Listen
}

func answersHealthz(base string) bool {
	client := &http.Client{Transport: &http.Transport{DisableKeepAlives: true}, Timeout: 5 * time.Second}
	resp, err := client.Get(base + "/healthz")
	if err != nil {
		return false
	}
	resp.Body.Close()
	return resp.StatusCode == http.StatusOK
}

func processEnded(pid int) bool {
	if !testenv.ProcessExists(pid) {
		return true
	}
	out, err := exec.Command("ps", "-o", "stat=", "-p", strconv.Itoa(pid)).Output()
	return err == nil && strings.HasPrefix(strings.TrimSpace(string(out)), "Z")
}

func endWithTest(t *testing.T, pid int) {
	t.Cleanup(func() {
		if pid > 0 && !processEnded(pid) {
			_ = syscall.Kill(pid, syscall.SIGKILL)
		}
	})
}

func TestCoreStopsWhenTheServiceThatStartedItIsKilled(t *testing.T) {
	t.Parallel()
	env := append(outsideContainer(), testHomeEnv(t.TempDir())...)
	env = append(env, "PLUXY_HOME="+t.TempDir())
	config, base := loggingConfig(t, env)

	sup := exec.Command(filepath.Join(binDir, "pluxy"), "service", "run", "--config", config)
	sup.Env = env
	if err := sup.Start(); err != nil {
		t.Fatal(err)
	}
	endWithTest(t, sup.Process.Pid)
	supExited := make(chan struct{})
	go func() { _ = sup.Wait(); close(supExited) }()
	waitUntil(t, "core started by pluxy service run answering /healthz", time.Minute, func() bool { return answersHealthz(base) })

	var state struct {
		PID     int `json:"pid"`
		CorePID int `json:"core_pid"`
	}
	b, err := os.ReadFile(filepath.Join(filepath.Dir(config), "logs", "service.json"))
	if err != nil || json.Unmarshal(b, &state) != nil || state.PID != sup.Process.Pid || state.CorePID == 0 {
		t.Fatalf("service.json %q (%v), want the supervisor's process %d and core's", b, err, sup.Process.Pid)
	}
	endWithTest(t, state.CorePID)

	if err := sup.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	<-supExited
	waitUntil(t, "core's process ending after its supervisor was killed", 15*time.Second, func() bool { return processEnded(state.CorePID) })
	if answersHealthz(base) {
		t.Errorf("%s/healthz still answers after core ended", base)
	}
	mainLog, _ := os.ReadFile(filepath.Join(filepath.Dir(config), "logs", "main.log"))
	gone := strings.Index(string(mainLog), "pluxy's background service (process "+strconv.Itoa(sup.Process.Pid)+"), which started core, is gone; core stops")
	if gone < 0 || !strings.Contains(string(mainLog[gone:]), "shutting down") {
		t.Errorf("main.log does not say core stopped because its supervisor is gone, then shut down:\n%s", mainLog)
	}
}

func TestCoreServedByHandOutlivesItsParent(t *testing.T) {
	t.Parallel()
	env := append(outsideContainer(), testHomeEnv(t.TempDir())...)
	env = append(env, "PLUXY_HOME="+t.TempDir())
	config, base := loggingConfig(t, env)

	parent := exec.Command("sh", "-c", `"$0" serve -config "$1" -watch-interval 0 >/dev/null 2>&1 & echo $!; wait`, filepath.Join(binDir, "pluxy"), config)
	parent.Env = env
	out, err := parent.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := parent.Start(); err != nil {
		t.Fatal(err)
	}
	endWithTest(t, parent.Process.Pid)
	line, err := bufio.NewReader(out).ReadString('\n')
	core, perr := strconv.Atoi(strings.TrimSpace(line))
	if err != nil || perr != nil {
		t.Fatalf("the shell did not print core's process: %q %v %v", line, err, perr)
	}
	endWithTest(t, core)
	waitUntil(t, "core started by hand answering /healthz", time.Minute, func() bool { return answersHealthz(base) })

	if err := parent.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = parent.Wait()
	time.Sleep(3 * time.Second)
	if processEnded(core) || !answersHealthz(base) {
		t.Fatalf("core started with pluxy serve stopped when the shell that started it was killed")
	}

	if err := syscall.Kill(core, syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, "core started by hand stopping on SIGTERM", 15*time.Second, func() bool { return processEnded(core) })
}
