//go:build linux

package e2e

import (
	"encoding/json"
	"io"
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

const cpaClientKeyE2E = "sk-cpa-test-1"

func noKeepAlive() *http.Client {
	return &http.Client{Timeout: 10 * time.Second, Transport: &http.Transport{DisableKeepAlives: true, Proxy: nil}}
}

func getAt(t *testing.T, addr, path, key string) (int, string) {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, "http://"+addr+path, nil)
	if err != nil {
		t.Fatal(err)
	}
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	resp, err := noKeepAlive().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}

func chatAt(t *testing.T, addr, key string) (int, string) {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, "http://"+addr+"/v1/chat/completions",
		strings.NewReader(`{"model":"gpt-4o","messages":[{"role":"user","content":"hi"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+key)
	resp, err := noKeepAlive().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}

func pidsRunning(dir string) []int {
	entries, _ := os.ReadDir("/proc")
	var out []int
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		exe, err := os.Readlink(filepath.Join("/proc", e.Name(), "exe"))
		if err == nil && strings.HasPrefix(exe, dir+string(filepath.Separator)) {
			out = append(out, pid)
		}
	}
	return out
}

func killRunning(dir string) {
	for _, pid := range pidsRunning(dir) {
		_ = syscall.Kill(pid, syscall.SIGKILL)
	}
}

func waitFor(t *testing.T, what string, within time.Duration, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(within)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatalf("%s did not happen within %s", what, within)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func answeredBy(addr string) string {
	resp, err := noKeepAlive().Get("http://" + addr + "/anything")
	if err != nil {
		return ""
	}
	defer resp.Body.Close()
	var body struct {
		ServedBy string `json:"served_by"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&body)
	return body.ServedBy
}

func TestSwitchFromCPAAndBack(t *testing.T) {
	t.Parallel()
	u := answeringUpstream(t)
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cpaDir := filepath.Join(home, "cliproxyapi")
	cpaConfig := filepath.Join(cpaDir, "config.yaml")
	cpaExe := filepath.Join(cpaDir, testenv.Exe("cli-proxy-api"))
	cpaPort := freePort(t)
	cpaAddr := "127.0.0.1:" + strconv.Itoa(cpaPort)
	if err := os.MkdirAll(filepath.Join(home, ".cli-proxy-api"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(cpaDir, 0o700); err != nil {
		t.Fatal(err)
	}
	config := "host: \"127.0.0.1\"\nport: " + strconv.Itoa(cpaPort) + "\napi-keys: [" + cpaClientKeyE2E + "]\nauth-dir: \"~/.cli-proxy-api\"\n" +
		"openai-compatibility:\n  - name: \"local\"\n    base-url: \"" + u.URL + "/v1\"\n    api-key-entries:\n      - api-key: \"" + upstreamKey + "\"\n    models:\n      - name: \"gpt-4o\"\n"
	if err := os.WriteFile(cpaConfig, []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}
	program, err := os.ReadFile(filepath.Join(binDir, testenv.Exe("cli-proxy-api")))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cpaExe, program, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { killRunning(cpaDir) })

	cpa := exec.Command(cpaExe, "-config", cpaConfig)
	cpa.Dir = cpaDir
	cpa.Env = []string{"HOME=" + home, "PATH=" + os.Getenv("PATH")}
	if err := cpa.Start(); err != nil {
		t.Fatal(err)
	}
	cpaExited := make(chan struct{})
	go func() {
		_ = cpa.Wait()
		close(cpaExited)
	}()
	waitFor(t, "the fake CLIProxyAPI answering", 10*time.Second, func() bool { return answeredBy(cpaAddr) == "fake-cliproxyapi" })

	bundled := bundledRegistry(t, map[string]string{"pluxy/openai-compatible": "openai-compatible"})
	corePath := filepath.Join(t.TempDir(), "config.json")
	env := append(os.Environ(), testHomeEnv(home)...)
	var base string
	var corePort int
	for attempt := 1; ; attempt++ {
		corePort = freePort(t)
		content := `{"listen": "127.0.0.1:` + strconv.Itoa(corePort) + `", "client_keys": ["` + clientKey + `"], "management_key": "` + managementKey + `"}`
		if err := os.WriteFile(corePath, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		var logs *coreLog
		var err error
		base, logs, _, err = startCoreEnv(t, env, filepath.Join(binDir, "pluxy"), "-config", corePath, "-bundled", bundled)
		if err == nil {
			break
		}
		if attempt == 5 || !logs.contains("address already in use") {
			t.Fatal(err)
		}
	}
	coreAddr := "127.0.0.1:" + strconv.Itoa(corePort)
	installBundled(t, base, "pluxy/openai-compatible")

	type setupView struct {
		Scanning  bool       `json:"scanning"`
		ScannedAt *time.Time `json:"scanned_at"`
		Found     struct {
			Imports []struct {
				Config  string `json:"config"`
				Address string `json:"address"`
				Running *struct {
					PID int `json:"pid"`
				} `json:"running"`
				Switched *struct {
					Address string `json:"address"`
					Before  string `json:"before"`
				} `json:"switched"`
			} `json:"imports"`
		} `json:"found"`
	}
	var setup setupView
	waitFor(t, "the first scan", 30*time.Second, func() bool {
		setup = setupView{}
		return manage(t, base, http.MethodGet, "/setup", nil, &setup) == http.StatusOK && !setup.Scanning && setup.ScannedAt != nil
	})
	if len(setup.Found.Imports) != 1 || setup.Found.Imports[0].Config != "~/cliproxyapi/config.yaml" || setup.Found.Imports[0].Address != cpaAddr ||
		setup.Found.Imports[0].Running == nil || setup.Found.Imports[0].Running.PID != cpa.Process.Pid || setup.Found.Imports[0].Switched != nil {
		t.Fatalf("the scan found %+v, want the fake CLIProxyAPI (PID %d) on %s", setup.Found.Imports, cpa.Process.Pid, cpaAddr)
	}

	coreFlag := []string{"--config", corePath}
	r := runCLI(t, nil, append([]string{"switch", "cpa", "--dry-run"}, coreFlag...)...)
	if r.code != 0 || !strings.Contains(r.stdout, "The switch would:") {
		t.Fatalf("switch cpa --dry-run: %s", r)
	}
	if got := answeredBy(cpaAddr); got != "fake-cliproxyapi" {
		t.Fatalf("the dry run changed who answers on %s: %q", cpaAddr, got)
	}
	select {
	case <-cpaExited:
		t.Fatal("the dry run stopped the fake CLIProxyAPI")
	default:
	}
	if code, body := chatAt(t, cpaAddr, cpaClientKeyE2E); code != http.StatusOK || !strings.Contains(body, "fake-cliproxyapi") {
		t.Fatalf("before the switch the CPA port answers %d %s", code, body)
	}

	r = runCLI(t, nil, append([]string{"switch", "cpa", "--yes"}, coreFlag...)...)
	if r.code != 0 || !strings.Contains(r.stdout, "Done. pluxy answers on "+cpaAddr+".") {
		t.Fatalf("switch cpa --yes: %s", r)
	}
	select {
	case <-cpaExited:
	case <-time.After(15 * time.Second):
		t.Fatal("the fake CLIProxyAPI still runs after the switch")
	}
	if pids := pidsRunning(cpaDir); len(pids) != 0 {
		t.Fatalf("programs of the CLIProxyAPI folder still run: %v", pids)
	}

	code, body := chatAt(t, cpaAddr, cpaClientKeyE2E)
	if code != http.StatusOK || strings.Contains(body, "served_by") || !strings.Contains(body, "Hello") {
		t.Fatalf("a chat request to the CPA port with the CLIProxyAPI client key: %d %s", code, body)
	}
	if _, auth := u.received(); len(auth) == 0 || auth[len(auth)-1] != "Bearer "+upstreamKey {
		t.Errorf("the upstream saw authorization %v", auth)
	}
	if code, _ := chatAt(t, cpaAddr, "sk-not-a-key"); code != http.StatusUnauthorized {
		t.Errorf("an unknown key on the CPA port: status %d", code)
	}
	if code, body := chatAt(t, coreAddr, cpaClientKeyE2E); code != http.StatusOK || !strings.Contains(body, "Hello") {
		t.Errorf("the CLIProxyAPI client key on pluxy's own address: %d %s", code, body)
	}
	if code, body := chatAt(t, coreAddr, clientKey); code != http.StatusOK || !strings.Contains(body, "Hello") {
		t.Errorf("pluxy's own key on pluxy's own address: %d %s", code, body)
	}
	if code, _ := getAt(t, cpaAddr, "/healthz", ""); code != http.StatusOK {
		t.Errorf("/healthz on the CPA port: %d", code)
	}

	setup = setupView{}
	if manage(t, base, http.MethodGet, "/setup", nil, &setup) != http.StatusOK || len(setup.Found.Imports) != 1 ||
		setup.Found.Imports[0].Switched == nil || setup.Found.Imports[0].Switched.Address != cpaAddr ||
		setup.Found.Imports[0].Switched.Before != coreAddr || setup.Found.Imports[0].Running != nil {
		t.Errorf("setup after the switch: %+v", setup.Found.Imports)
	}
	if b, _ := os.ReadFile(corePath); !strings.Contains(string(b), `"listen": "`+cpaAddr+`"`) && !strings.Contains(string(b), `"listen":"`+cpaAddr+`"`) {
		t.Errorf("core's config file does not name %s as the listen address:\n%s", cpaAddr, b)
	}

	r = runCLI(t, nil, append([]string{"switch", "cpa", "--yes"}, coreFlag...)...)
	if r.code == 0 || !strings.Contains(r.stderr, "already took over") {
		t.Errorf("a second switch: %s", r)
	}

	r = runCLI(t, nil, append([]string{"switch", "back", "--yes"}, coreFlag...)...)
	if r.code != 0 || !strings.Contains(r.stdout, "Done. pluxy answers on "+coreAddr+".") {
		t.Fatalf("switch back --yes: %s", r)
	}
	waitFor(t, "the fake CLIProxyAPI answering on "+cpaAddr+" again", 20*time.Second, func() bool { return answeredBy(cpaAddr) == "fake-cliproxyapi" })
	if pids := pidsRunning(cpaDir); len(pids) != 1 {
		t.Errorf("programs of the CLIProxyAPI folder that run after switching back: %v, want one", pids)
	}
	if code, body := chatAt(t, cpaAddr, cpaClientKeyE2E); code != http.StatusOK || !strings.Contains(body, "fake-cliproxyapi") {
		t.Errorf("after switching back the CPA port answers %d %s", code, body)
	}
	if code, body := chatAt(t, coreAddr, clientKey); code != http.StatusOK || !strings.Contains(body, "Hello") {
		t.Errorf("pluxy on its own address after switching back: %d %s", code, body)
	}
	if b, _ := os.ReadFile(corePath); strings.Contains(string(b), cpaAddr) {
		t.Errorf("core's config file still names %s:\n%s", cpaAddr, b)
	}
	setup = setupView{}
	if manage(t, base, http.MethodGet, "/setup", nil, &setup) != http.StatusOK || len(setup.Found.Imports) != 1 ||
		setup.Found.Imports[0].Switched != nil || setup.Found.Imports[0].Running == nil {
		t.Errorf("setup after switching back: %+v", setup.Found.Imports)
	}

	r = runCLI(t, nil, append([]string{"switch", "back", "--yes"}, coreFlag...)...)
	if r.code == 0 || !strings.Contains(r.stderr, "has not taken over") {
		t.Errorf("a second switch back: %s", r)
	}
}
