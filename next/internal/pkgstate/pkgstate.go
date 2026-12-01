package pkgstate

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	"github.com/stdotwork/pluxy/next/bounded"
	"github.com/stdotwork/pluxy/next/internal/private"
	"github.com/stdotwork/pluxy/next/protocol"
)

var (
	ErrTooLarge = errors.New("too large")
	ErrGone     = errors.New("the package is not installed")
)

const tempPrefix = ".put-"

type Store struct {
	dir      string
	live     func(pkg string) bool
	maxKeys  int
	maxBytes int64

	mu   sync.Mutex
	pkgs map[string]*held
}

type held struct {
	mu     sync.Mutex
	loaded bool
	sizes  map[string]int64
	total  int64
}

type record struct {
	Key   string          `json:"key"`
	Value json.RawMessage `json:"value"`
}

func New(dir string, live func(pkg string) bool) *Store {
	return &Store{dir: dir, live: live, maxKeys: protocol.MaxStateKeys, maxBytes: protocol.MaxStateBytes, pkgs: map[string]*held{}}
}

func CheckKey(key string) error {
	if key == "" || len(key) > protocol.MaxStateKey || !utf8.ValidString(key) || strings.ContainsFunc(key, unicode.IsControl) {
		return fmt.Errorf("key must be 1 to %d bytes of UTF-8 with no control characters", protocol.MaxStateKey)
	}
	return nil
}

func fileName(key string) string {
	sum := sha256.Sum256([]byte(key))
	return hex.EncodeToString(sum[:])
}

func split(pkg string) (pub, name string, err error) {
	pub, name, ok := strings.Cut(pkg, "/")
	if !ok || pub == "" || name == "" || strings.ContainsAny(name, `/\`) || !filepath.IsLocal(pub) || !filepath.IsLocal(name) || strings.HasPrefix(pub, ".") {
		return "", "", fmt.Errorf("package ID %q is not publisher/name", pkg)
	}
	return pub, name, nil
}

func (s *Store) folder(pkg string) string {
	pub, name, _ := split(pkg)
	return filepath.Join(s.dir, pub, name)
}

func (s *Store) root(pkg string, create bool) (*os.Root, error) {
	pub, name, err := split(pkg)
	if err != nil {
		return nil, err
	}
	top, err := private.Dir{Path: s.dir, Redo: "the packages' state is lost"}.OpenRoot(create)
	if err != nil {
		return nil, err
	}
	defer top.Close()
	if create {
		if err := top.Mkdir(pub, private.DirMode); err != nil && !errors.Is(err, fs.ErrExist) {
			return nil, err
		}
		if err := top.Mkdir(filepath.Join(pub, name), private.DirMode); err != nil && !errors.Is(err, fs.ErrExist) {
			return nil, err
		}
	}
	return top.OpenRoot(filepath.Join(pub, name))
}

func (s *Store) lock(pkg string) (*held, error) {
	if _, _, err := split(pkg); err != nil {
		return nil, err
	}
	s.mu.Lock()
	h := s.pkgs[pkg]
	if h == nil {
		h = &held{}
		s.pkgs[pkg] = h
	}
	s.mu.Unlock()
	h.mu.Lock()
	return h, nil
}

func (s *Store) open(pkg string) (*held, error) {
	h, err := s.lock(pkg)
	if err != nil {
		return nil, err
	}
	if s.live != nil && !s.live(pkg) {
		h.mu.Unlock()
		return nil, ErrGone
	}
	if !h.loaded {
		if err := s.load(pkg, h); err != nil {
			h.mu.Unlock()
			return nil, err
		}
	}
	return h, nil
}

func (s *Store) load(pkg string, h *held) error {
	h.sizes, h.total = map[string]int64{}, 0
	root, err := s.root(pkg, false)
	if errors.Is(err, fs.ErrNotExist) {
		h.loaded = true
		return nil
	}
	if err != nil {
		return err
	}
	defer root.Close()
	d, err := root.Open(".")
	if err != nil {
		return err
	}
	entries, err := d.ReadDir(-1)
	d.Close()
	if err != nil {
		return err
	}
	for _, e := range entries {
		switch {
		case strings.HasPrefix(e.Name(), tempPrefix):
			_ = root.Remove(e.Name())
		case e.Type().IsRegular() && len(e.Name()) == sha256.Size*2:
			r, err := readRecord(root, e.Name())
			if err != nil {
				return fmt.Errorf("state of %s: %s: %w", pkg, e.Name(), err)
			}
			if fileName(r.Key) != e.Name() {
				return fmt.Errorf("state of %s: %s holds the key of another file", pkg, e.Name())
			}
			n := size(r.Key, r.Value)
			h.sizes[r.Key] = n
			h.total += n
		}
	}
	h.loaded = true
	return nil
}

func size(key string, value json.RawMessage) int64 { return int64(len(key) + len(value)) }

func readRecord(root *os.Root, name string) (record, error) {
	f, err := root.Open(name)
	if err != nil {
		return record{}, err
	}
	defer f.Close()
	b, err := bounded.ReadAll(f, 2*protocol.MaxStateValue+protocol.MaxStateKey)
	if err != nil {
		return record{}, err
	}
	var r record
	if err := json.Unmarshal(b, &r); err != nil {
		return record{}, err
	}
	return r, nil
}

func (s *Store) Get(pkg, key string) (json.RawMessage, bool, error) {
	h, err := s.open(pkg)
	if err != nil {
		return nil, false, err
	}
	defer h.mu.Unlock()
	if _, ok := h.sizes[key]; !ok {
		return nil, false, nil
	}
	root, err := s.root(pkg, false)
	if err != nil {
		return nil, false, err
	}
	defer root.Close()
	r, err := readRecord(root, fileName(key))
	if err != nil {
		return nil, false, err
	}
	return r.Value, true, nil
}

func (s *Store) Put(pkg, key string, value json.RawMessage) error {
	var compact bytes.Buffer
	if err := json.Compact(&compact, value); err != nil {
		return err
	}
	value = compact.Bytes()
	if len(value) > protocol.MaxStateValue {
		return fmt.Errorf("%w: the value is %d bytes, more than the %d a value may hold", ErrTooLarge, len(value), protocol.MaxStateValue)
	}
	h, err := s.open(pkg)
	if err != nil {
		return err
	}
	defer h.mu.Unlock()
	old, had := h.sizes[key]
	if !had && len(h.sizes) >= s.maxKeys {
		return fmt.Errorf("%w: %s holds %d keys, as many as a package may", ErrTooLarge, pkg, len(h.sizes))
	}
	n := size(key, value)
	if total := h.total - old + n; total > s.maxBytes {
		return fmt.Errorf("%w: %s would hold %d bytes of state, more than the %d a package may", ErrTooLarge, pkg, total, s.maxBytes)
	}
	b, err := json.Marshal(record{Key: key, Value: value})
	if err != nil {
		return err
	}
	root, err := s.root(pkg, true)
	if err != nil {
		return err
	}
	defer root.Close()
	if err := private.Write(root, s.folder(pkg), tempPrefix, fileName(key), b, private.WriteOptions{}); err != nil {
		return err
	}
	h.sizes[key] = n
	h.total += n - old
	return nil
}

func (s *Store) Delete(pkg, key string) (bool, error) {
	h, err := s.open(pkg)
	if err != nil {
		return false, err
	}
	defer h.mu.Unlock()
	n, had := h.sizes[key]
	if !had {
		return false, nil
	}
	root, err := s.root(pkg, false)
	if err != nil {
		return false, err
	}
	defer root.Close()
	if err := root.Remove(fileName(key)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return false, err
	}
	if err := private.SyncDir(root); err != nil {
		return false, err
	}
	delete(h.sizes, key)
	h.total -= n
	return true, nil
}

func (s *Store) List(pkg, prefix string) ([]string, error) {
	h, err := s.open(pkg)
	if err != nil {
		return nil, err
	}
	defer h.mu.Unlock()
	keys := []string{}
	for k := range h.sizes {
		if strings.HasPrefix(k, prefix) {
			keys = append(keys, k)
		}
	}
	slices.Sort(keys)
	return keys, nil
}

func (s *Store) Remove(pkg string) error {
	h, err := s.lock(pkg)
	if err != nil {
		return err
	}
	defer h.mu.Unlock()
	h.loaded, h.sizes, h.total = false, nil, 0
	if err := os.RemoveAll(s.folder(pkg)); err != nil {
		return err
	}
	_ = os.Remove(filepath.Dir(s.folder(pkg)))
	return nil
}
