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

	"github.com/stdotwork/pluxy/internal/cred"
	"github.com/stdotwork/pluxy/internal/keptfile"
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
	file *keptfile.File

	mu       sync.Mutex
	ids      offAccounts
	versions map[string]uint64
	unsure   error
}

func newTurnedOff(stateDir string) *turnedOff {
	t := &turnedOff{ids: offAccounts{}, versions: map[string]uint64{}, file: keptfile.New(filepath.Join(stateDir, turnedOffFileName), "accounts turned off",
		"every account set in the config is off until you turn it on", func(b []byte) error { _, err := parseTurnedOff(b); return err })}
	b, err := t.file.Load()
	switch {
	case err == nil:
		t.ids, _ = parseTurnedOff(b)
	case !errors.Is(err, fs.ErrNotExist):
		t.unsure = err
	}
	return t
}

func parseTurnedOff(b []byte) (offAccounts, error) {
	var f turnedOffFile
	if err := json.Unmarshal(b, &f); err != nil {
		return nil, err
	}
	if f.Format == nil {
		return nil, errors.New("it has no format")
	}
	if err := keptfile.Version(*f.Format, turnedOffFileFormat); err != nil {
		return nil, err
	}
	ids := offAccounts{}
	for _, id := range f.Accounts {
		ids[id] = nil
		if until, timed := f.Until[id]; timed {
			ids[id] = &until
		}
	}
	return ids, nil
}

func (t *turnedOff) has(id string) bool {
	return t.when(id).Off
}

func (t *turnedOff) when(id string) cred.Switch {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.current(id)
}

func (t *turnedOff) current(id string) cred.Switch {
	until, off := t.ids[id]
	if t.unsure != nil {
		off, until = true, nil
	}
	return cred.Switch{Off: off, Until: until, Version: t.versions[id]}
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

func (t *turnedOff) set(id string, turn cred.Switch, exists func(id string) bool, check func(cred.Switch) error) (cred.Switch, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	before := t.current(id)
	if check != nil {
		if err := check(before); err != nil {
			return before, err
		}
	}
	if turn.Off && !exists(id) {
		return before, fmt.Errorf("the config has no account %q", id)
	}
	if t.unsure != nil {
		return before, t.unsure
	}
	next := offAccounts{}
	for k, v := range t.ids {
		if exists(k) {
			next[k] = v
		}
	}
	if turn.Off {
		next[id] = turn.Until
	} else {
		delete(next, id)
	}
	err := t.save(next)
	if !before.SamePause(t.current(id)) {
		t.versions[id]++
	}
	return t.current(id), err
}

func (t *turnedOff) keepOnly(accounts []string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	maps.DeleteFunc(t.versions, func(id string, _ uint64) bool { return !slices.Contains(accounts, id) })
	next := maps.Clone(t.ids)
	maps.DeleteFunc(next, func(id string, _ *time.Time) bool { return !slices.Contains(accounts, id) })
	if t.unsure != nil {
		for _, id := range accounts {
			next[id] = nil
		}
	} else if len(next) == len(t.ids) {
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
	if err := t.file.SaveJSON(turnedOffFile{Format: &format, Accounts: ids, Until: times}); err != nil {
		if b, readErr := t.file.Peek(); readErr == nil && t.unsure == nil {
			t.ids, _ = parseTurnedOff(b)
		}
		return err
	}
	t.ids, t.unsure = next, nil
	return nil
}
