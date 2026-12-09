package private

import (
	"errors"
	"io/fs"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

func TestReadFileReadsWhatWasWritten(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	want := strings.Repeat("port: 8317\n", 5000)
	if err := WritePath(path, []byte(want), WriteOptions{}); err != nil {
		t.Fatal(err)
	}
	if b, err := ReadFile(path); err != nil || string(b) != want {
		t.Errorf("read %d bytes, %v; want %d bytes", len(b), err, len(want))
	}
	empty := filepath.Join(t.TempDir(), "empty")
	if err := WritePath(empty, nil, WriteOptions{}); err != nil {
		t.Fatal(err)
	}
	if b, err := ReadFile(empty); err != nil || len(b) != 0 {
		t.Errorf("read %q, %v from an empty file", b, err)
	}
}

func TestOpenAndReadFileReportAMissingFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "missing")
	if _, err := ReadFile(path); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("ReadFile: %v, want not exist", err)
	}
	if _, err := Open(path); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("Open: %v, want not exist", err)
	}
}

func TestOpenListsAFolder(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"a", "b"} {
		if err := WritePath(filepath.Join(dir, name), []byte(name), WriteOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	f, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	names, err := f.Readdirnames(-1)
	slices.Sort(names)
	if err != nil || !slices.Equal(names, []string{"a", "b"}) {
		t.Errorf("listed %q, %v; want a and b", names, err)
	}
}

func TestReadsNeverFailWhileTheFileIsReplaced(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	versions := []string{strings.Repeat("a", 4096), strings.Repeat("b", 100)}
	if err := WritePath(path, []byte(versions[0]), WriteOptions{NoSync: true}); err != nil {
		t.Fatal(err)
	}
	var stop atomic.Bool
	var reads, failed atomic.Int64
	var mu sync.Mutex
	var firstErr error
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			for !stop.Load() {
				b, err := ReadFile(path)
				reads.Add(1)
				if err == nil && !slices.Contains(versions, string(b)) {
					err = errors.New("read a part of a version: " + string(b[:min(len(b), 20)]))
				}
				if err != nil {
					failed.Add(1)
					mu.Lock()
					if firstErr == nil {
						firstErr = err
					}
					mu.Unlock()
				}
			}
		})
	}
	for i := range 300 {
		if err := WritePath(path, []byte(versions[i%2]), WriteOptions{NoSync: true}); err != nil {
			t.Errorf("write %d: %v", i, err)
		}
	}
	stop.Store(true)
	wg.Wait()
	if failed.Load() != 0 {
		t.Errorf("%d of %d reads failed while the file was replaced; first: %v", failed.Load(), reads.Load(), firstErr)
	}
}
