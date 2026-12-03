package main

import (
	"container/list"
	"encoding/json"
	"strings"
	"sync"
	"time"

	"github.com/stdotwork/pluxy/next/format/geminigenerate"
	"github.com/stdotwork/pluxy/next/llm"
)

const (
	signatureTTL        = time.Hour
	maxSignatures       = 10240
	maxSignatureBytes   = 64 << 20
	maxSignatureLen     = 1 << 20
	maxSignatureKeyPart = 512
)

var signatures = newSignatureCache()

type signatureCache struct {
	mu      sync.Mutex
	entries map[string]*list.Element
	order   *list.List
	bytes   int
	now     func() time.Time
}

type signatureEntry struct {
	key, sig string
	at       time.Time
}

func newSignatureCache() *signatureCache {
	return &signatureCache{entries: map[string]*list.Element{}, order: list.New(), now: time.Now}
}

func signatureFamily(model string) string {
	m := strings.ToLower(model)
	for _, f := range []string{"claude", "gemini", "gpt"} {
		if strings.Contains(m, f) {
			return f
		}
	}
	return m
}

func signatureKey(caller, account, model, conversation, callID string) string {
	if caller == "" || callID == "" || len(callID) > maxSignatureKeyPart || len(caller) > maxSignatureKeyPart {
		return ""
	}
	return strings.Join([]string{caller, account, signatureFamily(model), conversation, callID}, "\x00")
}

func (c *signatureCache) put(key, sig string) {
	if key == "" || sig == "" || sig == geminigenerate.SkipSignature || len(sig) > maxSignatureLen {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if el, ok := c.entries[key]; ok {
		c.remove(el)
	}
	now := c.now()
	c.entries[key] = c.order.PushFront(&signatureEntry{key: key, sig: sig, at: now})
	c.bytes += len(key) + len(sig)
	for el := c.order.Back(); el != nil; el = c.order.Back() {
		e := el.Value.(*signatureEntry)
		if c.order.Len() <= maxSignatures && c.bytes <= maxSignatureBytes && now.Sub(e.at) < signatureTTL {
			break
		}
		c.remove(el)
	}
}

func (c *signatureCache) get(key string) (string, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	el, ok := c.entries[key]
	if !ok {
		return "", false
	}
	e := el.Value.(*signatureEntry)
	if c.now().Sub(e.at) >= signatureTTL {
		c.remove(el)
		return "", false
	}
	c.order.MoveToFront(el)
	return e.sig, true
}

func (c *signatureCache) drop(keys []string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, k := range keys {
		if el, ok := c.entries[k]; ok {
			c.remove(el)
		}
	}
}

func (c *signatureCache) remove(el *list.Element) {
	e := c.order.Remove(el).(*signatureEntry)
	delete(c.entries, e.key)
	c.bytes -= len(e.key) + len(e.sig)
}

type signatureScope struct {
	caller, account, model, conversation string
}

func (s signatureScope) key(callID string) string {
	return signatureKey(s.caller, s.account, s.model, s.conversation, callID)
}

func replaySignatures(inner map[string]json.RawMessage, scope signatureScope) []string {
	var turns []map[string]json.RawMessage
	if json.Unmarshal(inner["contents"], &turns) != nil {
		return nil
	}
	var used []string
	for _, t := range turns {
		if role, _ := stringOf(t["role"]); role != "model" {
			continue
		}
		var parts []map[string]json.RawMessage
		if json.Unmarshal(t["parts"], &parts) != nil {
			continue
		}
		changed := false
		for _, p := range parts {
			fc, ok := object(p["functionCall"])
			if !ok {
				continue
			}
			if sig, _ := stringOf(p["thoughtSignature"]); sig != "" && sig != geminigenerate.SkipSignature {
				continue
			}
			id, _ := stringOf(fc["id"])
			key := scope.key(id)
			sig, found := signatures.get(key)
			if key == "" || !found {
				continue
			}
			p["thoughtSignature"], _ = json.Marshal(sig)
			used = append(used, key)
			changed = true
		}
		if changed {
			t["parts"], _ = json.Marshal(parts)
		}
	}
	if len(used) > 0 {
		inner["contents"], _ = json.Marshal(turns)
	}
	return used
}

type signatureRecorder struct {
	out     interface{ Send(llm.Event) error }
	scope   signatureScope
	pending string
}

func (r *signatureRecorder) Send(ev llm.Event) error {
	switch {
	case ev.Type == llm.EventItemEnd && ev.Opaque != nil && ev.Opaque.Format == llm.FormatGeminiGenerate:
		r.pending = ev.Opaque.Data
	case ev.Type == llm.EventItemStart && ev.Item != nil && ev.Item.Kind == llm.ItemToolCall:
		signatures.put(r.scope.key(ev.Item.CallID), r.pending)
		r.pending = ""
	default:
		r.pending = ""
	}
	return r.out.Send(ev)
}

func refusedSignature(e *llm.Error) bool {
	return e != nil && e.Status == 400 && strings.Contains(strings.ToLower(e.Message), "signature")
}
