package jsonscan

import (
	"bytes"
	"hash/maphash"
	"sync"
)

const (
	checkedMin    = 32 << 10
	checkedMax    = 4 << 20
	checkedBudget = 16 << 20
)

type checkedBody struct {
	sum  uint64
	body []byte
}

var checkedBodies struct {
	sync.Mutex
	kept []checkedBody
	size int
}

var checkedSeed = maphash.MakeSeed()

func checked(data []byte) (bool, uint64) {
	if len(data) < checkedMin || len(data) > checkedMax {
		return false, 0
	}
	sum := maphash.Bytes(checkedSeed, data)
	var same [][]byte
	checkedBodies.Lock()
	for _, k := range checkedBodies.kept {
		if k.sum == sum && len(k.body) == len(data) {
			same = append(same, k.body)
		}
	}
	checkedBodies.Unlock()
	for _, body := range same {
		if bytes.Equal(body, data) {
			return true, sum
		}
	}
	return false, sum
}

func rememberChecked(data []byte, sum uint64) {
	if len(data) < checkedMin || len(data) > checkedMax {
		return
	}
	kept := checkedBody{sum: sum, body: bytes.Clone(data)}
	checkedBodies.Lock()
	defer checkedBodies.Unlock()
	checkedBodies.kept = append(checkedBodies.kept, kept)
	checkedBodies.size += len(kept.body)
	for checkedBodies.size > checkedBudget {
		checkedBodies.size -= len(checkedBodies.kept[0].body)
		checkedBodies.kept[0] = checkedBody{}
		checkedBodies.kept = checkedBodies.kept[1:]
	}
}
