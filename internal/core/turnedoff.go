package core

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"maps"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/stdotwork/pluxy/internal/private"
)

const (
	turnedOffFileName   = "turned-off.json"
	turnedOffFileFormat = 0
)

type turnedOffFile struct {
	Format   *int     `json:"format"`
	Accounts []string `json:"accounts"`
	Until    offTimes `json:"until,omitempty"`
}

type offTimes map[string]time.Time

type offAccounts map[string]*time.Time

type turnedOff struct {
	path string

	mu  sync.Mutex
	ids offAccounts
}

func newTurnedOff(stateDir string) *turnedOff {
	t := &turnedOff{path: filepath.Join(stateDir, turnedOffFileName), ids: offAccounts{}}
	ids, err := readTurnedOff(t.path)
	if err != nil {
		log.Printf("error: accounts turned off: %v, so every account set in the config is on", err)
		return t
	}
	t.ids = ids
	return t
}

func readTurnedOff(path string) (offAccounts, error) {
	ids := offAccounts{}
	b, err := private.ReadFile(path)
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
		ids[id] = nil
		if until, timed := f.Until[id]; timed {
			ids[id] = &until
		}
	}
	return ids, nil
}

func (t *turnedOff) has(id string) bool {
	off, _ := t.when(id)
	return off
}

func (t *turnedOff) when(id string) (off bool, until *time.Time) {
	t.mu.Lock()
	defer t.mu.Unlock()
	until, off = t.ids[id]
	return off, until
}

func (t *turnedOff) due(now time.Time) []string {
	t.mu.Lock()
	defer t.mu.Unlock()
	var ids []string
	for id, until := range t.ids {
		if until != nil && !until.After(now) {
			ids = append(ids, id)
		}
	}
	return ids
}

func (t *turnedOff) set(id string, off bool, until *time.Time, exists func(id string) bool) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if off && !exists(id) {
		return fmt.Errorf("the config has no account %q", id)
	}
	next := offAccounts{}
	for k, v := range t.ids {
		if exists(k) {
			next[k] = v
		}
	}
	if off {
		next[id] = until
	} else {
		delete(next, id)
	}
	return t.save(next)
}

func (t *turnedOff) forget(exists func(id string) bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	next := maps.Clone(t.ids)
	maps.DeleteFunc(next, func(id string, _ *time.Time) bool { return !exists(id) })
	if len(next) == len(t.ids) {
		return
	}
	if err := t.save(next); err != nil {
		log.Printf("error: accounts turned off: %v", err)
	}
}

func (t *turnedOff) save(next offAccounts) error {
	format := turnedOffFileFormat
	ids := append([]string{}, slices.Sorted(maps.Keys(next))...)
	times := offTimes{}
	for id, until := range next {
		if until != nil {
			times[id] = *until
		}
	}
	b, err := json.MarshalIndent(turnedOffFile{Format: &format, Accounts: ids, Until: times}, "", "  ")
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
