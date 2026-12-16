package e2e

import (
	"bufio"
	"context"
	"io"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/next/internal/testenv"
)

func TestStopRightAfterListening(t *testing.T) {
	t.Parallel()
	for i := range 20 {
		path := filepath.Join(t.TempDir(), "config.json")
		writeConfig(t, path, map[string]any{
			"listen":         "127.0.0.1:0",
			"client_keys":    []string{clientKey},
			"management_key": managementKeyHash,
		})
		cmd := exec.Command(filepath.Join(binDir, "pluxy"), "-config", path, "-watch-interval", "0")
		testenv.Interruptible(cmd)
		stderr, err := cmd.StderrPipe()
		if err != nil {
			t.Fatal(err)
		}
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		sc := bufio.NewScanner(stderr)
		said := false
		for sc.Scan() {
			if strings.HasPrefix(sc.Text(), "pluxy: listening on ") {
				said = true
				break
			}
		}
		if said && runtime.GOOS == "windows" {
			_ = testenv.Interrupt(cmd.Process)
		} else if said {
			_ = cmd.Process.Signal(syscall.SIGTERM)
		} else {
			_ = cmd.Process.Kill()
		}
		go io.Copy(io.Discard, stderr)
		exited := make(chan error, 1)
		go func() { exited <- cmd.Wait() }()
		select {
		case err := <-exited:
			if !said {
				t.Fatalf("run %d: core never said where it listens (%v)", i, err)
			}
			if err != nil {
				t.Fatalf("run %d: core stopped right after it said where it listens: %v, want a clean exit", i, err)
			}
		case <-time.After(15 * time.Second):
			_ = cmd.Process.Kill()
			<-exited
			t.Fatalf("run %d: core did not stop", i)
		}
	}
}

func TestStopFinishesAReplyStillStreaming(t *testing.T) {
	t.Parallel()
	u := newUpstream(t)
	u.respond = u.streamReply
	path := filepath.Join(t.TempDir(), "config.json")
	writeConfig(t, path, map[string]any{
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
	base, logs, stop, err := startCoreEnv(t, nil, filepath.Join(binDir, "pluxy"), "-config", path, "-watch-interval", "0")
	if err != nil {
		t.Fatal(err)
	}
	resp := post(t, context.Background(), base, clientKey, `{"model":"gpt-test","stream":true,"messages":[{"role":"user","content":"hi"}]}`)
	defer resp.Body.Close()
	body := bufio.NewReader(resp.Body)
	if _, err := body.ReadString('\n'); err != nil {
		t.Fatal(err)
	}
	stopped := make(chan struct{})
	go func() {
		stop()
		close(stopped)
	}()
	logs.waitFor(t, "pluxy: shutting down")
	close(u.release)
	rest, _ := io.ReadAll(body)
	<-stopped
	if !strings.Contains(string(rest), "data: [DONE]") || strings.Contains(string(rest), "extension_crashed") {
		t.Errorf("a reply streaming while core stopped ended with %q, want it finished", rest)
	}
}
