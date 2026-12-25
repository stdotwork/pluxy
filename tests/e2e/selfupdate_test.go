//go:build unix

package e2e

import (
	"archive/tar"
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/internal/packages"
	"github.com/stdotwork/pluxy/internal/testenv"
	mgmt "github.com/stdotwork/pluxy/management"
)

type releaseSite struct {
	*httptest.Server
	key    packages.KeyPair
	dir    string
	builds map[string]string

	mu     sync.Mutex
	latest string
	files  map[string][]byte
}

const releasePlatform = runtime.GOOS + "/" + runtime.GOARCH

func fakeReleases(t *testing.T) *releaseSite {
	t.Helper()
	s, err := newReleaseSite(testenv.Dir(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	return s
}

func newReleaseSite(dir string) (*releaseSite, error) {
	key, err := packages.GenerateKey()
	if err != nil {
		return nil, err
	}
	s := &releaseSite{key: key, dir: dir, builds: map[string]string{}, files: map[string][]byte{}}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		defer s.mu.Unlock()
		if r.URL.Path == "/o/pluxy/releases/latest" {
			http.Redirect(w, r, "/o/pluxy/releases/tag/v"+s.latest, http.StatusFound)
			return
		}
		body, ok := s.files[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		w.Write(body)
	}))
	_, public, _ := strings.Cut(strings.TrimSpace(key.Public), "\n")
	versions := []string{"1.0.0", "1.1.0"}
	errs := make([]error, len(versions))
	var wg sync.WaitGroup
	for i, v := range versions {
		out := filepath.Join(s.dir, v, "pluxy")
		s.builds[v] = out
		wg.Go(func() {
			ldflags := "-X github.com/stdotwork/pluxy/internal/buildinfo.Version=" + v +
				" -X github.com/stdotwork/pluxy/internal/selfupdate.Site=" + s.URL + "/o/pluxy" +
				" -X github.com/stdotwork/pluxy/internal/selfupdate.ReleaseKey=" + public
			if msg, err := exec.Command("go", "build", "-buildvcs=false", "-ldflags", ldflags, "-o", out, "../../cmd/pluxy").CombinedOutput(); err != nil {
				errs[i] = fmt.Errorf("building pluxy %s: %w\n%s", v, err, msg)
			}
		})
	}
	wg.Wait()
	if err := errors.Join(errs...); err != nil {
		s.Close()
		return nil, err
	}
	return s, nil
}

func (s *releaseSite) archive(t *testing.T, version string) []byte {
	t.Helper()
	program, err := os.ReadFile(s.builds[version])
	if err != nil {
		t.Fatal(err)
	}
	top := "pluxy-" + version + "-" + strings.ReplaceAll(releasePlatform, "/", "-") + "/"
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, f := range []struct {
		name string
		mode int64
		body []byte
	}{
		{top + "pluxy", 0o755, program},
		{top + "bundled/index.json", 0o644, []byte(`{"registry_version":1,"packages":{}}`)},
		{top + "THIRD_PARTY_NOTICES.md", 0o644, []byte("notices " + version)},
	} {
		if err := tw.WriteHeader(&tar.Header{Name: f.name, Mode: f.mode, Size: int64(len(f.body)), Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write(f.body); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func (s *releaseSite) publish(t *testing.T, version string, archive []byte, signer packages.KeyPair) {
	t.Helper()
	name := "pluxy-" + version + "-" + strings.ReplaceAll(releasePlatform, "/", "-") + ".tar.gz"
	sum := sha256.Sum256(archive)
	sums := []byte(hex.EncodeToString(sum[:]) + "  " + name + "\n")
	sig, err := packages.Sign([]byte(signer.Secret), sums, "SHA256SUMS", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	base := "/o/pluxy/releases/download/v" + version + "/"
	s.files[base+name] = archive
	s.files[base+"SHA256SUMS"] = sums
	s.files[base+"SHA256SUMS.sig"] = sig
	s.latest = version
}

type coreInstall struct {
	dir, link, program string
}

func installRelease(t *testing.T, s *releaseSite, version string) coreInstall {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(root, "share", "pluxy-core")
	if err := os.MkdirAll(filepath.Join(dir, "bundled"), 0o755); err != nil {
		t.Fatal(err)
	}
	program, err := os.ReadFile(s.builds[version])
	if err != nil {
		t.Fatal(err)
	}
	files := map[string][]byte{
		"pluxy":                  program,
		"bundled/index.json":     []byte(`{"registry_version":1,"packages":{}}`),
		"THIRD_PARTY_NOTICES.md": []byte("notices " + version),
	}
	for name, body := range files {
		mode := os.FileMode(0o644)
		if name == "pluxy" {
			mode = 0o755
		}
		if err := os.WriteFile(filepath.Join(dir, name), body, mode); err != nil {
			t.Fatal(err)
		}
	}
	link := filepath.Join(root, "bin", "pluxy")
	if err := os.MkdirAll(filepath.Dir(link), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(dir, "pluxy"), link); err != nil {
		t.Fatal(err)
	}
	receipt, _ := json.Marshal(map[string]any{"format": 1, "version": version, "platform": releasePlatform, "dir": dir,
		"program": filepath.Join(dir, "pluxy"), "link": link, "files": []string{"pluxy", "bundled", "THIRD_PARTY_NOTICES.md"}})
	if err := os.WriteFile(filepath.Join(dir, "install.json"), append(receipt, '\n'), 0o644); err != nil {
		t.Fatal(err)
	}
	return coreInstall{dir: dir, link: link, program: filepath.Join(dir, "pluxy")}
}

func programSays(t *testing.T, program string) string {
	t.Helper()
	out, err := exec.Command(program, "--version").Output()
	if err != nil {
		t.Fatalf("%s --version: %v", program, err)
	}
	return strings.Join(strings.Fields(string(out))[:2], " ")
}

type runningCore struct {
	cmd  *exec.Cmd
	base string
	logs *coreLog
}

func startInstalledCore(t *testing.T, env []string, program, config string) *runningCore {
	t.Helper()
	logs := &coreLog{}
	cmd := exec.Command(program, "serve", "-config", config, "-watch-interval", "0")
	cmd.Env = env
	addr := make(chan string, 1)
	w := &lineWriter{fn: func(line string) {
		t.Logf("core: %.4096s", line)
		logs.add(line)
		if rest, ok := strings.CutPrefix(line, "pluxy: listening on "); ok {
			select {
			case addr <- rest:
			default:
			}
		}
	}}
	cmd.Stderr = w
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	exited := make(chan struct{})
	go func() {
		_ = cmd.Wait()
		w.flush()
		close(exited)
	}()
	t.Cleanup(func() {
		http.DefaultClient.CloseIdleConnections()
		_ = cmd.Process.Signal(os.Interrupt)
		select {
		case <-exited:
		case <-time.After(20 * time.Second):
			_ = cmd.Process.Kill()
			<-exited
		}
	})
	select {
	case a := <-addr:
		return &runningCore{cmd: cmd, base: a, logs: logs}
	case <-exited:
		t.Fatal("core exited before listening")
	case <-time.After(60 * time.Second):
		t.Fatal("core did not listen within a minute")
	}
	return nil
}

func (c *runningCore) get(t *testing.T, path string, out any) {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, c.base+"/v0/management"+path, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+managementKey)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(resp.Body)
		t.Fatalf("GET %s: %d %s", path, resp.StatusCode, b)
	}
	if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
		t.Fatal(err)
	}
}

func (c *runningCore) version(t *testing.T) string {
	t.Helper()
	var st mgmt.Status
	c.get(t, "/status", &st)
	return st.Version
}

func lockHolder(t *testing.T, config string) int {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(filepath.Dir(config), "credentials", ".lock"))
	if err != nil {
		t.Fatal(err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(b)))
	if err != nil {
		t.Fatalf("credentials/.lock holds %q", b)
	}
	return pid
}

func runInstalledCLI(t *testing.T, env []string, program string, args ...string) cliResult {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	r, err := execInstalledCLI(ctx, t.TempDir(), env, program, args)
	if err != nil {
		t.Fatal(err)
	}
	logInstalledCLI(t, r, args)
	return r
}

func startInstalledCLI(t *testing.T, env []string, program string, args ...string) <-chan cliResult {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	dir := t.TempDir()
	result := make(chan cliResult, 1)
	finished := make(chan struct{})
	var r cliResult
	var runErr error
	go func() {
		defer close(finished)
		r, runErr = execInstalledCLI(ctx, dir, env, program, args)
		result <- r
	}()
	t.Cleanup(func() {
		cancel()
		<-finished
		if runErr != nil {
			t.Error(runErr)
			return
		}
		logInstalledCLI(t, r, args)
	})
	return result
}

func execInstalledCLI(ctx context.Context, dir string, env []string, program string, args []string) (cliResult, error) {
	cmd := exec.CommandContext(ctx, program, args...)
	cmd.Env = env
	cmd.Dir = dir
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	code := 0
	if exit, ok := err.(*exec.ExitError); ok {
		code = exit.ExitCode()
	} else if err != nil {
		return cliResult{}, err
	}
	return cliResult{stdout.String(), stderr.String(), code}, nil
}

func logInstalledCLI(t *testing.T, r cliResult, args []string) {
	t.Helper()
	t.Logf("pluxy %s: exit %d\nstdout: %s\nstderr: %s", strings.Join(args, " "), r.code, r.stdout, r.stderr)
}

func fileDigest(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func TestSelfUpdateChecksUpdatesRestartsAndRollsBack(t *testing.T) {
	t.Parallel()
	s := fakeReleases(t)
	s.publish(t, "1.1.0", s.archive(t, "1.1.0"), s.key)
	in := installRelease(t, s, "1.0.0")

	u := newUpstream(t)
	u.respond = u.streamReply
	config := filepath.Join(t.TempDir(), "config.json")
	writeConfig(t, config, map[string]any{
		"listen":         "127.0.0.1:0",
		"client_keys":    []string{clientKey},
		"management_key": managementKeyHash,
		"extension": map[string]any{
			"manifest": filepath.Join(binDir, "pluxy-extension.json"),
			"accounts": []any{map[string]any{
				"id":         "upstream-1",
				"settings":   map[string]any{"base_url": u.URL + "/v1"},
				"credential": map[string]any{"kind": "api_key", "api_key": upstreamKey},
			}},
		},
	})
	home := t.TempDir()
	env := append(outsideContainer(), testHomeEnv(home)...)
	core := startInstalledCore(t, env, in.link, config)
	cli := append(slices.Clone(env), "PLUXY_URL="+core.base, "PLUXY_MANAGEMENT_KEY="+managementKey)
	pid := core.cmd.Process.Pid
	if got := lockHolder(t, config); got != pid {
		t.Fatalf("credentials/.lock names process %d, core is %d", got, pid)
	}
	configBefore := fileDigest(t, config)

	r := runInstalledCLI(t, cli, in.link, "update", "--check", "--json")
	var view mgmt.CoreUpdate
	if err := json.Unmarshal([]byte(r.stdout), &view); r.code != 0 || err != nil {
		t.Fatalf("update --check: exit %d, %v", r.code, err)
	}
	if view.Version != "1.0.0" || view.Latest != "1.1.0" || !view.Newer || !view.Install.Updatable || view.Install.Kind != "installer" || view.Previous != "" {
		t.Fatalf("update --check before updating: %+v", view)
	}
	if programSays(t, in.program) != "pluxy 1.0.0" {
		t.Fatal("--check changed the program")
	}

	stream := make(chan string, 1)
	go func() {
		req, _ := http.NewRequest(http.MethodPost, core.base+"/v1/chat/completions",
			strings.NewReader(`{"model":"gpt-4o","stream":true,"messages":[{"role":"user","content":"hi"}]}`))
		req.Header.Set("Authorization", "Bearer "+clientKey)
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			stream <- "error: " + err.Error()
			return
		}
		defer resp.Body.Close()
		var text strings.Builder
		sc := bufio.NewScanner(resp.Body)
		for sc.Scan() {
			text.WriteString(sc.Text() + "\n")
		}
		if err := sc.Err(); err != nil {
			text.WriteString("error: " + err.Error())
		}
		stream <- fmt.Sprintf("%d\n%s", resp.StatusCode, text.String())
	}()
	deadline := time.Now().Add(30 * time.Second)
	for bodies, _ := u.received(); len(bodies) == 0; bodies, _ = u.received() {
		if time.Now().After(deadline) {
			t.Fatal("the stream did not reach the upstream")
		}
		time.Sleep(20 * time.Millisecond)
	}

	updated := startInstalledCLI(t, cli, in.link, "update")
	deadline = time.Now().Add(2 * time.Minute)
	for {
		var v mgmt.CoreUpdate
		core.get(t, "/update", &v)
		if v.Task != nil && v.Task.State == mgmt.CoreUpdateFailed {
			t.Fatalf("the update failed: %s", v.Task.Error)
		}
		if v.Task != nil && v.Task.State == mgmt.CoreUpdateRestarting {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("core did not get to restarting: %+v", v)
		}
		time.Sleep(50 * time.Millisecond)
	}
	if got := programSays(t, in.program); got != "pluxy 1.1.0" {
		t.Fatalf("while core waits to restart, the install runs %q, want pluxy 1.1.0", got)
	}
	if got := programSays(t, filepath.Join(in.dir, "previous", "pluxy")); got != "pluxy 1.0.0" {
		t.Fatalf("previous/pluxy says %q, want the replaced pluxy 1.0.0", got)
	}
	time.Sleep(500 * time.Millisecond)
	if v := core.version(t); v != "1.0.0" {
		t.Fatalf("core restarted to %s while a stream was still running", v)
	}
	select {
	case got := <-stream:
		t.Fatalf("the stream ended before the upstream finished it: %s", got)
	default:
	}

	close(u.release)
	got := <-stream
	if !strings.HasPrefix(got, "200\n") || !strings.Contains(got, "world!") || !strings.Contains(got, "data: [DONE]") || strings.Contains(got, "error:") {
		t.Fatalf("the stream that ran through the update was cut or failed:\n%s", got)
	}
	r = <-updated
	if r.code != 0 || !strings.Contains(r.stdout, "Updated pluxy from 1.0.0 to 1.1.0") {
		t.Fatalf("pluxy update: exit %d\n%s%s", r.code, r.stdout, r.stderr)
	}
	if v := core.version(t); v != "1.1.0" {
		t.Fatalf("core answers as %s after the update, want 1.1.0", v)
	}
	if core.cmd.Process.Signal(syscall.Signal(0)) != nil || lockHolder(t, config) != pid {
		t.Fatalf("core is not the same process after the restart (was %d, lock names %d)", pid, lockHolder(t, config))
	}
	core.logs.waitFor(t, "restart: starting "+in.program)
	var st mgmt.Status
	core.get(t, "/status", &st)
	if !st.CanRestart {
		t.Fatal("after the update core no longer restarts itself: it takes the socket it handed itself for another program's")
	}
	resp := post(t, context.Background(), core.base, clientKey, `{"model":"gpt-4o","stream":true,"messages":[{"role":"user","content":"again"}]}`)
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), "world!") {
		t.Fatalf("a request after the restart: %d %s", resp.StatusCode, body)
	}
	var receipt struct {
		Version string   `json:"version"`
		Files   []string `json:"files"`
	}
	raw, err := os.ReadFile(filepath.Join(in.dir, "install.json"))
	if err != nil || json.Unmarshal(raw, &receipt) != nil || receipt.Version != "1.1.0" || !strings.Contains(strings.Join(receipt.Files, ","), "previous") {
		t.Fatalf("install.json after the update: %s, %v", raw, err)
	}

	r = runInstalledCLI(t, cli, in.link, "update", "--rollback")
	if r.code != 0 || !strings.Contains(r.stdout, "Rolled pluxy back from 1.1.0 to 1.0.0") {
		t.Fatalf("pluxy update --rollback: exit %d\n%s%s", r.code, r.stdout, r.stderr)
	}
	if v := core.version(t); v != "1.0.0" {
		t.Fatalf("core answers as %s after the rollback, want 1.0.0", v)
	}
	if lockHolder(t, config) != pid {
		t.Fatal("core is not the same process after the rollback")
	}
	if got := programSays(t, in.program); got != "pluxy 1.0.0" {
		t.Fatalf("after the rollback the install runs %q", got)
	}
	if got := programSays(t, filepath.Join(in.dir, "previous", "pluxy")); got != "pluxy 1.1.0" {
		t.Fatalf("after the rollback previous/ holds %q, want pluxy 1.1.0", got)
	}
	listening := core.logs.count("pluxy: listening on ")
	r = runInstalledCLI(t, cli, in.link, "restart")
	if r.code != 0 {
		t.Fatalf("pluxy restart after the rollback: exit %d\n%s%s", r.code, r.stdout, r.stderr)
	}
	core.base = core.logs.nextListen(t, listening)
	cli = append(slices.Clone(env), "PLUXY_URL="+core.base, "PLUXY_MANAGEMENT_KEY="+managementKey)
	if v := core.version(t); v != "1.0.0" || lockHolder(t, config) != pid {
		t.Fatalf("after pluxy restart core answers as %s from pid %d, want 1.0.0 from %d", v, lockHolder(t, config), pid)
	}

	other, err := packages.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	s.publish(t, "1.2.0", s.archive(t, "1.1.0"), other)
	r = runInstalledCLI(t, cli, in.link, "update")
	if r.code != 6 || !strings.Contains(r.stderr, "not signed by the pluxy release key") {
		t.Fatalf("an update signed by another key: exit %d\n%s%s", r.code, r.stdout, r.stderr)
	}
	if got := programSays(t, in.program); got != "pluxy 1.0.0" || core.version(t) != "1.0.0" {
		t.Fatalf("a refused update changed what runs: %s", got)
	}
	if fileDigest(t, config) != configBefore {
		t.Error("the config file changed through the update and rollback")
	}
	var after mgmt.CoreUpdate
	core.get(t, "/update", &after)
	if after.Last == nil || after.Last.Action != "rollback" || after.Last.From != "1.1.0" || after.Last.To != "1.0.0" || after.Previous != "1.1.0" {
		t.Errorf("GET /update after the rollback: %+v", after)
	}
}

func TestSelfUpdateStopWhileCoreWaitsToRestartStopsIt(t *testing.T) {
	t.Parallel()
	s := fakeReleases(t)
	s.publish(t, "1.1.0", s.archive(t, "1.1.0"), s.key)
	in := installRelease(t, s, "1.0.0")
	u := newUpstream(t)
	u.respond = u.streamReply
	config := filepath.Join(t.TempDir(), "config.json")
	writeConfig(t, config, map[string]any{
		"listen":         "127.0.0.1:0",
		"client_keys":    []string{clientKey},
		"management_key": managementKeyHash,
		"extension": map[string]any{
			"manifest": filepath.Join(binDir, "pluxy-extension.json"),
			"accounts": []any{map[string]any{
				"id":         "upstream-1",
				"settings":   map[string]any{"base_url": u.URL + "/v1"},
				"credential": map[string]any{"kind": "api_key", "api_key": upstreamKey},
			}},
		},
	})
	env := append(outsideContainer(), testHomeEnv(t.TempDir())...)
	core := startInstalledCore(t, env, in.link, config)
	cli := append(slices.Clone(env), "PLUXY_URL="+core.base, "PLUXY_MANAGEMENT_KEY="+managementKey)
	go func() {
		req, _ := http.NewRequest(http.MethodPost, core.base+"/v1/chat/completions",
			strings.NewReader(`{"model":"gpt-4o","stream":true,"messages":[{"role":"user","content":"hi"}]}`))
		req.Header.Set("Authorization", "Bearer "+clientKey)
		req.Header.Set("Content-Type", "application/json")
		if resp, err := http.DefaultClient.Do(req); err == nil {
			io.Copy(io.Discard, resp.Body)
			resp.Body.Close()
		}
	}()
	deadline := time.Now().Add(30 * time.Second)
	for bodies, _ := u.received(); len(bodies) == 0; bodies, _ = u.received() {
		if time.Now().After(deadline) {
			t.Fatal("the stream did not reach the upstream")
		}
		time.Sleep(20 * time.Millisecond)
	}
	startInstalledCLI(t, cli, in.link, "update")
	deadline = time.Now().Add(2 * time.Minute)
	for {
		var v mgmt.CoreUpdate
		core.get(t, "/update", &v)
		if v.Task != nil && v.Task.State == mgmt.CoreUpdateRestarting {
			break
		}
		if v.Task != nil && v.Task.State == mgmt.CoreUpdateFailed || time.Now().After(deadline) {
			t.Fatalf("core did not get to restarting: %+v", v.Task)
		}
		time.Sleep(50 * time.Millisecond)
	}
	stopped := startInstalledCLI(t, cli, in.link, "stop")
	core.logs.waitFor(t, "stop asked for")
	close(u.release)
	r := <-stopped
	if r.code != 0 {
		t.Fatalf("pluxy stop while core waited to restart: exit %d\n%s%s", r.code, r.stdout, r.stderr)
	}
	deadline = time.Now().Add(20 * time.Second)
	for core.cmd.Process.Signal(syscall.Signal(0)) == nil {
		if time.Now().After(deadline) {
			t.Fatal("core still runs 20s after pluxy stop: it restarted instead of stopping")
		}
		time.Sleep(50 * time.Millisecond)
	}
	if got := programSays(t, in.program); got != "pluxy 1.1.0" {
		t.Errorf("after the stop the install runs %q, want the installed 1.1.0 for the next start", got)
	}
}

func TestSelfUpdateWhileARestartWaitsRestartsIntoTheNewVersion(t *testing.T) {
	t.Parallel()
	s := fakeReleases(t)
	s.publish(t, "1.1.0", s.archive(t, "1.1.0"), s.key)
	in := installRelease(t, s, "1.0.0")
	u := newUpstream(t)
	u.respond = u.streamReply
	config := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(config, restartableConfig(t, u, "127.0.0.1:0"), 0o600); err != nil {
		t.Fatal(err)
	}
	env := append(outsideContainer(), testHomeEnv(t.TempDir())...)
	core := startInstalledCore(t, env, in.link, config)
	cli := append(slices.Clone(env), "PLUXY_URL="+core.base, "PLUXY_MANAGEMENT_KEY="+managementKey)
	stream := (&restartable{upstream: u, base: core.base}).startStream(t)
	restarted := startInstalledCLI(t, cli, in.link, "restart")
	core.logs.waitFor(t, "restart asked for")
	updated := startInstalledCLI(t, cli, in.link, "update")
	core.logs.waitFor(t, "pluxy 1.1.0 is installed")
	close(u.release)
	if got := <-stream; !strings.Contains(got, "data: [DONE]") {
		t.Errorf("the stream that ran through the restart and the update:\n%s", got)
	}
	if r := <-updated; r.code != 0 || !strings.Contains(r.stdout, "Updated pluxy from 1.0.0 to 1.1.0") {
		t.Errorf("pluxy update while a restart waited: exit %d\n%s%s", r.code, r.stdout, r.stderr)
	}
	if r := <-restarted; r.code != 0 {
		t.Errorf("pluxy restart with an update installed while it waited: exit %d\n%s%s", r.code, r.stdout, r.stderr)
	}
	if v := core.version(t); v != "1.1.0" {
		t.Errorf("core answers as %s, want 1.1.0", v)
	}
}

func TestSelfUpdateServesTheConnectionsAlreadyAccepted(t *testing.T) {
	t.Parallel()
	s := fakeReleases(t)
	s.publish(t, "1.1.0", s.archive(t, "1.1.0"), s.key)
	in := installRelease(t, s, "1.0.0")
	config := filepath.Join(t.TempDir(), "config.json")
	writeConfig(t, config, map[string]any{"listen": "127.0.0.1:0", "client_keys": []string{clientKey}, "management_key": managementKeyHash})
	env := append(outsideContainer(), testHomeEnv(t.TempDir())...)
	core := startInstalledCore(t, env, in.link, config)
	conns := make([]net.Conn, 20)
	for i := range conns {
		conn, err := net.Dial("tcp", strings.TrimPrefix(core.base, "http://"))
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		conns[i] = conn
	}
	updated := startInstalledCLI(t, append(slices.Clone(env), "PLUXY_URL="+core.base, "PLUXY_MANAGEMENT_KEY="+managementKey), in.link, "update")
	core.logs.waitFor(t, "pluxy 1.1.0 is installed")
	time.Sleep(50 * time.Millisecond)
	replies := map[string]int{}
	for _, conn := range conns {
		_ = conn.SetDeadline(time.Now().Add(20 * time.Second))
		_, _ = io.WriteString(conn, "GET /healthz HTTP/1.0\r\n\r\n")
		b, _ := io.ReadAll(conn)
		reply, _, _ := strings.Cut(string(b), "\r\n")
		replies[reply]++
	}
	if replies["HTTP/1.0 200 OK"] != len(conns) {
		t.Errorf("replies on the connections opened before the update: %v", replies)
	}
	if r := <-updated; r.code != 0 {
		t.Errorf("pluxy update: exit %d\n%s%s", r.code, r.stdout, r.stderr)
	}
}

func TestSelfUpdateWithNoCoreRunningUpdatesTheProgramItself(t *testing.T) {
	t.Parallel()
	s := fakeReleases(t)
	s.publish(t, "1.1.0", s.archive(t, "1.1.0"), s.key)
	in := installRelease(t, s, "1.0.0")
	env := append(outsideContainer(), testHomeEnv(t.TempDir())...)
	env = append(env, "PLUXY_HOME="+t.TempDir())
	cutOffUpdate(t, s, in)

	r := runInstalledCLI(t, env, in.link, "update")
	if r.code != 0 || !strings.Contains(r.stdout, "Updated pluxy from 1.0.0 to 1.1.0. pluxy is not running here") {
		t.Fatalf("pluxy update with no core, after an update cut off part way: exit %d\n%s%s", r.code, r.stdout, r.stderr)
	}
	if got := programSays(t, in.link); got != "pluxy 1.1.0" {
		t.Fatalf("the link runs %q after the update", got)
	}
	if got := programSays(t, filepath.Join(in.dir, "previous", "pluxy")); got != "pluxy 1.0.0" {
		t.Fatalf("previous/ holds %q after the update, want the 1.0.0 the cut-off update put back", got)
	}
	r = runInstalledCLI(t, env, in.link, "update", "--check", "--json")
	var view mgmt.CoreUpdate
	if err := json.Unmarshal([]byte(r.stdout), &view); r.code != 0 || err != nil {
		t.Fatalf("update --check with no core: exit %d, %v\n%s", r.code, err, r.stderr)
	}
	if !view.Install.Updatable || view.Install.Kind != "installer" || view.Install.Dir != in.dir || view.Previous != "1.0.0" {
		t.Errorf("update --check with no core: %+v", view)
	}
	r = runInstalledCLI(t, env, in.link, "update")
	if r.code != 0 || !strings.Contains(r.stdout, "pluxy 1.1.0 is up to date") {
		t.Fatalf("pluxy update when up to date: exit %d\n%s%s", r.code, r.stdout, r.stderr)
	}
	r = runInstalledCLI(t, env, in.link, "update", "--rollback")
	if r.code != 0 || !strings.Contains(r.stdout, "Rolled back pluxy from 1.1.0 to 1.0.0") {
		t.Fatalf("pluxy update --rollback with no core: exit %d\n%s%s", r.code, r.stdout, r.stderr)
	}
	if got := programSays(t, in.link); got != "pluxy 1.0.0" {
		t.Fatalf("the link runs %q after the rollback", got)
	}
	r = runInstalledCLI(t, env, filepath.Join(binDir, "pluxy"), "update")
	if r.code != 6 || !strings.Contains(r.stderr, "built from source") {
		t.Fatalf("pluxy update from a source build: exit %d\n%s%s", r.code, r.stdout, r.stderr)
	}
}

func (l *coreLog) nextListen(t *testing.T, seen int) string {
	t.Helper()
	const prefix = "pluxy: listening on "
	deadline := time.Now().Add(30 * time.Second)
	for {
		l.mu.Lock()
		n := 0
		for _, line := range l.lines {
			if rest, ok := strings.CutPrefix(line, prefix); ok {
				if n++; n > seen {
					l.mu.Unlock()
					return rest
				}
			}
		}
		l.mu.Unlock()
		if time.Now().After(deadline) {
			t.Fatal("core did not listen again within 30s of pluxy restart")
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func cutOffUpdate(t *testing.T, s *releaseSite, in coreInstall) {
	t.Helper()
	st := filepath.Join(in.dir, ".pluxy-update-cut")
	newer, err := os.ReadFile(s.builds["1.1.0"])
	if err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string][]byte{
		"new/pluxy":                  newer,
		"new/bundled/index.json":     []byte(`{"registry_version":1,"packages":{}}`),
		"new/THIRD_PARTY_NOTICES.md": []byte("notices 1.1.0"),
		"new/install.json":           []byte(`{}`),
		"plan.json":                  []byte(`{"program":"pluxy","old":["pluxy","bundled","THIRD_PARTY_NOTICES.md","install.json"],"new":["THIRD_PARTY_NOTICES.md","bundled","pluxy","install.json"]}`),
	} {
		p := filepath.Join(st, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, body, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(filepath.Join(st, "old"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"bundled", "THIRD_PARTY_NOTICES.md", "install.json"} {
		if err := os.Rename(filepath.Join(in.dir, name), filepath.Join(st, "old", name)); err != nil {
			t.Fatal(err)
		}
	}
}

func outsideContainer() []string {
	return slices.DeleteFunc(os.Environ(), func(kv string) bool {
		return strings.HasPrefix(kv, "container=") || strings.HasPrefix(kv, "KUBERNETES_SERVICE_HOST=")
	})
}
