package rules

import (
	"maps"
	"sync"
	"testing"
)

func TestRulesFeedTheDailyCountersOfTheirPackage(t *testing.T) {
	s := mustSet(t, request("mask", "sk-[0-9]{4}", "[x]"), Decl{ID: "stop", Phase: PhaseRequest, Match: "forbidden-[0-9]{3}", Refuse: "not here", OnError: OnErrorPass})
	var mu sync.Mutex
	got := map[string]int64{}
	s.Count = func(counter string, n int64) {
		mu.Lock()
		defer mu.Unlock()
		got[counter] += n
	}
	mustApply(t, s, `{"a":"sk-1234 and sk-5678"}`)
	mustApply(t, s, `{"a":"nothing to see"}`)
	if want := map[string]int64{"rule_matches": 2}; !maps.Equal(got, want) {
		t.Fatalf("after two keys were removed the counters got %v, want %v", got, want)
	}
	if _, e := applyBody(s, `{"a":"forbidden-123"}`); e == nil {
		t.Fatal("the refusing rule let the request on")
	}
	if got["rule_refusals"] != 1 {
		t.Fatalf("after one refusal the counters got %v, want rule_refusals 1", got)
	}
}
