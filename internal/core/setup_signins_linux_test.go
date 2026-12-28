package core

import (
	"errors"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

func TestScanListsSignInsWithoutOpeningFilesItCannotInspect(t *testing.T) {
	for _, tc := range []struct {
		name, path, body, from string
		movable                bool
	}{
		{"no importer", ".claude/.credentials.json", "{}", "claude-code", false},
		{"too large", ".codex/auth.json", strings.Repeat(" ", signInFileMax+1), "codex", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := t.TempDir()
			path := filepath.Join(home, tc.path)
			writeTestFile(t, path, tc.body)
			fd, err := syscall.InotifyInit1(syscall.IN_NONBLOCK | syscall.IN_CLOEXEC)
			if err != nil {
				t.Fatal(err)
			}
			defer syscall.Close(fd)
			if _, err := syscall.InotifyAddWatch(fd, path, syscall.IN_OPEN); err != nil {
				t.Fatal(err)
			}
			got := scanSignIns(home)
			if len(got) != 1 || got[0].From != tc.from || got[0].Movable != tc.movable {
				t.Errorf("scan = %+v, want %s with movable = %t", got, tc.from, tc.movable)
			}
			if _, err := syscall.Read(fd, make([]byte, syscall.SizeofInotifyEvent)); !errors.Is(err, syscall.EAGAIN) {
				t.Errorf("expected no open event, read returned %v", err)
			}
		})
	}
}
