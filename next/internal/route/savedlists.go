package route

import (
	"time"

	"github.com/stdotwork/pluxy/next/protocol"
)

type SavedList struct {
	Key  string              `json:"key"`
	At   time.Time           `json:"at"`
	List *protocol.ModelList `json:"list"`
}

func (r *Router) SavedLists(key func(*Account) string) map[string]SavedList {
	accounts, _ := r.knownSnapshot()
	out := map[string]SavedList{}
	r.lists.mu.Lock()
	defer r.lists.mu.Unlock()
	for _, a := range accounts {
		e := r.lists.entries[a.ID]
		if e == nil || !isClosed(e.done) || e.list == nil || e.readAt.IsZero() {
			continue
		}
		out[a.ID] = SavedList{Key: key(a), At: e.readAt, List: e.list}
	}
	return out
}

func (r *Router) SeedLists(saved map[string]SavedList, key func(*Account) string) {
	accounts, _ := r.knownSnapshot()
	r.lists.mu.Lock()
	defer r.lists.mu.Unlock()
	for _, a := range accounts {
		s, ok := saved[a.ID]
		if !ok || s.List == nil || s.Key != key(a) {
			continue
		}
		if _, exists := r.lists.entries[a.ID]; exists {
			continue
		}
		if r.lists.entries == nil {
			r.lists.entries = map[string]*catalogEntry{}
		}
		done := make(chan struct{})
		close(done)
		r.lists.entries[a.ID] = &catalogEntry{done: done, list: s.List, readAt: s.At, refreshAt: r.nextRefresh(s.At)}
	}
}
