package resources

import (
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"
)

func storeAt(max int, lifetimes map[string]time.Duration, now *time.Time) *Store {
	s := New(max, lifetimes)
	s.now = func() time.Time { return *now }
	return s
}

func TestBindAndLookupByKind(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	s := storeAt(0, nil, &now)
	s.Bind("file", "files/abc", Owner{Account: "a"})
	s.Bind("cache", "files/abc", Owner{Account: "b", Model: "m"})
	if o, ok := s.Lookup("file", "files/abc"); !ok || o.Account != "a" {
		t.Errorf("file = %+v %v, want account a", o, ok)
	}
	if o, ok := s.Lookup("cache", "files/abc"); !ok || o != (Owner{Account: "b", Model: "m"}) {
		t.Errorf("cache = %+v %v, want account b with model m", o, ok)
	}
	if _, ok := s.Lookup("batch", "files/abc"); ok {
		t.Error("an id bound under one kind answered for another")
	}
	s.Bind("file", "files/abc", Owner{Account: "c"})
	if o, _ := s.Lookup("file", "files/abc"); o.Account != "c" {
		t.Errorf("rebound file = %+v, want account c", o)
	}
}

func TestKindLifetimes(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	s := storeAt(0, map[string]time.Duration{"file": 48 * time.Hour, "video": 24 * time.Hour}, &now)
	s.Bind("file", "f", Owner{Account: "a"})
	s.Bind("video", "v", Owner{Account: "a"})
	s.Bind("batch", "b", Owner{Account: "a"})
	now = now.Add(24*time.Hour - time.Second)
	if _, ok := s.Lookup("video", "v"); !ok {
		t.Fatal("a video binding ended before its kind's lifetime")
	}
	now = now.Add(time.Second)
	if _, ok := s.Lookup("video", "v"); ok {
		t.Error("a video binding outlived its kind's lifetime")
	}
	if _, ok := s.Lookup("file", "f"); !ok {
		t.Error("a file binding ended with the video lifetime")
	}
	now = now.Add(24 * time.Hour)
	if _, ok := s.Lookup("file", "f"); ok {
		t.Error("a file binding outlived its kind's lifetime")
	}
	if s.Len() != 1 {
		t.Errorf("Len = %d after the expired bindings were looked up, want 1", s.Len())
	}
	now = now.Add(365 * 24 * time.Hour)
	if _, ok := s.Lookup("batch", "b"); !ok {
		t.Error("a binding of a kind with no lifetime ended by time")
	}
}

func TestBindUntilTheUpstreamExpiry(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	s := storeAt(0, map[string]time.Duration{"cache": time.Hour}, &now)
	s.BindUntil("cache", "c", Owner{Account: "a"}, now.Add(3*time.Hour))
	now = now.Add(2 * time.Hour)
	if _, ok := s.Lookup("cache", "c"); !ok {
		t.Fatal("the kind's lifetime overrode the upstream's later expiry")
	}
	s.BindUntil("cache", "c", Owner{Account: "a"}, now.Add(-time.Second))
	if _, ok := s.Lookup("cache", "c"); ok {
		t.Error("binding again with a past expiry kept the old binding")
	}
	if s.Len() != 0 {
		t.Errorf("Len = %d, want a binding that had already expired left out", s.Len())
	}
}

func TestOldestUnusedBindingGoesFirst(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	s := storeAt(2, nil, &now)
	s.Bind("k", "1", Owner{Account: "a"})
	s.Bind("k", "2", Owner{Account: "b"})
	if _, ok := s.Lookup("k", "1"); !ok {
		t.Fatal("binding 1 missing")
	}
	s.Bind("k", "3", Owner{Account: "c"})
	if _, ok := s.Lookup("k", "2"); ok {
		t.Error("the least recently used binding stayed past the limit")
	}
	for _, id := range []string{"1", "3"} {
		if _, ok := s.Lookup("k", id); !ok {
			t.Errorf("binding %s was dropped for the limit", id)
		}
	}
	if s.Len() != 2 {
		t.Errorf("Len = %d, want 2", s.Len())
	}
	if New(0, nil).max != DefaultMax {
		t.Errorf("New(0) holds %d, want DefaultMax", New(0, nil).max)
	}
}

func TestForgetAndRefusedBindings(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	s := storeAt(0, nil, &now)
	s.Bind("k", "x", Owner{Account: "a"})
	s.Forget("k", "x")
	s.Forget("k", "never")
	if _, ok := s.Lookup("k", "x"); ok {
		t.Error("a forgotten binding answered")
	}
	s.Bind("k", "", Owner{Account: "a"})
	s.Bind("k", "no-account", Owner{})
	s.Bind("k", strings.Repeat("x", MaxIDBytes+1), Owner{Account: "a"})
	s.Bind("k", strings.Repeat("y", MaxIDBytes), Owner{Account: "a"})
	if s.Len() != 1 {
		t.Errorf("Len = %d, want only the id of MaxIDBytes recorded", s.Len())
	}
	var none *Store
	none.Bind("k", "x", Owner{Account: "a"})
	none.Forget("k", "x")
	if _, ok := none.Lookup("k", "x"); ok || none.Len() != 0 {
		t.Error("a nil store remembered something")
	}
}

func TestConcurrentUse(t *testing.T) {
	s := New(64, map[string]time.Duration{"k": time.Hour})
	var wg sync.WaitGroup
	for g := range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range 500 {
				id := fmt.Sprint(i % 100)
				s.Bind("k", id, Owner{Account: fmt.Sprint(g)})
				s.Lookup("k", id)
				if i%7 == 0 {
					s.Forget("k", id)
				}
			}
		}()
	}
	wg.Wait()
	if s.Len() > 64 {
		t.Errorf("Len = %d, over the limit of 64", s.Len())
	}
}

func TestSavedBindingsRestoreInOrder(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	s := storeAt(3, map[string]time.Duration{"upload": time.Hour}, &now)
	s.Bind("file", "f1", Owner{Account: "a"})
	s.Bind("batch", "b1", Owner{Account: "b", Model: "m"})
	s.Bind("upload", "u1", Owner{Account: "a"})
	s.Lookup("file", "f1")
	saved := s.Saved()
	if len(saved) != 3 || saved[0].ID != "f1" || saved[1].ID != "u1" || saved[2] != (Saved{Kind: "batch", ID: "b1", Account: "b", Model: "m"}) {
		t.Fatalf("Saved = %+v, want f1, u1, b1, the most recently used first", saved)
	}
	if !saved[1].Expires.Equal(now.Add(time.Hour)) {
		t.Errorf("saved upload expires %v, want %v", saved[1].Expires, now.Add(time.Hour))
	}

	later := now.Add(2 * time.Hour)
	r := storeAt(2, nil, &later)
	r.Restore(append(saved, Saved{Kind: "file", ID: "f2", Account: "c"}))
	if o, ok := r.Lookup("file", "f1"); !ok || o.Account != "a" {
		t.Errorf("restored f1 = %+v %v, want account a", o, ok)
	}
	if o, ok := r.Lookup("batch", "b1"); !ok || o != (Owner{Account: "b", Model: "m"}) {
		t.Errorf("restored b1 = %+v %v, want account b with model m", o, ok)
	}
	if _, ok := r.Lookup("upload", "u1"); ok {
		t.Error("an upload that expired while core was stopped was restored")
	}
	if _, ok := r.Lookup("file", "f2"); ok || r.Len() != 2 {
		t.Errorf("Len = %d, f2 restored %v: want the store's limit of 2 kept", r.Len(), ok)
	}
}

func TestRestoreSkipsBadAndHeldBindings(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	s := storeAt(0, nil, &now)
	s.Bind("file", "held", Owner{Account: "new"})
	s.Restore([]Saved{
		{Kind: "file", ID: "held", Account: "old"},
		{Kind: "", ID: "x", Account: "a"},
		{Kind: "file", ID: "", Account: "a"},
		{Kind: "file", ID: "y", Account: ""},
		{Kind: "file", ID: strings.Repeat("z", MaxIDBytes+1), Account: "a"},
		{Kind: "file", ID: "gone", Account: "a", Expires: now},
		{Kind: "file", ID: "ok", Account: "a", Expires: now.Add(time.Second)},
	})
	if o, _ := s.Lookup("file", "held"); o.Account != "new" {
		t.Errorf("held = %+v, want the binding made since start kept", o)
	}
	if s.Len() != 2 {
		t.Errorf("Len = %d, want 2: held and ok", s.Len())
	}
}

func TestChangesSignalAddsMovesExpiriesAndRemovals(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	s := storeAt(1, nil, &now)
	owner := Owner{Account: "a"}
	expires := now.Add(time.Hour)
	signalled := func() bool {
		select {
		case <-s.Changes():
			return true
		default:
			return false
		}
	}
	steps := []struct {
		name string
		do   func()
		want bool
	}{
		{"add", func() { s.Bind("file", "f", owner) }, true},
		{"bind again to the same owner", func() { s.Bind("file", "f", owner) }, false},
		{"add expiry", func() { s.BindUntil("file", "f", owner, expires) }, true},
		{"same expiry", func() { s.BindUntil("file", "f", owner, expires.UTC()) }, false},
		{"extend expiry", func() { s.BindUntil("file", "f", owner, expires.Add(time.Hour)) }, true},
		{"shorten expiry", func() { s.BindUntil("file", "f", owner, expires) }, true},
		{"remove expiry", func() { s.Bind("file", "f", owner) }, true},
		{"look up", func() { s.Lookup("file", "f") }, false},
		{"move to another owner", func() { s.Bind("file", "f", Owner{Account: "b"}) }, true},
		{"evict by adding past the limit", func() { s.Bind("file", "g", Owner{Account: "a"}) }, true},
		{"forget", func() { s.Forget("file", "g") }, true},
		{"forget what is not held", func() { s.Forget("file", "g") }, false},
	}
	for _, step := range steps {
		step.do()
		if got := signalled(); got != step.want {
			t.Errorf("%s: signalled %v, want %v", step.name, got, step.want)
		}
	}
}
