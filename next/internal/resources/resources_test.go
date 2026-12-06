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
