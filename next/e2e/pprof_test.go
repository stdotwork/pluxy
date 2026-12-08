package e2e

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/next/internal/testenv"
)

var (
	pprofOnce sync.Once
	pprofPath string
	pprofErr  error
)

func pprofBinary(t *testing.T) string {
	t.Helper()
	pprofOnce.Do(func() {
		dir := filepath.Join(binDir, "pprof")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			pprofErr = err
			return
		}
		pprofPath = filepath.Join(dir, testenv.Exe("pluxy"))
		out, err := exec.Command("go", "build", "-buildvcs=false", "-tags", "pprof", "-o", pprofPath, "../cmd/pluxy").CombinedOutput()
		if err != nil {
			pprofErr = fmt.Errorf("building ../cmd/pluxy with -tags pprof: %w\n%s", err, out)
		}
	})
	if pprofErr != nil {
		t.Fatal(pprofErr)
	}
	return pprofPath
}

func pprofCfg(t *testing.T, pprof map[string]any) map[string]any {
	t.Helper()
	cfg := lifecycleConfig(testPackage(t, "0.1.0"), newGate(t), nil)
	if pprof != nil {
		cfg["pprof"] = pprof
	}
	return cfg
}

func runPprof(t *testing.T, bin string, cfg map[string]any) (string, string, *coreLog) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.json")
	writeConfig(t, path, cfg)
	base, logs := runCoreBin(t, bin, path, noWatch...)
	return base, path, logs
}

func runPprofFreePort(t *testing.T, bin string, cfg map[string]any) (string, string, int, *coreLog) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.json")
	base, port, logs := startOnFreePort(t, bin, path, func(port int) []byte {
		cfg["pprof"] = map[string]any{"enable": true, "addr": fmt.Sprintf("127.0.0.1:%d", port)}
		b, _ := json.Marshal(cfg)
		return b
	}, noWatch...)
	return base, path, port, logs
}

var pprofClient = &http.Client{Timeout: 10 * time.Second}

func pprofGet(t *testing.T, url string) (int, []byte) {
	t.Helper()
	resp, err := pprofClient.Get(url)
	if err != nil {
		t.Fatalf("GET %s: %v", url, err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, b
}

// Its port is below the system's ephemeral range (from 32768 on Linux, from 49152 on macOS and
// Windows).
func unclaimedAddr(t *testing.T) string {
	t.Helper()
	for range 1000 {
		addr := fmt.Sprintf("127.0.0.1:%d", 10000+rand.IntN(10000))
		l, err := net.Listen("tcp", addr)
		if err != nil {
			continue
		}
		l.Close()
		return addr
	}
	t.Fatal("no free port in 10000-19999")
	return ""
}

func listening(addr string) bool {
	c, err := net.DialTimeout("tcp", addr, time.Second)
	if err != nil {
		return false
	}
	c.Close()
	return true
}

func TestPprofOffByDefault(t *testing.T) {
	base, _, logs := runCoreArgs(t, pprofCfg(t, nil), noWatch...)
	all := logs.waitFor(t, "extension pages on")
	if strings.Contains(all, "pprof") {
		t.Errorf("core logged about pprof with it off:\n%s", all)
	}
	if code, _ := pprofGet(t, base+"/debug/pprof/"); code != http.StatusNotFound {
		t.Errorf("GET /debug/pprof/ = %d, want 404", code)
	}
	if listening("127.0.0.1:8316") {
		t.Errorf("something accepts connections at 127.0.0.1:8316, the default pprof address: this check is inconclusive")
	}
}

func TestPprofDefaultBuildSaysItHasNoProfiling(t *testing.T) {
	addr := unclaimedAddr(t)
	base, _, logs := runCoreArgs(t, pprofCfg(t, map[string]any{"enable": true, "addr": addr}), noWatch...)
	all := logs.waitFor(t, "extension pages on")
	if !strings.Contains(all, "go build -tags pprof ./cmd/pluxy") {
		t.Errorf("core did not say how to get profiling pages; log:\n%s", all)
	}
	if listening(addr) {
		t.Errorf("the default build listens on %s", addr)
	}
	if code, _ := pprofGet(t, base+"/debug/pprof/"); code != http.StatusNotFound {
		t.Errorf("GET /debug/pprof/ = %d, want 404", code)
	}
}

func TestPprofServesOnItsOwnLoopbackListener(t *testing.T) {
	base, _, port, logs := runPprofFreePort(t, pprofBinary(t), pprofCfg(t, nil))
	addr := fmt.Sprintf("127.0.0.1:%d", port)
	logs.waitFor(t, "pprof: listening on http://"+addr)

	code, body := pprofGet(t, "http://"+addr+"/debug/pprof/")
	if code != http.StatusOK || !strings.Contains(string(body), "heap") {
		t.Errorf("GET %s/debug/pprof/ = %d with %d bytes, want 200 listing the profiles", addr, code, len(body))
	}
	code, body = pprofGet(t, "http://"+addr+"/debug/pprof/heap")
	if code != http.StatusOK || len(body) == 0 {
		t.Errorf("GET %s/debug/pprof/heap = %d with %d bytes, want 200 and a profile", addr, code, len(body))
	}
	if code, _ := pprofGet(t, base+"/debug/pprof/"); code != http.StatusNotFound {
		t.Errorf("GET /debug/pprof/ on the client and management listener = %d, want 404", code)
	}
}

func TestPprofRefusesNonLoopbackAddressAtLoad(t *testing.T) {
	for _, addr := range []string{"0.0.0.0:8316", "192.0.2.1:8316"} {
		path := filepath.Join(t.TempDir(), "config.json")
		writeConfig(t, path, pprofCfg(t, map[string]any{"enable": true, "addr": addr}))
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		out, err := exec.CommandContext(ctx, filepath.Join(binDir, "pluxy"), "-config", path).CombinedOutput()
		cancel()
		var exit *exec.ExitError
		if !errors.As(err, &exit) || exit.ExitCode() != 1 || !strings.Contains(string(out), "loopback") || strings.Contains(string(out), "listening on") {
			t.Errorf("pprof addr %s: core exited with %v:\n%s\nwant exit status 1 naming the loopback rule, before listening", addr, err, out)
		}
	}
}

func TestPprofReloadRefusedKeepsListener(t *testing.T) {
	cfg := pprofCfg(t, nil)
	base, path, port, logs := runPprofFreePort(t, pprofBinary(t), cfg)
	addr := fmt.Sprintf("127.0.0.1:%d", port)
	logs.waitFor(t, "pprof: listening on http://"+addr)

	check := func(what, wantErr string) {
		t.Helper()
		code, s := reload(t, base)
		if code != http.StatusUnprocessableEntity || s.Active.Revision != 1 || !strings.Contains(s.Desired.Error, wantErr) {
			t.Errorf("%s: reload %d, active %d, error %q; want 422, active revision 1 and an error naming %q",
				what, code, s.Active.Revision, s.Desired.Error, wantErr)
		}
		if code, _ := pprofGet(t, "http://"+addr+"/debug/pprof/"); code != http.StatusOK {
			t.Errorf("%s: pprof on %s answers %d after the refused reload; want 200", what, addr, code)
		}
	}

	cfg["pprof"] = map[string]any{"enable": true, "addr": fmt.Sprintf("0.0.0.0:%d", freePort(t))}
	writeConfig(t, path, cfg)
	check("non-loopback address", "loopback")

	held, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()
	cfg["pprof"] = map[string]any{"enable": true, "addr": held.Addr().String()}
	writeConfig(t, path, cfg)
	check("address another program holds", "pprof.addr")
}

func TestPprofReloadStartsMovesAndStops(t *testing.T) {
	cfg := pprofCfg(t, nil)
	base, path, _ := runPprof(t, pprofBinary(t), cfg)

	active := 1
	apply := func(what string) string {
		t.Helper()
		for attempt := 1; ; attempt++ {
			addr := fmt.Sprintf("127.0.0.1:%d", freePort(t))
			cfg["pprof"] = map[string]any{"enable": true, "addr": addr}
			writeConfig(t, path, cfg)
			code, s := reload(t, base)
			if code == http.StatusOK && s.Active.Revision == active+1 && s.Desired.Error == "" {
				active++
				return addr
			}
			if attempt < 5 && s.Active.Revision == active && strings.Contains(s.Desired.Error, "address already in use") {
				t.Logf("%s: %s was taken before the reload bound it; picking another port", what, addr)
				active++
				continue
			}
			t.Fatalf("%s: reload %d, active %d, error %q; want 200 and active revision %d",
				what, code, s.Active.Revision, s.Desired.Error, active+1)
		}
	}

	a := apply("turn on")
	if code, _ := pprofGet(t, "http://"+a+"/debug/pprof/"); code != http.StatusOK {
		t.Errorf("after turning on: pprof on %s answers %d; want 200", a, code)
	}

	b := apply("move")
	if listening(a) {
		t.Errorf("after the move: the old address %s still accepts connections", a)
	}
	if code, _ := pprofGet(t, "http://"+b+"/debug/pprof/"); code != http.StatusOK {
		t.Errorf("after the move: pprof on %s answers %d; want 200", b, code)
	}

	cfg["pprof"] = map[string]any{"enable": false, "addr": b}
	writeConfig(t, path, cfg)
	if code, s := reload(t, base); code != http.StatusOK || s.Active.Revision != active+1 || s.Desired.Error != "" {
		t.Fatalf("turn off: reload %d, active %d, error %q; want 200 and active revision %d", code, s.Active.Revision, s.Desired.Error, active+1)
	}
	if listening(b) {
		t.Errorf("after turning off: %s still accepts connections", b)
	}
}
