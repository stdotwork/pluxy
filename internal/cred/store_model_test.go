package cred

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"math/rand/v2"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

type memoryBackend struct {
	mu     sync.Mutex
	files  map[string][]byte
	locked bool
	failed bool
	moves  []TakenMove
	kept   []KeptID
	pauses map[string]*time.Time
	home   string
}

type unlock func() error

func (u unlock) Close() error { return u() }

func (b *memoryBackend) Lock() (io.Closer, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.locked {
		return nil, errors.New("the credential store is in use")
	}
	b.locked = true
	return unlock(func() error {
		b.mu.Lock()
		defer b.mu.Unlock()
		b.locked = false
		return nil
	}), nil
}

func (b *memoryBackend) Load() ([]Record, []Broken, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	var out []Record
	for _, raw := range b.files {
		var r Record
		if err := json.Unmarshal(raw, &r); err != nil {
			return nil, nil, err
		}
		out = append(out, r)
	}
	return out, nil, nil
}

func (b *memoryBackend) Save(r Record) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.failed {
		return errors.New("disk full")
	}
	raw, err := json.Marshal(r)
	if err != nil {
		return err
	}
	b.files[r.ID] = raw
	return nil
}

func (b *memoryBackend) LoadMoves() ([]TakenMove, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return slices.Clone(b.moves), nil
}

func (b *memoryBackend) SaveMoves(moves []TakenMove) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.moves = slices.Clone(moves)
	return nil
}

func (b *memoryBackend) LoadKeptIDs() ([]KeptID, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return slices.Clone(b.kept), nil
}

func (b *memoryBackend) SaveKeptIDs(ids []KeptID) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.kept = slices.Clone(ids)
	return nil
}

func (b *memoryBackend) LoadLeasePauses(home string) (map[string]*time.Time, error) {
	if home != b.home {
		return nil, nil
	}
	return maps.Clone(b.pauses), nil
}

func (b *memoryBackend) SaveLeasePauses(home string, pauses map[string]*time.Time) error {
	b.home, b.pauses = home, maps.Clone(pauses)
	return nil
}

func (b *memoryBackend) KeepLeasePauses(home string) error {
	if b.home != home {
		b.pauses = nil
	}
	return nil
}

func (b *memoryBackend) Delete(id string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	delete(b.files, id)
	return nil
}

type modelAccount struct {
	registration string
	version      uint64
	label        string
}

func TestStoreFollowsASimpleModelThroughCreateUpdateKeepDeleteAndReopen(t *testing.T) {
	ids := []string{"a", "A", "b", "c.d", "e-1", "e-1.", "bad id", "", "-x", "Work", "work", strings.Repeat("z", 128), strings.Repeat("z", 129)}
	for seed := range uint64(40) {
		t.Run(fmt.Sprint("seed", seed), func(t *testing.T) {
			r := rand.New(rand.NewPCG(seed, 7))
			backend := &memoryBackend{files: map[string][]byte{}}
			store, err := Open(backend)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { store.Close() })

			memory := map[string]modelAccount{}
			saved := map[string]modelAccount{}
			unsaved := map[string]bool{}
			taken := func(id string) (string, bool) {
				for have := range memory {
					if strings.EqualFold(have, id) {
						return have, true
					}
				}
				return "", false
			}
			pick := func() string {
				if len(memory) > 0 && r.IntN(3) > 0 {
					have := make([]string, 0, len(memory))
					for id := range memory {
						have = append(have, id)
					}
					slices.Sort(have)
					return have[r.IntN(len(have))]
				}
				return ids[r.IntN(len(ids))]
			}
			check := func(step int, op string) {
				t.Helper()
				list := store.List()
				if len(list) != len(memory) {
					t.Fatalf("step %d after %s: store holds %d accounts, model %d", step, op, len(list), len(memory))
				}
				if !slices.IsSortedFunc(list, func(a, b Record) int { return strings.Compare(a.ID, b.ID) }) {
					t.Fatalf("step %d after %s: List is not in ID order", step, op)
				}
				for _, rec := range list {
					want, ok := memory[rec.ID]
					if !ok || rec.Registration != want.registration || rec.Version != want.version || rec.Label != want.label ||
						rec.Account.ID != rec.ID || rec.Account.Credential != nil || rec.Format != RecordFormat {
						t.Fatalf("step %d after %s: %s is %+v, model %+v", step, op, rec.ID, rec, want)
					}
					if got, ok := store.Get(rec.ID); !ok || got.Version != rec.Version {
						t.Fatalf("step %d after %s: Get(%s) disagrees with List", step, op, rec.ID)
					}
				}
				wantUnsaved := []string{}
				for id := range unsaved {
					wantUnsaved = append(wantUnsaved, id)
				}
				slices.Sort(wantUnsaved)
				if got := store.Unsaved(); !slices.Equal(got, wantUnsaved) && (len(got) != 0 || len(wantUnsaved) != 0) {
					t.Fatalf("step %d after %s: Unsaved = %v, model %v", step, op, got, wantUnsaved)
				}
			}

			for step := range 60 {
				id := pick()
				op := ""
				switch n := r.IntN(14); {
				case n < 3:
					op = "create " + id
					backend.failed = r.IntN(6) == 0
					rec, err := store.Create(Record{ID: id, Extension: provID, State: StateActive, Label: "first"})
					_, exists := taken(id)
					switch {
					case !ValidID(id):
						if err == nil {
							t.Fatalf("step %d: Create(%q) succeeded, want an invalid ID refused", step, id)
						}
					case exists:
						if !errors.Is(err, ErrExists) {
							t.Fatalf("step %d: Create(%q) = %v, want ErrExists", step, id, err)
						}
					case backend.failed:
						if err == nil {
							t.Fatalf("step %d: Create(%q) succeeded on a failing backend", step, id)
						}
					default:
						if err != nil || rec.Version != 1 || rec.Registration == "" {
							t.Fatalf("step %d: Create(%q) = %+v, %v", step, id, rec, err)
						}
						for _, other := range memory {
							if other.registration == rec.Registration {
								t.Fatalf("step %d: Create(%q) reused a registration", step, id)
							}
						}
						memory[id] = modelAccount{rec.Registration, 1, "first"}
						saved[id] = memory[id]
					}
					backend.failed = false
				case n < 8:
					keep := n >= 6
					op = fmt.Sprintf("update %s keep=%v", id, keep)
					have, known := memory[id]
					registration, version := have.registration, have.version
					stale := ""
					switch r.IntN(6) {
					case 0:
						version++
						stale = "version"
					case 1:
						registration += "x"
						stale = "registration"
					}
					backend.failed = r.IntN(4) == 0
					label := fmt.Sprint("label", step)
					change := func(rec *Record) {
						rec.Label = label
						rec.ID, rec.Registration, rec.Version, rec.Extension, rec.Format = "other", "forged", 99, "other-ext", 5
					}
					var rec Record
					var err error
					if keep {
						rec, err = store.Keep(id, registration, version, change)
					} else {
						rec, err = store.Update(id, registration, version, change)
					}
					var unsavedErr *UnsavedError
					switch {
					case !known:
						if !errors.Is(err, ErrNotFound) {
							t.Fatalf("step %d: %s = %v, want ErrNotFound", step, op, err)
						}
					case stale != "":
						if !errors.Is(err, ErrStale) {
							t.Fatalf("step %d: %s with a stale %s = %v, want ErrStale", step, op, stale, err)
						}
					case backend.failed && keep:
						if !errors.As(err, &unsavedErr) {
							t.Fatalf("step %d: %s on a failing backend = %v, want UnsavedError", step, op, err)
						}
						memory[id] = modelAccount{have.registration, have.version + 1, label}
						unsaved[id] = true
					case backend.failed:
						if err == nil {
							t.Fatalf("step %d: %s on a failing backend succeeded", step, op)
						}
					default:
						if err != nil || rec.ID != id || rec.Registration != have.registration || rec.Version != have.version+1 || rec.Extension != provID || rec.Format != RecordFormat {
							t.Fatalf("step %d: %s = %+v, %v", step, op, rec, err)
						}
						memory[id] = modelAccount{have.registration, have.version + 1, label}
						saved[id] = memory[id]
						delete(unsaved, id)
					}
					backend.failed = false
				case n < 9:
					op = "flush " + id
					backend.failed = r.IntN(3) == 0
					err := store.Flush(id)
					switch {
					case !unsaved[id]:
						if err != nil {
							t.Fatalf("step %d: Flush(%s) = %v with nothing unsaved", step, id, err)
						}
					case backend.failed:
						if err == nil {
							t.Fatalf("step %d: Flush(%s) succeeded on a failing backend", step, id)
						}
					default:
						if err != nil {
							t.Fatalf("step %d: Flush(%s) = %v", step, id, err)
						}
						saved[id] = memory[id]
						delete(unsaved, id)
					}
					backend.failed = false
				case n < 11:
					op = "delete " + id
					err := store.Delete(id)
					if _, known := memory[id]; !known {
						if !errors.Is(err, ErrNotFound) {
							t.Fatalf("step %d: Delete(%q) = %v, want ErrNotFound", step, id, err)
						}
						break
					}
					if err != nil {
						t.Fatalf("step %d: Delete(%q) = %v", step, id, err)
					}
					delete(memory, id)
					delete(saved, id)
					delete(unsaved, id)
				default:
					op = "reopen"
					if second, err := Open(backend); err == nil {
						second.Close()
						t.Fatalf("step %d: a second store opened while the first held the lock", step)
					}
					if err := store.Close(); err != nil {
						t.Fatal(err)
					}
					if store, err = Open(backend); err != nil {
						t.Fatalf("step %d: reopen: %v", step, err)
					}
					memory = copyModel(saved)
					unsaved = map[string]bool{}
				}
				check(step, op)
			}
		})
	}
}

func copyModel(in map[string]modelAccount) map[string]modelAccount {
	out := make(map[string]modelAccount, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}
