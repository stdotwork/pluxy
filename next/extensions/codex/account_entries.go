package main

import (
	"encoding/json"
	"strings"
	"sync"
)

var shapedKeys = []string{"supported_reasoning_levels", "service_tiers", "support_verbosity"}

var accountShapes = struct {
	sync.RWMutex
	byAccount map[string]map[string]map[string]json.RawMessage
}{byAccount: map[string]map[string]map[string]json.RawMessage{}}

func modelKey(model string) string {
	return strings.ToLower(strings.TrimSpace(model))
}

func rememberShapes(accountID string, entries map[string]json.RawMessage) {
	shapes := make(map[string]map[string]json.RawMessage, len(entries))
	for slug, entry := range entries {
		var fields map[string]json.RawMessage
		if json.Unmarshal(entry, &fields) != nil {
			continue
		}
		kept := make(map[string]json.RawMessage, len(shapedKeys))
		for _, k := range shapedKeys {
			if v, ok := fields[k]; ok && string(v) != "null" {
				kept[k] = v
			}
		}
		shapes[modelKey(slug)] = kept
	}
	accountShapes.Lock()
	accountShapes.byAccount[accountID] = shapes
	accountShapes.Unlock()
}

func shapeField(accountID, model, key string) (json.RawMessage, bool) {
	accountShapes.RLock()
	v, ok := accountShapes.byAccount[accountID][modelKey(model)][key]
	accountShapes.RUnlock()
	if ok {
		return v, true
	}
	templates := clientTemplates()
	t, found := templates[model]
	if !found {
		t, found = templates[modelKey(model)]
	}
	if !found {
		return nil, false
	}
	v, ok = t[key]
	return v, ok
}
