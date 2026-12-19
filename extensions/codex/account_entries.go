package main

import (
	"encoding/json"
	"strings"
	"sync"
)

type accountEntry struct {
	slug string
	raw  json.RawMessage
}

var shapedFields = map[string]func(json.RawMessage) bool{
	"supported_reasoning_levels": func(v json.RawMessage) bool {
		var levels []struct {
			Effort string `json:"effort"`
		}
		return json.Unmarshal(v, &levels) == nil
	},
	"service_tiers": func(v json.RawMessage) bool {
		var tiers []struct {
			ID string `json:"id"`
		}
		return json.Unmarshal(v, &tiers) == nil
	},
	"support_verbosity": func(v json.RawMessage) bool {
		var on bool
		return json.Unmarshal(v, &on) == nil
	},
}

var accountShapes = struct {
	sync.RWMutex
	byAccount map[string]map[string]map[string]json.RawMessage
}{byAccount: map[string]map[string]map[string]json.RawMessage{}}

func modelKey(model string) string {
	return strings.ToLower(strings.TrimSpace(model))
}

func rememberShapes(accountID string, entries []accountEntry) {
	shapes := make(map[string]map[string]json.RawMessage, len(entries))
	for _, e := range entries {
		key := modelKey(e.slug)
		if _, dup := shapes[key]; dup {
			continue
		}
		var fields map[string]json.RawMessage
		if json.Unmarshal(e.raw, &fields) != nil {
			continue
		}
		kept := make(map[string]json.RawMessage, len(shapedFields))
		for name, valid := range shapedFields {
			if v, ok := fields[name]; ok && valid(v) && string(v) != "null" {
				kept[name] = v
			}
		}
		shapes[key] = kept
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
