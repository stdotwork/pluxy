package main

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"github.com/stdotwork/pluxy/internal/jsonscan"
	"strconv"
	"strings"
)

func fixBody(body []byte) ([]byte, error) {
	var m map[string]json.RawMessage
	if err := jsonscan.UnmarshalValid(body, &m); err != nil {
		return nil, err
	}
	tools, toolsChanged := dropEmptyDomains(m["tools"])
	messages, messagesChanged := repairToolIDs(m["messages"])
	if !toolsChanged && !messagesChanged {
		return body, nil
	}
	if toolsChanged {
		m["tools"] = tools
	}
	if messagesChanged {
		m["messages"] = messages
	}
	return jsonscan.Marshal(m)
}

func dropEmptyDomains(raw json.RawMessage) (json.RawMessage, bool) {
	var tools []map[string]json.RawMessage
	if jsonscan.UnmarshalValid(raw, &tools) != nil {
		return raw, false
	}
	changed := false
	for _, t := range tools {
		var typ string
		if jsonscan.UnmarshalValid(t["type"], &typ) != nil || !strings.HasPrefix(typ, "web_search_") {
			continue
		}
		for _, field := range []string{"allowed_domains", "blocked_domains"} {
			var list []json.RawMessage
			if v, ok := t[field]; ok && jsonscan.UnmarshalValid(v, &list) == nil && list != nil && len(list) == 0 {
				delete(t, field)
				changed = true
			}
		}
	}
	if !changed {
		return raw, false
	}
	b, err := jsonscan.Marshal(tools)
	if err != nil {
		return raw, false
	}
	return b, true
}

const toolIDPrefix = "cpa_tid_v1_"

const maxToolID = 64

func portableID[T string | []byte](id T) bool {
	if len(id) == 0 || len(id) > maxToolID {
		return false
	}
	for i := 0; i < len(id); i++ {
		c := id[i]
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_' || c == '-') {
			return false
		}
	}
	return true
}

var (
	contentKey = []string{"content"}
	toolIDKeys = []string{"type", "id", "tool_use_id"}
)

func toolIDsPortable(messages json.RawMessage) bool {
	portable := true
	var msg [1][]byte
	var block [3][]byte
	jsonscan.EachElement(messages, func(m []byte) bool {
		if !jsonscan.Fields(m, contentKey, msg[:]) {
			portable = false
			return false
		}
		jsonscan.EachElement(msg[0], func(b []byte) bool {
			if !jsonscan.Fields(b, toolIDKeys, block[:]) {
				portable = false
				return false
			}
			var id []byte
			switch typ, _ := jsonscan.PlainString(block[0]); {
			case jsonscan.IsString(block[0]) && typ == nil:
				portable = false
			case string(typ) == "tool_use":
				id = block[1]
			case string(typ) == "tool_result":
				id = block[2]
			}
			if !portable || !jsonscan.IsString(id) {
				return portable
			}
			text, plain := jsonscan.PlainString(id)
			portable = plain && (len(text) == 0 || portableID(text))
			return portable
		})
		return portable
	})
	return portable
}

func repairToolIDs(raw json.RawMessage) (json.RawMessage, bool) {
	if toolIDsPortable(raw) {
		return raw, false
	}
	return reassignToolIDs(raw)
}

func reassignToolIDs(raw json.RawMessage) (json.RawMessage, bool) {
	var messages []map[string]json.RawMessage
	if jsonscan.UnmarshalValid(raw, &messages) != nil {
		return raw, false
	}
	type target struct {
		msg   int
		block map[string]json.RawMessage
		field string
		id    string
	}
	var targets []target
	contents := make([][]map[string]json.RawMessage, len(messages))
	used := map[string]bool{}
	for i, msg := range messages {
		if jsonscan.UnmarshalValid(msg["content"], &contents[i]) != nil {
			continue
		}
		for _, b := range contents[i] {
			var typ string
			_ = jsonscan.UnmarshalValid(b["type"], &typ)
			field := map[string]string{"tool_use": "id", "tool_result": "tool_use_id"}[typ]
			var id string
			if field == "" || jsonscan.UnmarshalValid(b[field], &id) != nil || id == "" {
				continue
			}
			if portableID(id) {
				used[id] = true
			} else {
				targets = append(targets, target{i, b, field, id})
			}
		}
	}
	if len(targets) == 0 {
		return raw, false
	}
	mapped := map[string]string{}
	dirty := map[int]bool{}
	for _, t := range targets {
		id, ok := mapped[t.id]
		if !ok {
			id = encodeToolID(t.id, used)
			mapped[t.id] = id
			used[id] = true
		}
		t.block[t.field], _ = jsonscan.Marshal(id)
		dirty[t.msg] = true
	}
	for i := range dirty {
		messages[i]["content"], _ = jsonscan.Marshal(contents[i])
	}
	b, err := jsonscan.Marshal(messages)
	if err != nil {
		return raw, false
	}
	return b, true
}

func encodeToolID(id string, used map[string]bool) string {
	enc := toolIDPrefix + base64.RawURLEncoding.EncodeToString([]byte(id))
	for used[enc] {
		enc = "_" + enc
		if len(enc) > maxToolID {
			break
		}
	}
	if len(enc) <= maxToolID && !used[enc] {
		return enc
	}
	for attempt := 0; ; attempt++ {
		seed := id
		if attempt > 0 {
			seed += "\x00" + strconv.Itoa(attempt)
		}
		sum := sha256.Sum256([]byte(seed))
		candidate := toolIDPrefix + hex.EncodeToString(sum[:])[:maxToolID-len(toolIDPrefix)]
		if !used[candidate] {
			return candidate
		}
	}
}
