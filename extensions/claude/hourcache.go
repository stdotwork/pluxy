package main

import (
	"net/http"
	"slices"
	"sync"

	"github.com/stdotwork/pluxy/sdk/format/anthropicmessages"
)

func hourBreakpoints(body []byte) ([]byte, error) {
	automatic, marked, ok := anthropicmessages.CacheBreakpoints(body)
	if !ok || automatic == nil && len(marked) == 0 || namesTTL(automatic) || slices.ContainsFunc(marked, namesTTL) {
		return body, nil
	}
	c, err := readCacheSites(body)
	if err != nil {
		return nil, err
	}
	for _, s := range c.marked() {
		s.block["cache_control"] = withHourTTL(s.block["cache_control"])
	}
	if automatic != nil {
		c.m["cache_control"] = withHourTTL(c.m["cache_control"])
	}
	return c.body()
}

type accountSet struct {
	mu  sync.Mutex
	ids map[string]bool
}

var onExtraUsage = accountSet{ids: map[string]bool{}}

func (a *accountSet) note(id string, h http.Header) {
	overage := limitStatus(h, hOverageInUse)
	if overage != "true" && overage != "false" && limitStatus(h, hUnifiedStatus) == "" {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if overage == "true" {
		a.ids[id] = true
	} else {
		delete(a.ids, id)
	}
}

func (a *accountSet) is(id string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.ids[id]
}
