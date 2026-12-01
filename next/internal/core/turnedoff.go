package core

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sync"

	"github.com/stdotwork/pluxy/next/internal/private"
)

const (
	turnedOffFileName   = "turned-off.json"
	turnedOffFileFormat = 0
)

type turnedOffFile struct {
	Format   *int     `json:"format"`
	Accounts []string `json:"accounts"`
}

type turnedOff struct {
	path string

	mu  sync.Mutex
	ids map[string]bool
}

func newTurnedOff(stateDir string) *turnedOff {
	t := &turnedOff{path: filepath.Join(stateDir, turnedOffFileName), ids: map[string]bool{}}
	ids, err := readTurnedOff(t.path)
	if err != nil {
		log.Printf("error: accounts turned off: %v, so every account set in the config is on", err)
		return t
	}
	t.ids = ids
	return t
}

func readTurnedOff(path string) (map[string]bool, error) {
	ids := map[string]bool{}
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return ids, nil
	}
	var f turnedOffFile
	if err == nil {
		err = json.Unmarshal(b, &f)
	}
	switch {
	case err != nil:
		return nil, fmt.Errorf("%s cannot be read: %w", path, err)
	case f.Format == nil:
		return nil, fmt.Errorf("%s has no format", path)
	case *f.Format != turnedOffFileFormat:
		return nil, fmt.Errorf("%s has format %d, and this core reads format %d", path, *f.Format, turnedOffFileFormat)
	}
	for _, id := range f.Accounts {
		ids[id] = true
	}
	return ids, nil
}

func (t *turnedOff) has(id string) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.ids[id]
}

func (t *turnedOff) set(id string, off bool, exists func(id string) bool) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if off && !exists(id) {
		return fmt.Errorf("the config has no account %q", id)
	}
	next := map[string]bool{}
	for k := range t.ids {
		if exists(k) {
			next[k] = true
		}
	}
	if off {
		next[id] = true
	} else {
		delete(next, id)
	}
	return t.save(next)
}

func (t *turnedOff) forget(exists func(id string) bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	next := maps.Clone(t.ids)
	maps.DeleteFunc(next, func(id string, _ bool) bool { return !exists(id) })
	if len(next) == len(t.ids) {
		return
	}
	if err := t.save(next); err != nil {
		log.Printf("error: accounts turned off: %v", err)
	}
}

func (t *turnedOff) save(next map[string]bool) error {
	format := turnedOffFileFormat
	ids := append([]string{}, slices.Sorted(maps.Keys(next))...)
	b, err := json.MarshalIndent(turnedOffFile{Format: &format, Accounts: ids}, "", "  ")
	if err != nil {
		return err
	}
	if err := private.WritePath(t.path, append(b, '\n'), private.WriteOptions{Mode: 0o600}); err != nil {
		if ids, readErr := readTurnedOff(t.path); readErr == nil {
			t.ids = ids
		}
		return err
	}
	t.ids = next
	return nil
}
