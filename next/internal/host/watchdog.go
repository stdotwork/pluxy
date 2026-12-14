package host

import (
	"fmt"
	"net/http"
	"time"

	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
)

const (
	AliveMinor          = 23
	AliveOnHeadersMinor = 38
)

var (
	watchdogGrace   = time.Minute / time.Duration(protocol.TimeScale())
	firstFrameGrace = 5 * time.Second
)

func firstFrameLimit(t *protocol.Timeouts) time.Duration {
	if t == nil || t.HeaderMS == nil || *t.HeaderMS <= 0 {
		return 0
	}
	return time.Duration(*t.HeaderMS)*time.Millisecond + firstFrameGrace
}

var watchdogCeiling = time.Hour

func watchdog(t *protocol.Timeouts, stream bool) time.Duration {
	if t == nil {
		t = &protocol.Timeouts{}
	}
	limits := []*int64{t.HeaderMS, t.IdleMS}
	if !stream {
		limits = append(limits, t.TotalMS)
	}
	var longest time.Duration
	for _, ms := range limits {
		limit := watchdogCeiling
		if ms != nil && *ms > 0 {
			limit = time.Duration(*ms) * time.Millisecond
		}
		longest = max(longest, limit)
	}
	return longest + watchdogGrace
}

func (e *Extension) timedOut(account string, limit time.Duration, started bool) *llm.Error {
	e.out.core(fmt.Sprintf("extension_timeout: the extension sent nothing for %s on account %q; the attempt is ended", limit, account))
	return &llm.Error{Code: llm.CodeExtensionTimeout, Status: http.StatusGatewayTimeout, Scope: llm.ScopeEndpoint, Retryable: !started,
		Message: fmt.Sprintf("extension %s sent nothing for %s", e.manifest.ID, limit)}
}
