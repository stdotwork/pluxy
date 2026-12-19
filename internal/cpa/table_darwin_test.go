//go:build darwin

package cpa

import (
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
	"time"
)

const childMark = "CPA_TEST_CHILD"

func TestMain(m *testing.M) {
	if os.Getenv(childMark) != "" {
		time.Sleep(2 * time.Minute)
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func copyExecutable(t *testing.T, to string) {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	in, err := os.Open(self)
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
		t.Fatal(err)
	}
	out, err := os.OpenFile(to, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0o755)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		t.Fatal(err)
	}
	if err := out.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestSystemTableFindsARunningCLIProxyAPI(t *testing.T) {
	f := newFixture(t)
	work := filepath.Join(f.home, "work")
	config := f.write("work/conf/my.yaml", "port: 8419\n")
	exe := filepath.Join(f.home, "bin", "cli-proxy-api")
	copyExecutable(t, exe)

	before := time.Now()
	cmd := exec.Command(exe, "-config", "conf/my.yaml")
	cmd.Dir = work
	cmd.Env = append(os.Environ(), childMark+"=found-me")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	exited := false
	t.Cleanup(func() {
		if !exited {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		}
	})

	env := Env{Home: f.home, UID: os.Getuid()}
	var rs []*Runner
	for deadline := time.Now().Add(10 * time.Second); len(rs) == 0 && time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		rs = Runners(env, config)
	}
	if len(rs) != 1 {
		t.Fatalf("runners of %s: %+v", config, rs)
	}
	r := rs[0]
	want := Runner{PID: cmd.Process.Pid, Exe: exe, Args: []string{"-config", "conf/my.yaml"}, Cwd: work, Started: r.Started}
	if !reflect.DeepEqual(*r, want) {
		t.Fatalf("runner %+v, want %+v", *r, want)
	}

	e, ok := systemTable().entry(r.PID)
	if !ok || e.PPID != os.Getpid() || e.UID != os.Getuid() || e.Started != r.Started {
		t.Fatalf("entry %+v (%v), want parent %d, uid %d, start %d", e, ok, os.Getpid(), os.Getuid(), r.Started)
	}
	started := time.UnixMicro(int64(r.Started))
	if started.Before(before.Add(-time.Second)) || started.After(time.Now()) {
		t.Fatalf("start time %v, want between %v and now", started, before)
	}

	setup := only(t, Find(env))
	if setup.Config != config || setup.Found != "process" || setup.Address != ":8419" || setup.Runner == nil || setup.Runner.PID != r.PID {
		t.Fatalf("setup %+v runner %+v", setup, setup.Runner)
	}
	if !Same(env, r) {
		t.Fatalf("the running process is not the same as itself: %+v", r)
	}
	if got := Environ(env, r); !slices.Contains(got, childMark+"=found-me") {
		t.Fatalf("environment %q lacks %s", got, childMark)
	}

	if err := cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = cmd.Wait()
	exited = true
	if Same(env, r) {
		t.Fatal("a process that exited still counts as the same")
	}
	if got := Runners(env, config); len(got) != 0 {
		t.Fatalf("runners after exit: %+v", got)
	}
}

func TestSystemTableListsThisProcess(t *testing.T) {
	entries := systemTable().list()
	i := slices.IndexFunc(entries, func(e procEntry) bool { return e.PID == os.Getpid() })
	if i < 0 {
		t.Fatalf("this process (%d) is not among %d listed", os.Getpid(), len(entries))
	}
	if e := entries[i]; e.PPID != os.Getppid() || e.UID != os.Getuid() || e.Started == 0 {
		t.Fatalf("entry %+v, want parent %d and uid %d", e, os.Getppid(), os.Getuid())
	}
	exe, argv, ok := systemTable().command(os.Getpid())
	self, _ := os.Executable()
	if resolved, err := filepath.EvalSymlinks(self); err == nil {
		self = resolved
	}
	if !ok || exe != self || !slices.Equal(argv, os.Args) {
		t.Fatalf("command %q %q %v, want %q %q", exe, argv, ok, self, os.Args)
	}
	wd, _ := os.Getwd()
	if resolved, err := filepath.EvalSymlinks(wd); err == nil {
		wd = resolved
	}
	if cwd, ok := systemTable().cwd(os.Getpid()); !ok || cwd != wd {
		t.Fatalf("cwd %q %v, want %q", cwd, ok, wd)
	}
}
