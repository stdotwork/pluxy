package core

import (
	"maps"
	"sync"

	"github.com/stdotwork/pluxy/internal/host"
)

const checkedFile = "extensions.json"

type checkedStore struct {
	file  stateFile
	mu    sync.Mutex
	known map[string]*host.Checked
	tried map[string]string
}

func newCheckedStore(dir string) *checkedStore {
	k := &checkedStore{file: newStateFile[map[string]*host.Checked](dir, checkedFile, "extension checks", "pluxy checks the extensions again"), tried: map[string]string{}}
	if !k.file.load(&k.known) || k.known == nil {
		k.known = map[string]*host.Checked{}
	}
	return k
}

func (k *checkedStore) get(path string) *host.Checked {
	k.mu.Lock()
	defer k.mu.Unlock()
	check := k.known[path]
	if !check.Current() {
		return nil
	}
	return check
}

func (k *checkedStore) triedBefore(path, fingerprint string) bool {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.tried[path] == fingerprint
}

func (k *checkedStore) markTried(path, fingerprint string) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.tried[path] = fingerprint
}

func (k *checkedStore) keep(exts map[string]*host.Managed, off []string, offInfo map[string]*host.Checked) {
	known := make(map[string]*host.Checked, len(exts)+len(off))
	k.mu.Lock()
	for _, path := range off {
		c := offInfo[path]
		if c == nil {
			c = k.known[path]
		}
		if c != nil {
			known[path] = c
		}
	}
	for _, g := range exts {
		known[g.Path()] = g.Checked()
	}
	k.known = known
	k.mu.Unlock()
	k.file.save(maps.Clone(known))
}
