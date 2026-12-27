package core

import (
	"errors"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/internal/server"
)

func TestWriteFirstConfig(t *testing.T) {
	path := filepath.Join(t.TempDir(), "new", "config.json")
	fc, err := WriteFirstConfig(path, 0)
	if err != nil {
		t.Fatal(err)
	}
	if fc.Path != path || !strings.HasPrefix(fc.Listen, "127.0.0.1:") || strings.HasSuffix(fc.Listen, ":0") || strings.HasSuffix(fc.Listen, ":8317") {
		t.Errorf("wrote %+v", fc)
	}
	cfg, err := server.LoadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Listen != fc.Listen || len(cfg.ClientKeys) != 1 || cfg.ManagementKey == "" || cfg.ManagementKey == cfg.ClientKeys[0] || cfg.ManagementAllowRemote {
		t.Errorf("config: listen %s, client keys %d, management key set %v, remote management %v", cfg.Listen, len(cfg.ClientKeys), cfg.ManagementKey != "", cfg.ManagementAllowRemote)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Errorf("mode %v, want 0600", info.Mode().Perm())
	}
	before, _ := os.ReadFile(path)
	if _, err := WriteFirstConfig(path, 0); !errors.Is(err, fs.ErrExist) {
		t.Errorf("second write: %v, want fs.ErrExist", err)
	}
	if after, _ := os.ReadFile(path); string(after) != string(before) {
		t.Error("the second write changed the file")
	}
	if entries, _ := os.ReadDir(filepath.Dir(path)); len(entries) != 1 {
		t.Errorf("the folder holds %d entries, want the config only", len(entries))
	}

	fc, err = WriteFirstConfig(filepath.Join(t.TempDir(), "config.json"), 18555)
	if err != nil || fc.Listen != "127.0.0.1:18555" {
		t.Errorf("port 18555: %+v, %v", fc, err)
	}
	if _, err := WriteFirstConfig(filepath.Join(t.TempDir(), "config.yaml"), 0); err == nil {
		t.Error("wrote a config.yaml")
	}
}

func TestPickPortFallsBackWhenTaken(t *testing.T) {
	held, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	taken := held.Addr().(*net.TCPAddr).Port
	_, nextErr := probePort("127.0.0.1", taken+1)
	got, err := pickPort("127.0.0.1", -1, taken)
	held.Close()
	if err != nil || got == taken || got <= 0 {
		t.Errorf("preferred port %d held: picked %d, %v; want another free port", taken, got, err)
	}
	if nextErr == nil && got != taken+1 {
		t.Errorf("preferred port %d held with %d free: picked %d, want %d", taken, taken+1, got, taken+1)
	}
	free, err := pickPort("127.0.0.1", -1, 65536)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := pickPort("127.0.0.1", -1, free); err != nil || got != free {
		t.Errorf("preferred port %d free: picked %d, %v; want it", free, got, err)
	}
	if got, err := pickPort("127.0.0.1", 18556, free); err != nil || got != 18556 {
		t.Errorf("a chosen port: picked %d, %v; want 18556", got, err)
	}
}

func TestFreePortIsOutsideTheRangeTheSystemHandsOut(t *testing.T) {
	lo, hi := ephemeralPorts()
	for range 20 {
		p, err := pickPort("127.0.0.1", 0, 0)
		if err != nil {
			t.Fatal(err)
		}
		if p >= lo && p <= hi || p < pickFrom || p >= pickTo {
			t.Fatalf("free port %d: want one from %d to %d outside the system's %d to %d", p, pickFrom, pickTo-1, lo, hi)
		}
		if _, err := probePort("127.0.0.1", p); err != nil {
			t.Fatalf("free port %d is taken", p)
		}
	}
}

func TestFreePortFallsBackToAnyPortWhenTheRangeCoversItsChoices(t *testing.T) {
	p, err := freePortOutside("127.0.0.1", 1, 65535)
	if err != nil || p <= 0 {
		t.Fatalf("freePortOutside(1, 65535) = %d, %v; want a free port the system picked", p, err)
	}
	if _, err := probePort("127.0.0.1", p); err != nil {
		t.Fatal(err)
	}
}

func TestWriteFirstConfigOnEveryAddress(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	fc, err := WriteFirstConfigOn(path, "0.0.0.0", 8400, "")
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := server.LoadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	if fc.Listen != "0.0.0.0:8400" || cfg.Listen != "0.0.0.0:8400" || !cfg.ManagementAllowRemote {
		t.Errorf("wrote %+v: listen %s, remote management %v", fc, cfg.Listen, cfg.ManagementAllowRemote)
	}
	if cfg.ExtensionPages.Listen != "0.0.0.0:0" {
		t.Errorf("extension_pages.listen = %q, want a free port on listen's host", cfg.ExtensionPages.Listen)
	}
}

func TestWriteFirstConfigOnAFixedPagesPort(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	if _, err := WriteFirstConfigOn(path, "0.0.0.0", 8400, "0.0.0.0:8401"); err != nil {
		t.Fatal(err)
	}
	cfg, err := server.LoadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Listen != "0.0.0.0:8400" || cfg.ExtensionPages.Listen != "0.0.0.0:8401" || cfg.ExtensionPages.URL != "" {
		t.Errorf("listen %q, extension_pages %+v; want 0.0.0.0:8400 and listen 0.0.0.0:8401 with no url", cfg.Listen, cfg.ExtensionPages)
	}
}
