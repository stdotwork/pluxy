package hooks

import (
	"context"
	"maps"
	"sync"
	"testing"
)

func TestHooksFeedTheDailyCountersOfTheirPackage(t *testing.T) {
	fc := &fakeCaller{}
	p, _ := newPackage(t, fc, requestGate(OnErrorPass))
	var mu sync.Mutex
	got := map[string]int64{}
	p.Count = func(counter string, n int64) {
		mu.Lock()
		defer mu.Unlock()
		got[counter] += n
	}
	runRequest(t, context.Background(), p, simpleRequest())
	fc.answer(refusal(403, "", "not today"), nil)
	runRequest(t, context.Background(), p, simpleRequest())
	fc.fail(Overloaded)
	runRequest(t, context.Background(), p, simpleRequest())
	fc.fail(TimedOut)
	runRequest(t, context.Background(), p, simpleRequest())
	fc.fail(Failed)
	runRequest(t, context.Background(), p, simpleRequest())
	mu.Lock()
	defer mu.Unlock()
	if want := map[string]int64{"hook_refusals": 1, "hook_overloads": 1, "hook_timeouts": 1}; !maps.Equal(got, want) {
		t.Errorf("counters got %v, want %v", got, want)
	}
}
