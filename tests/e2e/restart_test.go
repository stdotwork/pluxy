package e2e

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/internal/testenv"
)

type restartable struct {
	*upstream
	base, config string
	logs         *coreLog
}

func restartableConfig(t *testing.T, u *upstream, listen string) []byte {
	t.Helper()
	b, err := json.Marshal(noCatalogueRefresh(map[string]any{
		"listen":         listen,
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
	}))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func startRestartable(t *testing.T) *restartable {
	t.Helper()
	return startRestartableProgram(t, filepath.Join(binDir, "pluxy"))
}

func startRestartableProgram(t *testing.T, program string) *restartable {
	t.Helper()
	u := newUpstream(t)
	u.respond = u.streamReply
	config := filepath.Join(t.TempDir(), "config.json")
	content := func(port int) []byte { return restartableConfig(t, u, fmt.Sprintf("127.0.0.1:%d", port)) }
	base, _, logs := startOnFreePort(t, program, config, content)
	return &restartable{u, base, config, logs}
}

func (c *restartable) startStream(t *testing.T) (ended <-chan string) {
	t.Helper()
	resp := post(t, context.Background(), c.base, clientKey, `{"model":"gpt-4o","stream":true,"messages":[{"role":"user","content":"hi"}]}`)
	r := bufio.NewReader(resp.Body)
	first, err := r.ReadString('\n')
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("starting a stream: %d %q, %v", resp.StatusCode, first, err)
	}
	text := make(chan string, 1)
	go func() {
		defer resp.Body.Close()
		rest, err := io.ReadAll(r)
		if err != nil {
			rest = fmt.Appendf(rest, "\nstream cut: %v", err)
		}
		text <- first + string(rest)
	}()
	return text
}

func (c *restartable) cli(t *testing.T, command string) <-chan cliResult {
	t.Helper()
	env := append([]string{"PATH=" + os.Getenv("PATH")}, testHomeEnv(t.TempDir())...)
	dir := t.TempDir()
	done := make(chan cliResult, 1)
	go func() { done <- runCLIIn(t, dir, env, command, "--config", c.config) }()
	return done
}

func (c *restartable) askForNewConnections() (stop func() (answered int, failed []string)) {
	quit, done := make(chan struct{}), make(chan struct{})
	client := &http.Client{Transport: &http.Transport{DisableKeepAlives: true}, Timeout: time.Minute}
	var answered int
	var failed []string
	go func() {
		defer close(done)
		for {
			select {
			case <-quit:
				return
			case <-time.After(5 * time.Millisecond):
			}
			resp, err := client.Get(c.base + "/healthz")
			if err != nil {
				failed = append(failed, err.Error())
				continue
			}
			resp.Body.Close()
			answered++
		}
	}()
	return func() (int, []string) {
		close(quit)
		<-done
		return answered, failed
	}
}

func TestRestartLetsStreamsFinishAndRefusesNobody(t *testing.T) {
	t.Parallel()
	c := startRestartable(t)
	stream := c.startStream(t)
	stopAsking := c.askForNewConnections()

	first := c.cli(t, "restart")
	c.logs.waitFor(t, "restart asked for")
	second := c.cli(t, "restart")
	time.Sleep(2 * time.Second)
	if len(first)+len(second) > 0 {
		t.Error("pluxy restart returned while core still served the old stream")
	}
	if len(stream) > 0 {
		t.Error("the restart ended a running stream")
	}

	close(c.release)
	if got := <-stream; !strings.Contains(got, "world!") || !strings.Contains(got, "data: [DONE]") || strings.Contains(got, "stream cut") {
		t.Errorf("the stream that ran when pluxy restart was asked for:\n%s", got)
	}
	for _, done := range []<-chan cliResult{first, second} {
		if r := <-done; r.code != 0 {
			t.Errorf("pluxy restart: exit %d\n%s%s", r.code, r.stdout, r.stderr)
		}
	}
	if n := c.logs.count("pluxy: listening on "); n != 2 {
		t.Errorf("core started listening %d times by the time pluxy restart returned, want 2", n)
	}
	if r := <-c.cli(t, "status"); r.code != 0 {
		t.Errorf("pluxy status right after pluxy restart: exit %d\n%s%s", r.code, r.stdout, r.stderr)
	}
	if answered, failed := stopAsking(); answered == 0 || len(failed) > 0 {
		t.Errorf("around the restart %d new connections were answered and %d failed: %.300q", answered, len(failed), failed)
	}
}

func TestStopWhileARestartWaitsStopsCore(t *testing.T) {
	t.Parallel()
	c := startRestartable(t)
	c.startStream(t)
	if code, b := tryCall(c.base, managementKey, http.MethodPost, "/restart"); code != http.StatusAccepted {
		t.Fatalf("POST /restart: %d %s", code, b)
	}
	c.logs.waitFor(t, "restart asked for")
	stopped := c.cli(t, "stop")
	c.logs.waitFor(t, "stop asked for")
	close(c.release)
	if r := <-stopped; r.code != 0 {
		t.Fatalf("pluxy stop while core waited to restart: exit %d\n%s%s", r.code, r.stdout, r.stderr)
	}
	time.Sleep(time.Second)
	if n := c.logs.count("pluxy: listening on "); n != 1 {
		t.Errorf("core listened %d times: it restarted instead of stopping", n)
	}
}

func TestASignalWhileARestartEndsRequestsStopsCore(t *testing.T) {
	t.Parallel()
	u := newUpstream(t)
	u.respond = u.streamReply
	config := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(config, restartableConfig(t, u, fmt.Sprintf("127.0.0.1:%d", freePort(t))), 0o600); err != nil {
		t.Fatal(err)
	}
	base, logs, stop, err := startCoreStoppable(t, filepath.Join(binDir, "pluxy"), "-config", config, "-listen", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	c := &restartable{u, base, config, logs}
	c.startStream(t)
	if code, b := tryCall(c.base, managementKey, http.MethodPost, "/restart"); code != http.StatusAccepted {
		t.Fatalf("POST /restart: %d %s", code, b)
	}
	c.logs.waitFor(t, "shutting down")
	time.AfterFunc(500*time.Millisecond, func() { close(c.release) })
	stop()
	if n := c.logs.count("pluxy: listening on "); n != 1 {
		t.Errorf("core listened %d times: it started again after the signal to stop", n)
	}
}

func TestCommandsReachCoreWhileATLSChangeWaitsForARestart(t *testing.T) {
	t.Parallel()
	c := startRestartable(t)
	dir := t.TempDir()
	cert, key := filepath.Join(dir, "cert.pem"), filepath.Join(dir, "key.pem")
	pair := newTestCert(t, "pluxy")
	pair.write(t, cert, key)
	run := func(args ...string) string {
		t.Helper()
		r := runCLI(t, nil, append(args, "--config", c.config)...)
		if r.code != 0 {
			t.Fatalf("pluxy %s: %s", strings.Join(args, " "), r)
		}
		return r.stdout + r.stderr
	}
	serves := func(scheme string) {
		t.Helper()
		url := scheme + strings.TrimPrefix(c.base, "http")
		resp, err := tlsClient(pair.pool).Get(url + "/healthz")
		if err != nil || resp.StatusCode != http.StatusOK {
			t.Fatalf("%s/healthz: %v %v", url, resp, err)
		}
		resp.Body.Close()
	}

	run("settings", "set", "tls.cert="+cert, "tls.key="+key, "tls.enable=true")
	run("status")
	run("restart")
	serves("https")

	run("settings", "set", "tls.enable=false")
	run("status")
	run("restart")
	serves("http")

	b, err := os.ReadFile(c.config)
	if err != nil {
		t.Fatal(err)
	}
	var cfg map[string]any
	if err := json.Unmarshal(b, &cfg); err != nil {
		t.Fatal(err)
	}
	cfg["tls"].(map[string]any)["enable"] = true
	if b, err = json.Marshal(cfg); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(c.config, b, 0o600); err != nil {
		t.Fatal(err)
	}
	run("status")
	run("stop")
}

func copyProgram(t *testing.T, to string) {
	t.Helper()
	body, err := os.ReadFile(filepath.Join(binDir, testenv.Exe("pluxy")))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(to+".new", body, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(to+".new", to); err != nil {
		t.Fatal(err)
	}
}

func TestRestartRunsTheProgramPutInPlaceOfTheRunningOne(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("Windows cannot start another program in place of the running one")
	}
	for name, replace := range map[string]func(t *testing.T, program string){
		"the file replaced": copyProgram,
		"the folder replaced": func(t *testing.T, program string) {
			if err := os.Rename(filepath.Dir(program), filepath.Dir(program)+".old"); err != nil {
				t.Fatal(err)
			}
			copyProgram(t, program)
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			program := filepath.Join(t.TempDir(), "installed", "pluxy")
			copyProgram(t, program)
			c := startRestartableProgram(t, program)
			starting := "pluxy: restart: starting " + program
			stream := c.startStream(t)
			stopAsking := c.askForNewConnections()

			replace(t, program)
			done := c.cli(t, "restart")
			c.logs.waitFor(t, "restart asked for")
			time.Sleep(time.Second)
			if len(done) > 0 || c.logs.count(starting) > 0 {
				t.Error("core restarted while it still served a stream")
			}
			close(c.release)
			if got := <-stream; !strings.Contains(got, "data: [DONE]") || strings.Contains(got, "stream cut") {
				t.Errorf("the stream that ran when the program was replaced:\n%s", got)
			}
			if r := <-done; r.code != 0 {
				t.Errorf("pluxy restart: exit %d\n%s%s", r.code, r.stdout, r.stderr)
			}
			if n := c.logs.count(starting); n != 1 {
				t.Errorf("core started the new program %d times, want 1", n)
			}
			if r := <-c.cli(t, "restart"); r.code != 0 {
				t.Errorf("a second pluxy restart: exit %d\n%s%s", r.code, r.stdout, r.stderr)
			}
			if n := c.logs.count(starting); n != 1 {
				t.Errorf("a restart with no new program started a program again (%d times)", n)
			}
			if answered, failed := stopAsking(); answered == 0 || len(failed) > 0 {
				t.Errorf("around the restarts %d new connections were answered and %d failed: %.300q", answered, len(failed), failed)
			}
		})
	}
}

func TestRestartRefusesAReplacedProgramThatDoesNotRun(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("Windows cannot start another program in place of the running one")
	}
	program := filepath.Join(t.TempDir(), "pluxy")
	copyProgram(t, program)
	c := startRestartableProgram(t, program)
	if err := os.Remove(program); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(program, []byte("half a download"), 0o755); err != nil {
		t.Fatal(err)
	}
	if r := <-c.cli(t, "restart"); r.code == 0 || !strings.Contains(r.stderr, "the new one does not run") {
		t.Errorf("pluxy restart: exit %d\n%s%s", r.code, r.stdout, r.stderr)
	}
	if r := <-c.cli(t, "status"); r.code != 0 {
		t.Errorf("pluxy status after the refusal: exit %d\n%s%s", r.code, r.stdout, r.stderr)
	}
}
