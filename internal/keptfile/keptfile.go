package keptfile

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/stdotwork/pluxy/internal/private"
)

var (
	ErrNewer   = errors.New("a newer pluxy wrote it")
	ErrDamaged = errors.New("the file is damaged")
)

type File struct {
	path    string
	what    string
	without string
	check   func([]byte) error

	mu      sync.Mutex
	loaded  bool
	saved   []byte
	blocked error
	told    bool
}

func New(path, what, without string, check func([]byte) error) *File {
	return &File{path: path, what: what, without: without, check: check}
}

func Version(got, known int) error {
	switch {
	case got > known:
		return fmt.Errorf("%w: it is version %d of the file, and this pluxy reads version %d", ErrNewer, got, known)
	case got < known:
		return fmt.Errorf("it is version %d of the file, and this pluxy reads version %d", got, known)
	}
	return nil
}

func Copy(path string) string { return strings.TrimSuffix(path, ".json") + "-copy.json" }

func Aside(path string) string { return strings.TrimSuffix(path, ".json") + "-damaged.json" }

func (f *File) Path() string { return f.path }

func (f *File) Load() ([]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.load()
}

func (f *File) load() ([]byte, error) {
	f.loaded, f.saved, f.blocked, f.told = true, nil, nil, false
	b, err := private.ReadFile(f.path)
	if errors.Is(err, fs.ErrNotExist) {
		forget(f.path)
		return nil, errors.Join(err, remove(Copy(f.path)))
	}
	if err != nil {
		return nil, f.block(err)
	}
	damage := f.check(b)
	if damage == nil {
		f.saved = b
		if kept, err := private.ReadFile(Copy(f.path)); err != nil || !bytes.Equal(kept, b) {
			f.writeCopy(b)
		}
		return b, nil
	}
	if errors.Is(damage, ErrNewer) {
		return nil, f.block(damage)
	}
	why := damage
	damage = fmt.Errorf("%w: %s: %v", ErrDamaged, f.path, why)
	if err := private.WritePath(Aside(f.path), b, private.WriteOptions{}); err != nil {
		return nil, f.block(fmt.Errorf("%w, and it cannot be kept aside: %v", damage, err))
	}
	kept, err := private.ReadFile(Copy(f.path))
	if err != nil || f.check(kept) != nil {
		f.tell(fmt.Sprintf("%s (%s) was damaged and had no good copy, so %s. The damaged file is kept as %s", f.path, f.what, f.without, Aside(f.path)), why)
		return nil, damage
	}
	recovery := "pluxy put its last good copy back"
	if err := private.WritePath(f.path, kept, private.WriteOptions{}); err != nil {
		log.Printf("error: %s: putting back the copy: %v", f.what, err)
		recovery = "pluxy loaded its last good copy into memory but could not restore the file on disk"
	} else {
		f.saved = kept
	}
	f.tell(fmt.Sprintf("%s (%s) was damaged, so %s. The damaged file is kept as %s", f.path, f.what, recovery, Aside(f.path)), why)
	return kept, nil
}

func (f *File) block(why error) error {
	wayOut := "make it readable, or delete it to start it again, then restart pluxy"
	if errors.Is(why, ErrNewer) {
		wayOut = "update this pluxy, or delete the file to start it again, then restart pluxy"
	}
	f.blocked = fmt.Errorf("%s cannot be used, so no change to it is saved: %w; %s", f.path, why, wayOut)
	f.tell(fmt.Sprintf("%s (%s) cannot be used, so %s, and no change to it is saved: %v; %s", f.path, f.what, f.without, why, wayOut), nil)
	return f.blocked
}

func (f *File) tell(notice string, why error) {
	notices.Lock()
	said := notices.of[f.path] == notice
	notices.of[f.path] = notice
	notices.Unlock()
	switch {
	case said:
	case why != nil:
		log.Printf("%s: %v", notice, why)
	default:
		log.Print(notice)
	}
}

func (f *File) Peek() ([]byte, error) {
	b, err := private.ReadFile(f.path)
	if err != nil {
		return nil, err
	}
	damage := f.check(b)
	if damage == nil || errors.Is(damage, ErrNewer) {
		return b, damage
	}
	if kept, err := private.ReadFile(Copy(f.path)); err == nil && f.check(kept) == nil {
		return kept, nil
	}
	return nil, fmt.Errorf("%w: %s: %v", ErrDamaged, f.path, damage)
}

func (f *File) Held() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.saved != nil
}

func (f *File) Save(b []byte) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.loaded {
		_, _ = f.load()
	}
	if f.blocked != nil {
		if _, err := os.Lstat(f.path); !errors.Is(err, fs.ErrNotExist) {
			return f.blocked
		}
		f.blocked = nil
		forget(f.path)
	}
	if f.saved != nil && bytes.Equal(b, f.saved) {
		return nil
	}
	if err := private.WritePath(f.path, b, private.WriteOptions{}); err != nil {
		f.saved = nil
		return fmt.Errorf("saving %s: %w", f.path, err)
	}
	f.saved = bytes.Clone(b)
	f.writeCopy(b)
	return nil
}

func (f *File) SaveJSON(v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return f.Save(append(b, '\n'))
}

func (f *File) Report(err error) {
	f.mu.Lock()
	known := f.told
	f.told = f.blocked != nil
	f.mu.Unlock()
	if err != nil && !known {
		log.Printf("error: %s: %v", f.what, err)
	}
}

func (f *File) Remove() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.saved, f.blocked = nil, nil
	forget(f.path)
	return errors.Join(remove(Copy(f.path)), remove(Aside(f.path)), remove(f.path))
}

func (f *File) writeCopy(b []byte) {
	err := private.WritePath(Copy(f.path), b, private.WriteOptions{NoSync: true})
	if err == nil {
		return
	}
	log.Printf("error: %s: the copy of %s is not written: %v", f.what, f.path, err)
	if err := remove(Copy(f.path)); err != nil {
		log.Printf("error: %s: %v", f.what, err)
	}
}

func remove(path string) error {
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("removing %s: %w", path, err)
	}
	return nil
}

var notices = struct {
	sync.Mutex
	of map[string]string
}{of: map[string]string{}}

func forget(path string) {
	notices.Lock()
	defer notices.Unlock()
	delete(notices.of, path)
}

func Notices(folders ...string) []string {
	notices.Lock()
	defer notices.Unlock()
	var out []string
	for _, path := range slices.Sorted(maps.Keys(notices.of)) {
		if slices.Contains(folders, filepath.Dir(path)) {
			out = append(out, notices.of[path])
		}
	}
	return out
}
