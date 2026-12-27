//go:build unix

package e2e

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	mgmt "github.com/stdotwork/pluxy/management"
)

const exitsAfterStart = "1.3.0"

const exitsAfterStartSource = `package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

func init() {
	if !slices.Contains(os.Args[1:], "serve") {
		return
	}
	exe, _ := os.Executable()
	pending := filepath.Join(filepath.Dir(exe), ".pluxy-pending.json")
	started := func() (bool, bool) {
		b, err := os.ReadFile(pending)
		return err == nil, err == nil && !strings.Contains(string(b), ` + "`\"starts\":0`" + `)
	}
	there, already := started()
	switch {
	case !there:
		go func() { time.Sleep(2 * time.Second); os.Exit(1) }()
	case !already:
		go func() {
			for {
				if _, now := started(); now {
					os.Exit(1)
				}
				time.Sleep(10 * time.Millisecond)
			}
		}()
	}
}
`

func (s *releaseSite) buildExitsAfterStart(t *testing.T) {
	t.Helper()
	s.buildWithBlockedPrevious(t, exitsAfterStart, exitsAfterStartSource)
}

func (s *releaseSite) buildWithBlockedPrevious(t *testing.T, version, extra string) {
	t.Helper()
	dir := filepath.Join(s.dir, version)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	pkg, err := filepath.Abs("../../cmd/pluxy")
	if err != nil {
		t.Fatal(err)
	}
	replace := map[string]string{
		filepath.Join(pkg, "../../internal/selfupdate/zz_block_previous.go"): "testdata/block_previous.go",
	}
	if extra != "" {
		src := filepath.Join(dir, "exits.go")
		if err := os.WriteFile(src, []byte(extra), 0o644); err != nil {
			t.Fatal(err)
		}
		replace[filepath.Join(pkg, "zz_exits_after_start.go")] = src
	}
	overlay, _ := json.Marshal(map[string]any{"Replace": replace})
	if err := os.WriteFile(filepath.Join(dir, "overlay.json"), overlay, 0o644); err != nil {
		t.Fatal(err)
	}
	_, public, _ := strings.Cut(strings.TrimSpace(s.key.Public), "\n")
	out := filepath.Join(dir, "pluxy")
	ldflags := "-X github.com/stdotwork/pluxy/internal/buildinfo.Version=" + version +
		" -X github.com/stdotwork/pluxy/internal/selfupdate.Site=" + s.URL + "/o/pluxy" +
		" -X github.com/stdotwork/pluxy/internal/selfupdate.ReleaseKey=" + public
	if b, err := exec.Command("go", "build", "-buildvcs=false", "-overlay", filepath.Join(dir, "overlay.json"), "-ldflags", ldflags, "-o", out, "../../cmd/pluxy").CombinedOutput(); err != nil {
		t.Fatalf("building pluxy %s: %v\n%s", version, err, b)
	}
	s.mu.Lock()
	s.builds[version] = out
	s.mu.Unlock()
}

func undoConfig(t *testing.T) (config, base string) {
	t.Helper()
	port := freePort(t)
	config = filepath.Join(t.TempDir(), "config.json")
	writeConfig(t, config, map[string]any{
		"listen":         fmt.Sprintf("127.0.0.1:%d", port),
		"client_keys":    []string{clientKey},
		"management_key": managementKeyHash,
	})
	return config, fmt.Sprintf("http://127.0.0.1:%d", port)
}

func answersAs(t *testing.T, base, version string, within time.Duration) {
	t.Helper()
	c := &runningCore{base: base}
	deadline := time.Now().Add(within)
	for {
		resp, err := http.Get(base + "/healthz")
		if err == nil {
			resp.Body.Close()
			if resp.StatusCode == http.StatusOK && c.version(t) == version {
				return
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("core at %s did not answer as pluxy %s within %s", base, version, within)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func checkUndone(t *testing.T, in coreInstall, base string, cli []string, update cliResult) {
	t.Helper()
	reason := "pluxy " + exitsAfterStart + " stopped before it had run for 1 minute after the update"
	if update.code != 6 || !strings.Contains(update.stderr, "core came back as pluxy 1.0.0, not "+exitsAfterStart+": "+reason+", so the earlier one runs again") {
		t.Errorf("pluxy update to a version that exits after it starts: exit %d\n%s%s", update.code, update.stdout, update.stderr)
	}
	if got := programSays(t, in.program); got != "pluxy 1.0.0" {
		t.Errorf("after the update was undone the install runs %q, want pluxy 1.0.0", got)
	}
	if got := programSays(t, filepath.Join(in.dir, "previous", "pluxy")); got != "pluxy "+exitsAfterStart {
		t.Errorf("after the update was undone previous/ holds %q, want pluxy %s", got, exitsAfterStart)
	}
	if _, err := os.Stat(filepath.Join(in.dir, ".pluxy-pending.json")); !os.IsNotExist(err) {
		t.Errorf("the undone update is still pending: %v", err)
	}
	var v mgmt.CoreUpdate
	(&runningCore{base: base}).get(t, "/update", &v)
	if v.Last == nil || v.Last.Action != "rollback" || v.Last.From != exitsAfterStart || v.Last.To != "1.0.0" || v.Last.Reason != reason {
		t.Errorf("GET /update last after the update was undone: %+v", v.Last)
	}
	r := runInstalledCLI(t, cli, in.link, "status")
	if r.code != 0 || !strings.Contains(r.stdout, "warning: pluxy went back from "+exitsAfterStart+" to 1.0.0 by itself on ") || !strings.Contains(r.stdout, reason) {
		t.Errorf("pluxy status after the update was undone: exit %d\n%s%s", r.code, r.stdout, r.stderr)
	}
	r = runInstalledCLI(t, cli, in.link, "update", "--check")
	if r.code != 0 || !strings.Contains(r.stdout, "pluxy went back from "+exitsAfterStart+" to 1.0.0 by itself on ") {
		t.Errorf("pluxy update --check after the update was undone: exit %d\n%s%s", r.code, r.stdout, r.stderr)
	}
}

func startUpdateService(t *testing.T, in coreInstall, config, base string, env []string) {
	t.Helper()
	sup := exec.Command(in.link, "service", "run", "--config", config)
	sup.Env = env
	if err := sup.Start(); err != nil {
		t.Fatal(err)
	}
	exited := make(chan struct{})
	go func() { _ = sup.Wait(); close(exited) }()
	t.Cleanup(func() {
		_ = sup.Process.Signal(os.Interrupt)
		select {
		case <-exited:
		case <-time.After(40 * time.Second):
			_ = sup.Process.Kill()
			<-exited
		}
		if b, err := os.ReadFile(filepath.Join(filepath.Dir(config), "logs", "service.log")); err == nil {
			t.Logf("service.log:\n%s", b)
		}
	})
	answersAs(t, base, "1.0.0", time.Minute)
}

func TestSelfUpdateToAVersionThatExitsAfterItStartsGoesBackUnderTheService(t *testing.T) {
	t.Parallel()
	s := fakeReleases(t)
	s.buildExitsAfterStart(t)
	in := installRelease(t, s, "1.0.0")
	s.publish(t, exitsAfterStart, s.archive(t, exitsAfterStart), s.key)
	config, base := undoConfig(t)
	env := append(outsideContainer(), testHomeEnv(t.TempDir())...)

	startUpdateService(t, in, config, base, env)
	cli := append(slices.Clone(env), "PLUXY_URL="+base, "PLUXY_MANAGEMENT_KEY="+managementKey)

	update := runInstalledCLI(t, cli, in.link, "update")
	answersAs(t, base, "1.0.0", time.Minute)
	checkUndone(t, in, base, cli, update)
	serviceLog, err := os.ReadFile(filepath.Join(filepath.Dir(config), "logs", "service.log"))
	if err != nil || !strings.Contains(string(serviceLog), "so pluxy put 1.0.0 back in place and starts it") {
		t.Errorf("service.log does not say why the update was undone (%v)", err)
	}
	var state struct {
		Restarts int `json:"restarts"`
	}
	b, _ := os.ReadFile(filepath.Join(filepath.Dir(config), "logs", "service.json"))
	if json.Unmarshal(b, &state) != nil || state.Restarts != 1 {
		t.Errorf("the service started core again %d times (%s), want once: the start after the one that exited goes back", state.Restarts, b)
	}
}

func TestSelfUpdateToAVersionThatExitsAfterItStartsGoesBackOnTheNextStart(t *testing.T) {
	t.Parallel()
	s := fakeReleases(t)
	s.buildExitsAfterStart(t)
	in := installRelease(t, s, "1.0.0")
	s.publish(t, exitsAfterStart, s.archive(t, exitsAfterStart), s.key)
	config, base := undoConfig(t)
	env := append(outsideContainer(), testHomeEnv(t.TempDir())...)
	core := startInstalledCore(t, env, in.link, config)
	cli := append(slices.Clone(env), "PLUXY_URL="+base, "PLUXY_MANAGEMENT_KEY="+managementKey)

	updated := startInstalledCLI(t, cli, in.link, "update")
	deadline := time.Now().Add(2 * time.Minute)
	for core.cmd.Process.Signal(syscall.Signal(0)) == nil {
		if time.Now().After(deadline) {
			t.Fatal("the updated core did not exit")
		}
		time.Sleep(50 * time.Millisecond)
	}
	again := startInstalledCore(t, append(env, "PLUXY_TEST_BLOCK_PREVIOUS=1"), in.link, config)
	if !again.logs.contains("blocked saving previous") {
		t.Fatal("the restart did not report the failed move to previous/")
	}
	if got := again.version(t); got != "1.0.0" {
		t.Fatalf("after the failed move to previous/ core serves %s, want the restored 1.0.0", got)
	}
	again.logs.waitFor(t, "warning: pluxy "+exitsAfterStart+" stopped before it had run for 1 minute after the update, so pluxy put 1.0.0 back in place and starts it")
	answersAs(t, base, "1.0.0", time.Minute)
	checkUndone(t, in, base, cli, <-updated)
	again.logs.waitFor(t, "warning: pluxy went back from "+exitsAfterStart+" to 1.0.0 by itself on ")
}

func TestRollbackRunWithTheKeptVersionPutsItBack(t *testing.T) {
	t.Parallel()
	s := fakeReleases(t)
	s.publish(t, "1.1.0", s.archive(t, "1.1.0"), s.key)
	in := installRelease(t, s, "1.0.0")
	env := append(outsideContainer(), testHomeEnv(t.TempDir())...)
	env = append(env, "PLUXY_HOME="+t.TempDir())
	if r := runInstalledCLI(t, env, in.link, "update"); r.code != 0 {
		t.Fatalf("pluxy update with no core: exit %d\n%s%s", r.code, r.stdout, r.stderr)
	}
	kept := filepath.Join(in.dir, "previous", "pluxy")
	r := runInstalledCLI(t, env, kept, "update")
	if r.code != 6 || !strings.Contains(r.stderr, "pluxy update --rollback run with it puts it back in place") {
		t.Errorf("previous/pluxy update: exit %d\n%s%s", r.code, r.stdout, r.stderr)
	}
	r = runInstalledCLI(t, env, kept, "update", "--rollback")
	if r.code != 0 || !strings.Contains(r.stdout, "Rolled back pluxy from 1.1.0 to 1.0.0") {
		t.Fatalf("previous/pluxy update --rollback: exit %d\n%s%s", r.code, r.stdout, r.stderr)
	}
	if got := programSays(t, in.link); got != "pluxy 1.0.0" {
		t.Errorf("the link runs %q after the rollback from previous/, want pluxy 1.0.0", got)
	}
	if got := programSays(t, filepath.Join(in.dir, "previous", "pluxy")); got != "pluxy 1.1.0" {
		t.Errorf("previous/ holds %q after the rollback, want pluxy 1.1.0", got)
	}
}

func TestSelfUpdateRestartsAfterSavingPreviousFails(t *testing.T) {
	t.Parallel()
	s := fakeReleases(t)
	const from = "1.0.1"
	s.buildWithBlockedPrevious(t, from, "")
	s.publish(t, "1.1.0", s.archive(t, "1.1.0"), s.key)
	for _, tc := range []struct{ action, to string }{
		{"update", "1.1.0"},
		{"rollback", "1.0.0"},
	} {
		t.Run(tc.action, func(t *testing.T) {
			in := installRelease(t, s, from)
			args := []string{"update"}
			if tc.action == "rollback" {
				previous := installRelease(t, s, tc.to)
				if err := os.Rename(previous.dir, filepath.Join(in.dir, "previous")); err != nil {
					t.Fatal(err)
				}
				args = append(args, "--rollback")
			}
			config, _ := undoConfig(t)
			env := append(outsideContainer(), testHomeEnv(t.TempDir())...)
			core := startInstalledCore(t, append(env, "PLUXY_TEST_BLOCK_PREVIOUS=1"), in.link, config)
			cli := append(env, "PLUXY_URL="+core.base, "PLUXY_MANAGEMENT_KEY="+managementKey)
			r := runInstalledCLI(t, cli, in.link, args...)
			var v mgmt.CoreUpdate
			core.get(t, "/update", &v)
			if !core.logs.contains("blocked saving previous") {
				t.Fatal("the core did not report the failed move to previous/")
			}
			if got := programSays(t, in.program); got != "pluxy "+tc.to || v.Version != tc.to || r.code != 0 {
				t.Fatalf("exit %d, installed %q, serving %s, last %+v, task %+v", r.code, got, v.Version, v.Last, v.Task)
			}
			if v.Task != nil || v.Last == nil || v.Last.Action != tc.action || v.Last.From != from || v.Last.To != tc.to || v.Previous != from {
				t.Fatalf("after %s, task %+v, last %+v, previous %q", tc.action, v.Task, v.Last, v.Previous)
			}
		})
	}
}
