package e2e

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/next/internal/testenv"
	mgmt "github.com/stdotwork/pluxy/next/management"
)

func replyPID(t *testing.T, base, model string) int {
	t.Helper()
	code, body := ask(t, base, model)
	_, rest, ok := strings.Cut(body, "pid=")
	if code != 200 || !ok {
		t.Fatalf("%s: %d %s", model, code, body)
	}
	pid, err := strconv.Atoi(strings.Fields(rest)[0])
	if err != nil {
		t.Fatalf("%s: %s", model, body)
	}
	return pid
}

func extensionPID(t *testing.T, base, id string) int {
	t.Helper()
	for _, e := range status(t, base).Extensions {
		if e.ID == id && e.Current {
			return e.PID
		}
	}
	return 0
}

func TestExtDevReloadsOnlyTheFolderItWatches(t *testing.T) {
	t.Parallel()
	work, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	pkgDir := filepath.Join(work, "packages")
	base, _, _ := runCoreArgs(t, map[string]any{
		"listen":          "127.0.0.1:0",
		"client_keys":     []string{clientKey},
		"management_key":  managementKeyHash,
		"credentials_dir": filepath.Join(work, "credentials"),
		"packages":        map[string]any{"dir": pkgDir},
		"extensions": map[string]any{
			"local/my-provider": map[string]any{"accounts": []any{map[string]any{"id": "dev-1", "models": []string{"my-provider-model"}}}},
			"test/other":        map[string]any{"accounts": []any{map[string]any{"id": "other-1", "models": []string{"fake-model"}}}},
		},
	})
	next, err := filepath.Abs("..")
	if err != nil {
		t.Fatal(err)
	}
	env := append(os.Environ(), "GOFLAGS=-mod=mod", "GOPROXY=off", "PLUXY_URL="+base, "PLUXY_MANAGEMENT_KEY="+managementKey)

	if r := runCLIInAgreeing(t, work, env, "ext", "install", testPackageID(t, "test/other", "1.0.0")); r.code != 0 {
		t.Fatalf("installing the other package: %s", r)
	}
	if r := runCLIIn(t, work, env, "ext", "new", "my-provider", "--kind", "provider", "--sdk", next); r.code != 0 || !strings.Contains(r.stdout, "pluxy ext dev .") {
		t.Fatalf("ext new: %s", r)
	}
	folder := filepath.Join(work, "my-provider")

	otherPID := replyPID(t, base, "fake-model")
	if got := extensionPID(t, base, "test/other"); got != otherPID {
		t.Fatalf("status gives test/other pid %d; its reply says %d", got, otherPID)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	dev := exec.CommandContext(ctx, filepath.Join(binDir, "pluxy"), "ext", "dev", ".")
	dev.Dir, dev.Env = folder, env
	out, errs := &coreLog{}, &coreLog{}
	outW := &lineWriter{fn: func(line string) { t.Logf("dev stdout: %s", line); out.add(line) }}
	errW := &lineWriter{fn: func(line string) { t.Logf("dev stderr: %s", line); errs.add(line) }}
	dev.Stdout, dev.Stderr = outW, errW
	testenv.Interruptible(dev)
	if err := dev.Start(); err != nil {
		t.Fatal(err)
	}
	exited := make(chan error, 1)
	go func() { exited <- dev.Wait() }()
	t.Cleanup(func() {
		cancel()
		<-exited
	})

	waitLine(t, errs, "local/my-provider 0.1.0 is on trial from "+folder)
	waitLine(t, errs, "Ctrl-C removes it")
	if code, body := ask(t, base, "my-provider-model"); code != 200 || !strings.Contains(body, "Hello from local/my-provider.") {
		t.Fatalf("the new provider: %d %s", code, body)
	}
	waitLine(t, out, "answering my-provider-model for account dev-1")

	var pkgs mgmt.PackagesReply
	manage(t, base, "GET", "/packages", nil, &pkgs)
	i := slices.IndexFunc(pkgs.Packages, func(p mgmt.Package) bool { return p.ID == "local/my-provider" })
	if i < 0 || !pkgs.Packages[i].Trial || pkgs.Packages[i].Source.Path != folder {
		t.Fatalf("GET /packages: %+v", pkgs.Packages)
	}
	if saved, _ := os.ReadFile(filepath.Join(pkgDir, "packages.json")); !strings.Contains(string(saved), "test/other") || strings.Contains(string(saved), "local/my-provider") {
		t.Fatalf("packages.json holds the trial, or not the installed package:\n%s", saved)
	}

	src := filepath.Join(folder, "main.go")
	code, err := os.ReadFile(src)
	if err != nil {
		t.Fatal(err)
	}
	edited := strings.Replace(string(code), "Hello from local/my-provider.", "Edited while it ran.", 1)
	if edited == string(code) {
		t.Fatal("main.go does not hold the reply text")
	}
	if err := os.WriteFile(src, []byte(edited), 0o644); err != nil {
		t.Fatal(err)
	}
	waitLine(t, errs, "building local/my-provider")
	waitLine(t, errs, "reloaded local/my-provider 0.1.0")
	if code, body := ask(t, base, "my-provider-model"); code != 200 || !strings.Contains(body, "Edited while it ran.") {
		t.Fatalf("after the edit: %d %s", code, body)
	}
	if pid := replyPID(t, base, "fake-model"); pid != otherPID {
		t.Fatalf("test/other answered from pid %d after the reload, %d before: it was restarted", pid, otherPID)
	}
	if pid := extensionPID(t, base, "test/other"); pid != otherPID {
		t.Fatalf("status gives test/other pid %d after the reload, %d before", pid, otherPID)
	}

	if err := os.WriteFile(src, []byte(edited+"\nfunc broken( {\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	waitLine(t, errs, "go build failed")
	waitLine(t, errs, "local/my-provider keeps running its last good build")
	if code, body := ask(t, base, "my-provider-model"); code != 200 || !strings.Contains(body, "Edited while it ran.") {
		t.Fatalf("after a failed build: %d %s", code, body)
	}

	if err := testenv.Interrupt(dev.Process); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-exited:
		exited <- err
		if code := dev.ProcessState.ExitCode(); code != 130 {
			t.Fatalf("pluxy ext dev after Ctrl-C: %v, want exit 130", err)
		}
	case <-time.After(time.Minute):
		t.Fatal("pluxy ext dev did not exit after Ctrl-C")
	}
	waitLine(t, errs, "removed the trial of local/my-provider")
	pkgs = mgmt.PackagesReply{}
	manage(t, base, "GET", "/packages", nil, &pkgs)
	if slices.ContainsFunc(pkgs.Packages, func(p mgmt.Package) bool { return p.ID == "local/my-provider" }) ||
		!slices.ContainsFunc(pkgs.Packages, func(p mgmt.Package) bool { return p.ID == "test/other" }) {
		t.Fatalf("after Ctrl-C: %+v", pkgs.Packages)
	}
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		if _, err := os.Stat(filepath.Join(pkgDir, ".trial", "local")); os.IsNotExist(err) {
			break
		} else if time.Now().After(deadline) {
			t.Fatalf("the trial's files are left: %v", err)
		}
	}
	if pid := replyPID(t, base, "fake-model"); pid != otherPID {
		t.Fatalf("test/other answered from pid %d after the trial was removed, %d before", pid, otherPID)
	}
}
