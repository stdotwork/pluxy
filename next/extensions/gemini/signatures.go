package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"strings"

	"github.com/stdotwork/pluxy/next/format/geminigenerate"
)

type signatureHost int

const (
	hostGeminiAPI signatureHost = iota + 1
	hostVertex
)

const minTinkSignature = 1 + 4 + 16

func signatureHostOf(s settings) signatureHost {
	if s.Vertex != nil {
		return hostVertex
	}
	return hostGeminiAPI
}

func mintedBy(sig string) signatureHost {
	b, err := base64.StdEncoding.DecodeString(sig)
	if err != nil {
		if b, err = base64.RawStdEncoding.DecodeString(strings.TrimRight(sig, "=")); err != nil {
			return 0
		}
	}
	switch {
	case len(b) >= minTinkSignature && b[0] == 0x01:
		return hostVertex
	case len(b) > 0 && (b[0] == 0x0a || b[0] == 0x12):
		return hostGeminiAPI
	}
	return 0
}

var (
	signatureKeys = []string{"thoughtSignature", "thought_signature"}
	callKeys      = []string{"functionCall", "function_call"}
	serverKeys    = []string{"toolCall", "tool_call", "toolResponse", "tool_response"}
)

func hasAny(p map[string]json.RawMessage, keys []string) bool {
	for _, k := range keys {
		if v, ok := p[k]; ok && string(bytes.TrimSpace(v)) != "null" {
			return true
		}
	}
	return false
}

func partSignature(p map[string]json.RawMessage) string {
	for _, k := range signatureKeys {
		var s string
		if json.Unmarshal(p[k], &s) == nil && strings.TrimSpace(s) != "" {
			return s
		}
	}
	return ""
}

func fixSignatures(body []byte, host signatureHost) []byte {
	var m map[string]json.RawMessage
	if json.Unmarshal(body, &m) != nil {
		return body
	}
	var contents []json.RawMessage
	if json.Unmarshal(m["contents"], &contents) != nil {
		return body
	}
	changed := false
	kept := make([]json.RawMessage, 0, len(contents))
	for _, c := range contents {
		fixed, ok, edited := fixContentSignatures(c, host)
		changed = changed || edited
		if ok {
			kept = append(kept, fixed)
		}
	}
	if !changed {
		return body
	}
	return setContents(body, m, kept)
}

func fixContentSignatures(raw json.RawMessage, host signatureHost) (json.RawMessage, bool, bool) {
	if !isModel(turnRole(raw)) {
		return raw, true, false
	}
	var content map[string]json.RawMessage
	var parts []json.RawMessage
	if json.Unmarshal(raw, &content) != nil || json.Unmarshal(content["parts"], &parts) != nil {
		return raw, true, false
	}
	edited := false
	kept := make([]json.RawMessage, 0, len(parts))
	for _, part := range parts {
		fixed, ok, changed := fixPartSignature(part, host)
		edited = edited || changed
		if ok {
			kept = append(kept, fixed)
		}
	}
	if !edited {
		return raw, true, false
	}
	if len(kept) == 0 {
		return nil, false, true
	}
	content["parts"], _ = marshalRaw(kept)
	out, err := marshalRaw(content)
	if err != nil {
		return raw, true, false
	}
	return out, true, true
}

func fixPartSignature(raw json.RawMessage, host signatureHost) (json.RawMessage, bool, bool) {
	var p map[string]json.RawMessage
	if json.Unmarshal(raw, &p) != nil || hasAny(p, serverKeys) {
		return raw, true, false
	}
	sig := partSignature(p)
	if sig == "" {
		return raw, true, false
	}
	if minted := mintedBy(sig); minted == 0 || minted == host {
		return raw, true, false
	}
	for _, k := range signatureKeys {
		delete(p, k)
	}
	if hasAny(p, callKeys) {
		p["thoughtSignature"], _ = json.Marshal(geminigenerate.SkipSignature)
	} else if emptyPart(p) {
		return nil, false, true
	}
	out, err := marshalRaw(p)
	if err != nil {
		return raw, true, false
	}
	return out, true, true
}

func emptyPart(p map[string]json.RawMessage) bool {
	for k, v := range p {
		switch {
		case k == "thought":
		case k == "text" && string(bytes.TrimSpace(v)) == `""`:
		default:
			return false
		}
	}
	return true
}

func fixSystemInstruction(body []byte) []byte {
	var m map[string]json.RawMessage
	if json.Unmarshal(body, &m) != nil {
		return body
	}
	changed := false
	for _, key := range []string{"systemInstruction", "system_instruction"} {
		var content map[string]json.RawMessage
		var parts []json.RawMessage
		if json.Unmarshal(m[key], &content) != nil || json.Unmarshal(content["parts"], &parts) != nil {
			continue
		}
		kept := make([]json.RawMessage, 0, len(parts))
		for _, part := range parts {
			var fields map[string]json.RawMessage
			if json.Unmarshal(part, &fields) == nil && fields != nil && len(fields) == 0 {
				continue
			}
			kept = append(kept, part)
		}
		if len(kept) == len(parts) {
			continue
		}
		changed = true
		if len(kept) == 0 {
			delete(m, key)
			continue
		}
		content["parts"], _ = marshalRaw(kept)
		m[key], _ = marshalRaw(content)
	}
	if !changed {
		return body
	}
	out, err := marshalRaw(m)
	if err != nil {
		return body
	}
	return out
}
