package main

import (
	"encoding/json"
	"fmt"
	"github.com/stdotwork/pluxy/internal/jsonscan"
	"slices"
	"strings"

	"github.com/stdotwork/pluxy/sdk/format/anthropicmessages"
	"github.com/stdotwork/pluxy/sdk/llm"
)

const (
	cacheTTL5m = "5m"
	cacheTTL1h = "1h"
)

var (
	ephemeral     = json.RawMessage(`{"type":"ephemeral"}`)
	ephemeralHour = json.RawMessage(`{"type":"ephemeral","ttl":"1h"}`)
)

var uncacheable = map[string]bool{"thinking": true, "redacted_thinking": true}

func cacheMarker(ttl string) json.RawMessage {
	if ttl == cacheTTL1h {
		return ephemeralHour
	}
	return ephemeral
}

func addCacheBreakpointsTTL(body []byte, ttl string) ([]byte, error) {
	var m map[string]json.RawMessage
	if err := jsonscan.UnmarshalValid(body, &m); err != nil {
		return nil, err
	}
	if _, ok := m["cache_control"]; ok {
		return body, nil
	}
	var system, tools []map[string]json.RawMessage
	if jsonscan.UnmarshalValid(m["system"], &system) != nil {
		system = blocksFromText(m["system"])
	}
	_ = jsonscan.UnmarshalValid(m["tools"], &tools)
	var messages []map[string]json.RawMessage
	if err := jsonscan.UnmarshalValid(m["messages"], &messages); err != nil {
		return body, nil
	}
	contents := make([][]map[string]json.RawMessage, len(messages))
	for i, msg := range messages {
		var role string
		_ = jsonscan.UnmarshalValid(msg["role"], &role)
		if role == "user" || role == "assistant" {
			if jsonscan.UnmarshalValid(msg["content"], &contents[i]) != nil {
				contents[i] = blocksFromText(msg["content"])
			}
		}
	}
	marked := func(blocks []map[string]json.RawMessage) bool {
		for _, b := range blocks {
			if _, ok := b["cache_control"]; ok {
				return true
			}
		}
		return false
	}
	if marked(system) || marked(tools) || slices.ContainsFunc(contents, marked) {
		return body, nil
	}

	marker := cacheMarker(ttl)
	set := func(key string, v any) {
		b, _ := jsonscan.Marshal(v)
		m[key] = b
	}
	if len(system) > 0 {
		system[len(system)-1]["cache_control"] = marker
		set("system", system)
	} else if len(tools) > 0 {
		tools[len(tools)-1]["cache_control"] = marker
		set("tools", tools)
	}
	for i := len(messages) - 1; i >= 0; i-- {
		content := contents[i]
		j := len(content) - 1
		for ; j >= 0; j-- {
			var typ string
			_ = jsonscan.UnmarshalValid(content[j]["type"], &typ)
			if !uncacheable[typ] {
				break
			}
		}
		if j < 0 {
			continue
		}
		content[j]["cache_control"] = marker
		b, _ := jsonscan.Marshal(content)
		messages[i]["content"] = b
		set("messages", messages)
		break
	}
	return jsonscan.Marshal(m)
}

func blocksFromText(raw json.RawMessage) []map[string]json.RawMessage {
	var s string
	if jsonscan.UnmarshalValid(raw, &s) != nil || strings.TrimSpace(s) == "" {
		return nil
	}
	text, _ := jsonscan.Marshal(s)
	return []map[string]json.RawMessage{{"type": json.RawMessage(`"text"`), "text": text}}
}

const maxCacheBreakpoints = 4

type cacheSite struct {
	section, path string
	block         map[string]json.RawMessage
}

type cacheSites struct {
	m             map[string]json.RawMessage
	tools, system []map[string]json.RawMessage
	messages      []map[string]json.RawMessage
	contents      [][]map[string]json.RawMessage
	nested        [][][]map[string]json.RawMessage
	all           []cacheSite
}

func blocksIn(raw json.RawMessage) []map[string]json.RawMessage {
	var blocks []map[string]json.RawMessage
	if jsonscan.UnmarshalValid(raw, &blocks) != nil {
		return nil
	}
	return blocks
}

func hasCacheControl(block map[string]json.RawMessage) bool {
	cc, ok := block["cache_control"]
	return ok && string(cc) != "null"
}

func readCacheSites(body []byte) (*cacheSites, error) {
	c := &cacheSites{}
	if err := jsonscan.UnmarshalValid(body, &c.m); err != nil {
		return nil, err
	}
	add := func(section, path string, b map[string]json.RawMessage) {
		c.all = append(c.all, cacheSite{section, path, b})
	}
	c.tools = blocksIn(c.m["tools"])
	for i, b := range c.tools {
		add("tools", fmt.Sprintf("tools[%d]", i), b)
	}
	c.system = blocksIn(c.m["system"])
	for i, b := range c.system {
		add("system", fmt.Sprintf("system[%d]", i), b)
	}
	c.messages = blocksIn(c.m["messages"])
	c.contents = make([][]map[string]json.RawMessage, len(c.messages))
	c.nested = make([][][]map[string]json.RawMessage, len(c.messages))
	for i, msg := range c.messages {
		c.contents[i] = blocksIn(msg["content"])
		c.nested[i] = make([][]map[string]json.RawMessage, len(c.contents[i]))
		for j, b := range c.contents[i] {
			path := fmt.Sprintf("messages[%d].content[%d]", i, j)
			c.nested[i][j] = blocksIn(b["content"])
			for k, inner := range c.nested[i][j] {
				add("messages", fmt.Sprintf("%s.content[%d]", path, k), inner)
			}
			add("messages", path, b)
		}
	}
	return c, nil
}

func (c *cacheSites) marked() []cacheSite {
	var out []cacheSite
	for _, s := range c.all {
		if hasCacheControl(s.block) {
			out = append(out, s)
		}
	}
	return out
}

func (c *cacheSites) body() ([]byte, error) {
	for i, msg := range c.messages {
		if c.contents[i] == nil {
			continue
		}
		for j, b := range c.contents[i] {
			if c.nested[i][j] != nil {
				b["content"], _ = jsonscan.Marshal(c.nested[i][j])
			}
		}
		msg["content"], _ = jsonscan.Marshal(c.contents[i])
	}
	for key, blocks := range map[string][]map[string]json.RawMessage{"tools": c.tools, "system": c.system, "messages": c.messages} {
		if blocks != nil {
			c.m[key], _ = jsonscan.Marshal(blocks)
		}
	}
	return jsonscan.Marshal(c.m)
}

func mayRefitCache(body []byte, addWhenNone bool) bool {
	automatic, marked, ok := anthropicmessages.CacheBreakpoints(body)
	switch {
	case !ok:
		return true
	case automatic == nil && len(marked) == 0:
		return addWhenNone
	}
	limit := maxCacheBreakpoints
	if automatic != nil {
		limit--
	}
	if len(marked) > limit {
		return true
	}
	short := false
	for _, cc := range marked {
		switch {
		case !hourTTL(cc):
			short = true
		case short:
			return true
		}
	}
	return automatic != nil && short && hourTTL(automatic)
}

func unmarkOrder(marked []cacheSite) []cacheSite {
	lastOf := func(section string) int {
		last := -1
		for i, s := range marked {
			if s.section == section {
				last = i
			}
		}
		return last
	}
	lastSystem, lastTool := lastOf("system"), lastOf("tools")
	var order []cacheSite
	pick := func(keep func(i int, s cacheSite) bool) {
		for i, s := range marked {
			if keep(i, s) {
				order = append(order, s)
			}
		}
	}
	pick(func(i int, s cacheSite) bool { return s.section == "system" && i != lastSystem })
	pick(func(i int, s cacheSite) bool { return s.section == "tools" && i != lastTool })
	pick(func(i int, s cacheSite) bool { return s.section == "messages" })
	return order
}

func hourTTL(cc json.RawMessage) bool {
	var c struct {
		TTL string `json:"ttl"`
	}
	return jsonscan.UnmarshalValid(cc, &c) == nil && c.TTL == cacheTTL1h
}

func namesTTL(cc json.RawMessage) bool {
	var m map[string]json.RawMessage
	return len(cc) > 0 && (jsonscan.UnmarshalValid(cc, &m) != nil || m["ttl"] != nil)
}

func withHourTTL(cc json.RawMessage) json.RawMessage {
	var m map[string]json.RawMessage
	if jsonscan.UnmarshalValid(cc, &m) != nil || m == nil {
		return cc
	}
	m["ttl"] = json.RawMessage(`"1h"`)
	out, _ := jsonscan.Marshal(m)
	return out
}

func withoutTTL(cc json.RawMessage) json.RawMessage {
	var m map[string]json.RawMessage
	if jsonscan.UnmarshalValid(cc, &m) != nil {
		return cc
	}
	delete(m, "ttl")
	out, _ := jsonscan.Marshal(m)
	return out
}

func fitCacheBreakpoints(body []byte, ttl string, addWhenNone bool) ([]byte, []llm.Loss, error) {
	if !mayRefitCache(body, addWhenNone) {
		return body, nil, nil
	}
	return refitCacheBreakpoints(body, ttl, addWhenNone)
}

func refitCacheBreakpoints(body []byte, ttl string, addWhenNone bool) ([]byte, []llm.Loss, error) {
	c, err := readCacheSites(body)
	if err != nil {
		return nil, nil, err
	}
	marked := c.marked()
	automatic := hasCacheControl(c.m)
	if !automatic && len(marked) == 0 {
		if !addWhenNone {
			return body, nil, nil
		}
		out, err := addCacheBreakpointsTTL(body, ttl)
		return out, nil, err
	}
	limit := maxCacheBreakpoints
	if automatic {
		limit--
	}
	var losses []llm.Loss
	if excess := len(marked) - limit; excess > 0 {
		for _, s := range unmarkOrder(marked)[:excess] {
			delete(s.block, "cache_control")
			losses = append(losses, llm.Loss{Kind: llm.LossApproximated, Path: s.path + ".cache_control",
				Detail: "Anthropic takes at most 4 cache breakpoints, an automatic top-level one included; this one was left out"})
		}
	}
	const later = "Anthropic refuses a 1h cache breakpoint after a 5m one; sent with the 5m default"
	short := false
	for _, s := range c.marked() {
		switch {
		case !hourTTL(s.block["cache_control"]):
			short = true
		case short:
			s.block["cache_control"] = withoutTTL(s.block["cache_control"])
			losses = append(losses, llm.Loss{Kind: llm.LossApproximated, Path: s.path + ".cache_control.ttl", Detail: later})
		}
	}
	if automatic && short && hourTTL(c.m["cache_control"]) {
		c.m["cache_control"] = withoutTTL(c.m["cache_control"])
		losses = append(losses, llm.Loss{Kind: llm.LossApproximated, Path: "cache_control.ttl", Detail: later})
	}
	if len(losses) == 0 {
		return body, nil, nil
	}
	out, err := c.body()
	return out, losses, err
}

func applyClientCache(body []byte, req llm.Request, losses []llm.Loss, defaultTTL string) ([]byte, []llm.Loss, string, error) {
	if req.Native == nil || req.Native.Format != llm.FormatOpenAIResponses {
		return body, losses, defaultTTL, nil
	}
	losses, ttl := applyResponsesCache(req, losses, defaultTTL)
	return body, losses, ttl, nil
}

func applyResponsesCache(req llm.Request, losses []llm.Loss, defaultTTL string) ([]llm.Loss, string) {
	ttl := defaultTTL
	if req.Origin == nil || req.Origin.Format != llm.FormatOpenAIResponses {
		return losses, ttl
	}
	rawObj := jsonObject(req.Origin.Raw)
	if rawObj == nil {
		return losses, ttl
	}
	hasRetention := false
	if raw, ok := rawObj["prompt_cache_retention"]; ok {
		var ret string
		if jsonscan.UnmarshalValid(raw, &ret) == nil {
			switch strings.ToLower(strings.TrimSpace(ret)) {
			case "in_memory":
				ttl = cacheTTL5m
				hasRetention = true
				losses = dropLossAt(losses, "prompt_cache_retention")
			case "24h":
				ttl = cacheTTL1h
				hasRetention = true
				losses = dropLossAt(losses, "prompt_cache_retention")
				losses = llm.AddLoss(losses, llm.Loss{
					Kind:   llm.LossApproximated,
					Path:   "prompt_cache_retention",
					Detail: "Messages' longest cache TTL is 1h; sent with ttl 1h",
				})
			}
		}
	}
	if raw, ok := rawObj["prompt_cache_options"]; ok {
		if opts := jsonObject(raw); opts != nil {
			if ttlRaw, ok := opts["ttl"]; ok {
				var optTTL string
				if jsonscan.UnmarshalValid(ttlRaw, &optTTL) == nil {
					mapped := ""
					approx := false
					switch strings.ToLower(strings.TrimSpace(optTTL)) {
					case "in_memory", cacheTTL5m:
						mapped = cacheTTL5m
					case cacheTTL1h:
						mapped = cacheTTL1h
					case "24h":
						mapped = cacheTTL1h
						approx = true
					}
					if mapped != "" {
						losses = dropLossAt(losses, "prompt_cache_options")
						if hasRetention {
							if mapped != ttl {
								losses = llm.AddLoss(losses, llm.Loss{
									Kind:   llm.LossDropped,
									Path:   "prompt_cache_options.ttl",
									Detail: "prompt_cache_retention took precedence",
								})
							}
						} else {
							ttl = mapped
							if approx {
								losses = llm.AddLoss(losses, llm.Loss{
									Kind:   llm.LossApproximated,
									Path:   "prompt_cache_options.ttl",
									Detail: "Messages' longest cache TTL is 1h; sent with ttl 1h",
								})
							}
						}
						if len(opts) > 1 {
							keys := make([]string, 0, len(opts)-1)
							for k := range opts {
								if k != "ttl" {
									keys = append(keys, k)
								}
							}
							slices.Sort(keys)
							for _, k := range keys {
								losses = llm.AddLoss(losses, llm.Loss{
									Kind:   llm.LossDropped,
									Path:   "prompt_cache_options." + k,
									Detail: "no place for it in anthropic.messages",
								})
							}
						}
					}
				}
			}
		}
	}
	return losses, ttl
}

func jsonObject(raw json.RawMessage) map[string]json.RawMessage {
	if len(raw) == 0 {
		return nil
	}
	var m map[string]json.RawMessage
	if jsonscan.UnmarshalValid(raw, &m) != nil {
		return nil
	}
	return m
}

func dropLossAt(losses []llm.Loss, path string) []llm.Loss {
	return slices.DeleteFunc(losses, func(l llm.Loss) bool {
		return l.Kind == llm.LossDropped && l.Path == path
	})
}
