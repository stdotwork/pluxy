package server

import (
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/bcrypt"
)

var keyHashShape = regexp.MustCompile(`^\$2[aby]\$\d{2}\$[./A-Za-z0-9]{53}$`)

const MaxHashedKey = 72

const keyCacheSize = 64

var bcryptSlots = make(chan struct{}, 2)

var keySlotWait = 2 * time.Second

const untilFree time.Duration = -1

var ErrKeyCheckBusy = errors.New("core is busy checking management keys; try again")

func takeSlot(wait time.Duration) bool {
	if wait == untilFree {
		bcryptSlots <- struct{}{}
		return true
	}
	t := time.NewTimer(wait)
	defer t.Stop()
	select {
	case bcryptSlots <- struct{}{}:
		return true
	case <-t.C:
		return false
	}
}

func IsKeyHash(stored string) bool { return strings.HasPrefix(stored, "$2") }

func usableKeyHash(stored string) bool {
	if !keyHashShape.MatchString(stored) {
		return false
	}
	_, err := bcrypt.Cost([]byte(stored))
	return err == nil
}

func checkKeyHash(stored, path string) error {
	if !IsKeyHash(stored) || usableKeyHash(stored) {
		return nil
	}
	field := "management_key"
	if IsYAML(path) {
		field = "remote-management.secret-key"
	}
	return fmt.Errorf("config %s: %s looks like a bcrypt hash (it starts with $2), but not one core can check: core reads bcrypt hashes of version 2a, 2b or 2y, "+
		"with a cost from 04 to 31, 60 characters long. Core does not start on it: put a new management key there in clear, and core replaces it with its hash when it starts "+
		"(once core runs, pluxy key rotate-management --show-key makes another key and shows it once)", path, field)
}

func CanHashKey(key string) bool { return key != "" && !IsKeyHash(key) && len(key) <= MaxHashedKey }

func HashKey(key string) (string, error) {
	return hashKeyAt(key, bcrypt.DefaultCost)
}

func hashKeyAt(key string, cost int) (string, error) {
	takeSlot(untilFree)
	defer func() { <-bcryptSlots }()
	b, err := bcrypt.GenerateFromPassword([]byte(key), cost)
	return string(b), err
}

func KeyMatches(stored, sent string) bool {
	ok, _ := keyMatches(stored, sent, bcrypt.CompareHashAndPassword, untilFree)
	return ok
}

func keyMatches(stored, sent string, compare func(hash, key []byte) error, wait time.Duration) (bool, error) {
	if stored == "" || sent == "" {
		return false, nil
	}
	if !IsKeyHash(stored) {
		a, b := sha256.Sum256([]byte(stored)), sha256.Sum256([]byte(sent))
		return subtle.ConstantTimeCompare(a[:], b[:]) == 1, nil
	}
	if !takeSlot(wait) {
		return false, ErrKeyCheckBusy
	}
	defer func() { <-bcryptSlots }()
	return compare([]byte(stored), []byte(sent)) == nil, nil
}

type KeyCheck struct {
	mu      sync.Mutex
	hash    string
	matched [][sha256.Size]byte
	compare func(hash, key []byte) error
}

func NewKeyCheck() *KeyCheck { return &KeyCheck{compare: bcrypt.CompareHashAndPassword} }

func (k *KeyCheck) Matches(stored, sent string) bool {
	ok, _ := k.check(stored, sent, k.compare, untilFree)
	return ok
}

func (k *KeyCheck) MatchesSoon(stored, sent string, refusedBefore func() bool) (bool, error) {
	if refusedBefore() {
		return false, nil
	}
	return k.check(stored, sent, func(hash, key []byte) error {
		if refusedBefore() {
			return bcrypt.ErrMismatchedHashAndPassword
		}
		return k.compare(hash, key)
	}, keySlotWait)
}

func (k *KeyCheck) check(stored, sent string, compare func(hash, key []byte) error, wait time.Duration) (bool, error) {
	if !IsKeyHash(stored) || sent == "" {
		return keyMatches(stored, sent, compare, wait)
	}
	d := sha256.Sum256([]byte(sent))
	if k.remembered(stored, d) {
		return true, nil
	}
	ok, err := keyMatches(stored, sent, compare, wait)
	if ok {
		k.remember(stored, d)
	}
	return ok, err
}

func (k *KeyCheck) Remember(hash, key string) {
	if IsKeyHash(hash) && key != "" {
		k.remember(hash, sha256.Sum256([]byte(key)))
	}
}

func (k *KeyCheck) Same(a, b string) bool {
	switch {
	case a == b:
		return true
	case IsKeyHash(a) == IsKeyHash(b):
		return false
	case IsKeyHash(a):
		return k.Matches(a, b)
	}
	return k.Matches(b, a)
}

func (k *KeyCheck) remembered(hash string, d [sha256.Size]byte) bool {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.hash != hash {
		return false
	}
	found := 0
	for _, m := range k.matched {
		found |= subtle.ConstantTimeCompare(m[:], d[:])
	}
	return found == 1
}

func (k *KeyCheck) remember(hash string, d [sha256.Size]byte) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.hash != hash {
		k.hash, k.matched = hash, nil
	}
	for _, m := range k.matched {
		if m == d {
			return
		}
	}
	if len(k.matched) == keyCacheSize {
		k.matched = k.matched[1:]
	}
	k.matched = append(k.matched, d)
}
