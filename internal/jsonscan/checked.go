package jsonscan

import (
	"hash/maphash"
	"sync"
)

const checkedMin = 32 << 10

type checkedKey struct {
	n   int
	sum uint64
}

var checkedBodies struct {
	sync.Mutex
	keys [64]checkedKey
	next int
}

var checkedSeed = maphash.MakeSeed()

func checked(data []byte) (bool, checkedKey) {
	if len(data) < checkedMin {
		return false, checkedKey{}
	}
	key := checkedKey{n: len(data), sum: maphash.Bytes(checkedSeed, data)}
	checkedBodies.Lock()
	defer checkedBodies.Unlock()
	for _, k := range checkedBodies.keys {
		if k == key {
			return true, key
		}
	}
	return false, key
}

func rememberChecked(key checkedKey) {
	if key.n == 0 {
		return
	}
	checkedBodies.Lock()
	checkedBodies.keys[checkedBodies.next] = key
	checkedBodies.next = (checkedBodies.next + 1) % len(checkedBodies.keys)
	checkedBodies.Unlock()
}
