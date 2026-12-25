package route

import (
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/sdk/llm"
)

func TestARetryDuringAShortRestReachesTheProvider(t *testing.T) {
	broken := func() script {
		return fail(llm.Error{Code: llm.CodeUpstream, Status: http.StatusInternalServerError, Retryable: true, Scope: llm.ScopeEndpoint, Message: "boom"})
	}
	limited := func() script {
		return fail(llm.Error{Code: llm.CodeRateLimit, Status: http.StatusTooManyRequests, Retryable: true, Scope: llm.ScopeCredential, RetryAfterMS: 1000, Message: "slow down"})
	}
	for _, c := range []struct {
		name  string
		cfg   Config
		first script
		ids   []string
		want  []string
		waits bool
	}{
		{name: "after a server error", cfg: Config{FaultWait: 3 * time.Second}, first: broken(), ids: []string{"a"}, want: []string{"a", "a"}, waits: true},
		{name: "with another account free", cfg: Config{FaultWait: 3 * time.Second, Strategy: StrategyFillFirst}, first: broken(), ids: []string{"a", "b"}, want: []string{"a", "b", "b"}},
		{name: "after a rate limit", cfg: Config{FaultWait: 3 * time.Second}, first: limited(), ids: []string{"a"}, want: []string{"a"}},
		{name: "a rest longer than the wait", cfg: Config{FaultWait: 3 * time.Second, TransientErrorCooldownMS: 10_000}, first: broken(), ids: []string{"a"}, want: []string{"a"}},
		{name: "max_wait_ms set shorter", cfg: Config{FaultWait: 3 * time.Second, MaxWaitMS: 1}, first: broken(), ids: []string{"a"}, want: []string{"a"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			h := newHarness(t, c.cfg, accts(c.ids...)...)
			h.on("a", c.first, ok())
			h.run(h.req("m"))
			if len(h.slept) != 0 {
				t.Errorf("the request that failed waited %v", h.slept)
			}
			h.run(h.req("m"))
			if (len(h.slept) > 0) != c.waits || !slices.Equal(h.attempts, c.want) {
				t.Errorf("waited %v with attempts %v, want a wait: %v and attempts %v", h.slept, h.attempts, c.waits, c.want)
			}
		})
	}
}
