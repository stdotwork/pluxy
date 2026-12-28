package keptfile

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type doc struct {
	V int    `json:"v"`
	S string `json:"s"`
}

func newFile(path string) *File {
	return New(path, "test", "it starts empty", func(b []byte) error {
		var d doc
		if err := json.Unmarshal(b, &d); err != nil {
			return err
		}
		return Version(d.V, 1)
	})
}

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func holds(t *testing.T, path, want string) {
	t.Helper()
	b, err := os.ReadFile(path)
	if want == "" && errors.Is(err, fs.ErrNotExist) {
		return
	}
	if err != nil || string(b) != want {
		t.Errorf("%s holds %q (%v), want %q", filepath.Base(path), b, err, want)
	}
}

const one, two = `{"v": 1, "s": "one"}`, `{"v": 1, "s": "two"}`

func TestADamagedFileComesBackFromItsCopy(t *testing.T) {
	path := filepath.Join(t.TempDir(), "x.json")
	if err := newFile(path).Save([]byte(one)); err != nil {
		t.Fatal(err)
	}
	write(t, path, `{"v": 1, "s": "o`)
	f := newFile(path)
	if b, err := f.Load(); err != nil || string(b) != one {
		t.Fatalf("Load = %q, %v", b, err)
	}
	holds(t, path, one)
	holds(t, Aside(path), `{"v": 1, "s": "o`)
	if told := Notices(filepath.Dir(path)); len(told) != 1 || !strings.Contains(told[0], path) || !strings.Contains(told[0], "put its last good copy back") {
		t.Errorf("told %q", told)
	}
	if err := f.Remove(); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{path, Copy(path), Aside(path)} {
		holds(t, p, "")
	}
	if told := Notices(filepath.Dir(path)); len(told) != 0 {
		t.Errorf("after removing it, told %q", told)
	}
}

func TestADamagedFileWithNoCopyIsKeptAsideAndSaid(t *testing.T) {
	path := filepath.Join(t.TempDir(), "x.json")
	write(t, path, "")
	f := newFile(path)
	if _, err := f.Load(); !errors.Is(err, ErrDamaged) {
		t.Fatalf("Load = %v", err)
	}
	if told := Notices(filepath.Dir(path)); len(told) != 1 || !strings.Contains(told[0], "it starts empty") {
		t.Errorf("told %q", told)
	}
	if err := f.Save([]byte(two)); err != nil {
		t.Fatal(err)
	}
	holds(t, path, two)
	holds(t, Copy(path), two)
}

func TestANewerFileIsNeverWrittenOver(t *testing.T) {
	const newer = `{"v": 2, "s": "newer"}`
	for name, load := range map[string]bool{"loaded": true, "saved without loading": false} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "x.json")
			write(t, path, newer)
			write(t, Copy(path), one)
			f := newFile(path)
			if load {
				if _, err := f.Load(); !errors.Is(err, ErrNewer) {
					t.Fatalf("Load = %v", err)
				}
			}
			if err := f.Save([]byte(two)); !errors.Is(err, ErrNewer) {
				t.Fatalf("Save = %v", err)
			}
			holds(t, path, newer)
			holds(t, Copy(path), one)
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
			if err := f.Save([]byte(two)); err != nil {
				t.Fatalf("Save after the file was deleted: %v", err)
			}
			holds(t, path, two)
			if told := Notices(filepath.Dir(path)); len(told) != 0 {
				t.Errorf("told %q", told)
			}
		})
	}
}

func TestAFileThatCannotBeReadIsNotWrittenOver(t *testing.T) {
	path := filepath.Join(t.TempDir(), "x.json")
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatal(err)
	}
	f := newFile(path)
	if _, err := f.Load(); err == nil || errors.Is(err, ErrDamaged) {
		t.Fatalf("Load = %v", err)
	}
	if err := f.Save([]byte(one)); err == nil {
		t.Fatal("saved over it")
	}
}

func TestADeletedFileDoesNotComeBackFromItsCopy(t *testing.T) {
	path := filepath.Join(t.TempDir(), "x.json")
	if err := newFile(path).Save([]byte(one)); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if _, err := newFile(path).Load(); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("Load = %v", err)
	}
	holds(t, Copy(path), "")
}

func TestRecoveryReportsWhenTheCopyCouldNotBePutBack(t *testing.T) {
	path := filepath.Join(t.TempDir(), "x.json")
	write(t, path, "damaged")
	write(t, Copy(path), one)
	f := newFile(path)
	check := f.check
	f.check = func(b []byte) error {
		if err := check(b); err != nil {
			return err
		}
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
		if err := os.Mkdir(path, 0o700); err != nil {
			t.Fatal(err)
		}
		return nil
	}
	if b, err := f.Load(); err != nil || string(b) != one {
		t.Fatalf("Load = %q, %v", b, err)
	}
	holds(t, Copy(path), one)
	holds(t, Aside(path), "damaged")
	if told := Notices(filepath.Dir(path)); len(told) != 1 || !strings.Contains(told[0], "could not restore") || !strings.Contains(told[0], Aside(path)) {
		t.Errorf("told %q", told)
	}
}
