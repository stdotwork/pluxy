package main

import (
	"container/list"
	"crypto/sha256"
	"encoding/json"
	"fmt"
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
	maxSignatureOwners  = 16384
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

type signatureOwner struct {
	account, family string
}

type signatureOwnerRing struct {
	mu    sync.Mutex
	owner map[[sha256.Size]byte]signatureOwner
	ring  [][sha256.Size]byte
	next  int
}

var signatureOwners = newSignatureOwners()

func newSignatureOwners() *signatureOwnerRing {
	return &signatureOwnerRing{owner: map[[sha256.Size]byte]signatureOwner{}, ring: make([][sha256.Size]byte, maxSignatureOwners)}
}

func (r *signatureOwnerRing) remember(sig string, o signatureOwner) {
	if sig == "" || sig == geminigenerate.SkipSignature || o.account == "" {
		return
	}
	key := sha256.Sum256([]byte(sig))
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, kept := r.owner[key]; kept {
		return
	}
	delete(r.owner, r.ring[r.next])
	r.ring[r.next] = key
	r.next = (r.next + 1) % len(r.ring)
	r.owner[key] = o
}

func (r *signatureOwnerRing) ownerOf(sig string) (signatureOwner, bool) {
	key := sha256.Sum256([]byte(sig))
	r.mu.Lock()
	defer r.mu.Unlock()
	o, ok := r.owner[key]
	return o, ok
}

func (s signatureScope) owner() signatureOwner {
	return signatureOwner{account: s.account, family: signatureFamily(s.model)}
}

const (
	foreignSignatureDetail = "a thought signature from another Antigravity account or model family, or not Google's, which Cloud Code refuses"
	refusedSignatureDetail = "thought signatures dropped after Cloud Code refused one, and the turn sent again"
)

func (s signatureScope) foreign(sig string) bool {
	if sig == geminigenerate.SkipSignature {
		return false
	}
	if o, recorded := signatureOwners.ownerOf(sig); recorded {
		return o != s.owner()
	}
	return !geminigenerate.IsThoughtSignature(sig)
}

func everySignature(sig string) bool {
	return sig != geminigenerate.SkipSignature
}

func scrubSignatures(inner map[string]json.RawMessage, scrub func(string) bool, detail string) []llm.Loss {
	var turns []map[string]json.RawMessage
	if json.Unmarshal(inner["contents"], &turns) != nil {
		return nil
	}
	var losses []llm.Loss
	changed := false
	kept := make([]map[string]json.RawMessage, 0, len(turns))
	for i, t := range turns {
		var parts []map[string]json.RawMessage
		if role, _ := stringOf(t["role"]); role != "model" || json.Unmarshal(t["parts"], &parts) != nil {
			kept = append(kept, t)
			continue
		}
		signed := make([]map[string]json.RawMessage, 0, len(parts))
		for j, p := range parts {
			raw, has := p["thoughtSignature"]
			sig, _ := stringOf(raw)
			if !has || sig != "" && !scrub(sig) {
				signed = append(signed, p)
				continue
			}
			changed = true
			path := fmt.Sprintf("contents[%d].parts[%d]", i, j)
			_, call := p["functionCall"]
			if call {
				p["thoughtSignature"], _ = json.Marshal(geminigenerate.SkipSignature)
			} else {
				delete(p, "thoughtSignature")
			}
			if call || !blankPart(p) && (sig == "" || !signatureOnly(p)) {
				signed = append(signed, p)
				path += ".thoughtSignature"
			}
			if sig != "" {
				losses = append(losses, llm.Loss{Kind: llm.LossDropped, Path: path, Detail: detail})
			}
		}
		if len(signed) == 0 {
			continue
		}
		t["parts"], _ = json.Marshal(signed)
		kept = append(kept, t)
	}
	if changed {
		inner["contents"], _ = json.Marshal(kept)
	}
	return losses
}

func signatureOnly(p map[string]json.RawMessage) bool {
	return string(p["thought"]) == "true" || blankPart(p)
}

func blankPart(p map[string]json.RawMessage) bool {
	for k, v := range p {
		if k == "thought" {
			continue
		}
		if k != "text" {
			return false
		}
		if text, _ := stringOf(v); text != "" {
			return false
		}
	}
	return true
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
		signatureOwners.remember(ev.Opaque.Data, r.scope.owner())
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
