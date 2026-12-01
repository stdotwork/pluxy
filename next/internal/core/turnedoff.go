package core

import (
	"encoding/json"
	"errors"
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
	Format   int      `json:"format"`
	Accounts []string `json:"accounts"`
}

type turnedOff struct {
	path string

	mu  sync.Mutex
	ids map[string]bool
}

func newTurnedOff(stateDir string) *turnedOff {
	t := &turnedOff{path: filepath.Join(stateDir, turnedOffFileName), ids: map[string]bool{}}
	b, err := os.ReadFile(t.path)
	if errors.Is(err, fs.ErrNotExist) {
		return t
	}
	var f turnedOffFile
	if err == nil {
		err = json.Unmarshal(b, &f)
	}
	switch {
	case err != nil:
		log.Printf("error: accounts turned off: %s cannot be read, so every account set in the config is on: %v", t.path, err)
	case f.Format != turnedOffFileFormat:
		log.Printf("error: accounts turned off: %s has format %d, and this core reads format %d, so every account set in the config is on", t.path, f.Format, turnedOffFileFormat)
	default:
		for _, id := range f.Accounts {
			t.ids[id] = true
		}
	}
	return t
}

func (t *turnedOff) has(id string) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.ids[id]
}

func (t *turnedOff) set(id string, off bool, exists func(id string) bool) error {
	t.mu.Lock()
	defer t.mu.Unlock()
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
	ids := append([]string{}, slices.Sorted(maps.Keys(next))...)
	b, err := json.MarshalIndent(turnedOffFile{Format: turnedOffFileFormat, Accounts: ids}, "", "  ")
	if err != nil {
		return err
	}
	if err := private.WritePath(t.path, append(b, '\n'), private.WriteOptions{Mode: 0o600}); err != nil {
		return err
	}
	t.ids = next
	return nil
}
