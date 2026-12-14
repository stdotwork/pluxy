//go:build unix

package main

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

func TestAFolderConfigThatIsNotARegularFileIsNeverOpened(t *testing.T) {
	h := newTestHome(t)
	writeConfig(t, h.homeCfg, 18445, "fake-home-key")
	dir := emptyFolder(t)
	folderCfg := filepath.Join(dir, "config.json")

	if err := syscall.Mkfifo(folderCfg, 0o600); err != nil {
		t.Fatal(err)
	}
	within(t, "ignoredFolderConfig on a FIFO", func() {
		if got := ignoredFolderConfig(h.homeCfg); got != "" {
			t.Errorf("a FIFO was named as an ignored pluxy config: %q", got)
		}
	})
	os.Remove(folderCfg)

	for name, target := range map[string]string{"/dev/zero": "/dev/zero", "a pluxy config": h.homeCfg} {
		if err := os.Symlink(target, folderCfg); err != nil {
			t.Fatal(err)
		}
		within(t, "ignoredFolderConfig on a link to "+name, func() {
			if got := ignoredFolderConfig(h.homeCfg); got != "" {
				t.Errorf("a link to %s was named as an ignored pluxy config: %q", name, got)
			}
		})
		os.Remove(folderCfg)
	}
}

func within(t *testing.T, what string, f func()) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		defer close(done)
		f()
	}()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatalf("%s did not return", what)
	}
}
