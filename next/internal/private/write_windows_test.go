package private

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

func openSharing(t *testing.T, path string, share uint32) *os.File {
	t.Helper()
	p, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		t.Fatal(err)
	}
	h, err := syscall.CreateFile(p, syscall.GENERIC_READ, share, nil, syscall.OPEN_EXISTING, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	return os.NewFile(uintptr(h), path)
}

func TestWriteReplacesAFileOpenWithDeleteSharingAtOnce(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "routing.json")
	if err := WritePath(path, []byte("old"), WriteOptions{}); err != nil {
		t.Fatal(err)
	}
	reader := openSharing(t, path, syscall.FILE_SHARE_READ|syscall.FILE_SHARE_WRITE|syscall.FILE_SHARE_DELETE)
	defer reader.Close()
	start := time.Now()
	if err := WritePath(path, []byte("new"), WriteOptions{}); err != nil {
		t.Fatal(err)
	}
	if took := time.Since(start); took >= heldOpenWait/2 {
		t.Errorf("the replace waited %v for a reader that shares deletes", took)
	}
	if seen, err := io.ReadAll(reader); err != nil || string(seen) != "old" {
		t.Errorf("the open reader read %q, %v; want old", seen, err)
	}
	if b, err := os.ReadFile(path); err != nil || string(b) != "new" {
		t.Errorf("read %q, %v; want new", b, err)
	}
}

func TestWriteGivesUpOnAReaderThatKeepsTheFileOpen(t *testing.T) {
	was := heldOpenWait
	heldOpenWait = 200 * time.Millisecond
	t.Cleanup(func() { heldOpenWait = was })
	dir := t.TempDir()
	path := filepath.Join(dir, "routing.json")
	if err := WritePath(path, []byte("old"), WriteOptions{}); err != nil {
		t.Fatal(err)
	}
	reader := openSharing(t, path, syscall.FILE_SHARE_READ)
	defer reader.Close()
	err := WritePath(path, []byte("new"), WriteOptions{})
	if !errors.Is(err, syscall.ERROR_ACCESS_DENIED) {
		t.Fatalf("replacing a file held open without delete sharing: %v, want access denied", err)
	}
	if b, err := os.ReadFile(path); err != nil || string(b) != "old" {
		t.Errorf("read %q, %v; want old", b, err)
	}
	if got := leftovers(t, dir); len(got) != 1 {
		t.Errorf("folder holds %q, want only routing.json", got)
	}
}

func TestWriteOverAReadOnlyFileFailsAtOnce(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	if err := WritePath(path, []byte("old"), WriteOptions{}); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0o400); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(path, 0o600) })
	start := time.Now()
	err := WritePath(path, []byte("new"), WriteOptions{})
	if !errors.Is(err, syscall.ERROR_ACCESS_DENIED) {
		t.Fatalf("replacing a read-only file: %v, want access denied", err)
	}
	if took := time.Since(start); took >= heldOpenWait/2 {
		t.Errorf("the write waited %v for a file that stays read-only", took)
	}
	if got := leftovers(t, dir); len(got) != 1 {
		t.Errorf("folder holds %q, want only config.json", got)
	}
}

func TestAnOpenFileDoesNotHoldUpItsReplace(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := WritePath(path, []byte("old"), WriteOptions{}); err != nil {
		t.Fatal(err)
	}
	reader, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	start := time.Now()
	if err := WritePath(path, []byte("new"), WriteOptions{}); err != nil {
		t.Fatal(err)
	}
	if took := time.Since(start); took >= heldOpenWait/2 {
		t.Errorf("the replace waited %v for a file opened with Open", took)
	}
	if seen, err := io.ReadAll(reader); err != nil || string(seen) != "old" {
		t.Errorf("the open reader read %q, %v; want old", seen, err)
	}
}

func TestRenameWaitsOutAFileOpenInTheFolder(t *testing.T) {
	dir := t.TempDir()
	if err := WritePath(filepath.Join(dir, "pkg", "manifest.json"), []byte("{}"), WriteOptions{}); err != nil {
		t.Fatal(err)
	}
	reader, err := Open(filepath.Join(dir, "pkg", "manifest.json"))
	if err != nil {
		t.Fatal(err)
	}
	time.AfterFunc(100*time.Millisecond, func() { reader.Close() })
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	if err := Rename(root, "pkg", "pkg-aside"); err != nil {
		t.Fatalf("renaming a folder while a file in it was open for a moment: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "pkg-aside", "manifest.json")); err != nil {
		t.Error(err)
	}
}
