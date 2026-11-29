package host

import (
	"sync"
	"time"
)

const (
	extDirPrefix = "pluxy-ext-"
	extSocket    = "ext.sock"
	staleDirAge  = time.Hour
)

var swept sync.Map

func sweepOnce(tmp string) {
	if _, done := swept.LoadOrStore(tmp, true); !done {
		sweepStale(tmp, time.Now())
	}
}
