//go:build linux

package e2e

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
	"unsafe"
)

func openTerminal(t *testing.T) (master, slave *os.File) {
	t.Helper()
	master, err := os.OpenFile("/dev/ptmx", os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		t.Skipf("no pseudo-terminal: %v", err)
	}
	ioctl := func(req uintptr, arg unsafe.Pointer) {
		if _, _, errno := syscall.Syscall(syscall.SYS_IOCTL, master.Fd(), req, uintptr(arg)); errno != 0 {
			t.Fatalf("pseudo-terminal ioctl: %v", errno)
		}
	}
	var unlock int32
	ioctl(syscall.TIOCSPTLCK, unsafe.Pointer(&unlock))
	var n uint32
	ioctl(syscall.TIOCGPTN, unsafe.Pointer(&n))
	slave, err = os.OpenFile(fmt.Sprintf("/dev/pts/%d", n), os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		master.Close()
		t.Fatal(err)
	}
	t.Cleanup(func() { master.Close(); slave.Close() })
	return master, slave
}

func TestFirstStartOnATerminalShowsTheManagementKeyOnceAndItSignsIn(t *testing.T) {
	t.Parallel()
	master, slave := openTerminal(t)
	config := filepath.Join(t.TempDir(), "config.json")
	cmd := exec.Command(filepath.Join(binDir, "pluxy"), "serve", "-config", config, "-port", "0")
	cmd.Env = append(os.Environ(), testHomeEnv(t.TempDir())...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = slave, slave, slave
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	slave.Close()
	var mu sync.Mutex
	var seen bytes.Buffer
	go func() {
		buf := make([]byte, 4096)
		for {
			n, err := master.Read(buf)
			mu.Lock()
			seen.Write(buf[:n])
			mu.Unlock()
			if err != nil {
				return
			}
		}
	}()
	t.Cleanup(func() {
		_ = cmd.Process.Signal(os.Interrupt)
		done := make(chan struct{})
		go func() { _ = cmd.Wait(); close(done) }()
		select {
		case <-done:
		case <-time.After(15 * time.Second):
			_ = cmd.Process.Kill()
			<-done
		}
	})
	shown := regexp.MustCompile(`management key(?: is)?: (\S+)`)
	listening := regexp.MustCompile(`listening on (http://\S+)`)
	var key, base string
	for deadline := time.Now().Add(60 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		mu.Lock()
		text := strings.ReplaceAll(seen.String(), "\r", "")
		mu.Unlock()
		if m := shown.FindStringSubmatch(text); m != nil {
			key = m[1]
			base = listening.FindStringSubmatch(text)[1]
			break
		}
	}
	if key == "" {
		mu.Lock()
		defer mu.Unlock()
		t.Fatalf("the first start showed no management key:\n%s", seen.String())
	}
	if code, body := managed(t, base, key, "GET", "/status"); code != http.StatusOK {
		t.Errorf("the shown key does not sign in: %d %s", code, body)
	}
	if code, _ := managed(t, base, key+"x", "GET", "/status"); code != http.StatusUnauthorized {
		t.Errorf("a wrong key: status %d, want %d", code, http.StatusUnauthorized)
	}
	files, _ := filepath.Glob(filepath.Join(filepath.Dir(config), "logs", "*"))
	files = append(files, config)
	for _, f := range files {
		if b, err := os.ReadFile(f); err == nil && bytes.Contains(b, []byte(key)) {
			t.Errorf("%s holds the management key", f)
		}
	}
	if resp, err := http.Get(base + "/panel/"); err == nil {
		io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
	}
}
