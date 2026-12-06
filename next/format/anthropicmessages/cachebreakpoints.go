package anthropicmessages

import (
	"encoding/json"

	"github.com/stdotwork/pluxy/next/internal/jsonscan"
)

type blockLevel int

const (
	leafBlocks blockLevel = iota
	contentBlocks
	messageList
)

// CacheBreakpoints reads, without decoding the body, the top-level cache_control and the
// cache_control of each block that sets one, in the order Anthropic counts cache breakpoints:
// tools, system, then each message's content blocks, a block's nested content before the
// block. A list holding anything but objects and nulls holds no blocks, and a later key
// overrides an earlier one. ok is false when the body is not a JSON object, writes a key with
// escapes, or gives a block or message more than one content.
func CacheBreakpoints(body []byte) (automatic json.RawMessage, marked []json.RawMessage, ok bool) {
	var space [16]jsonscan.Member
	members, ok := topMembers(body, space[:0])
	if !ok {
		return nil, nil, false
	}
	var tools, system, messages []byte
	for _, m := range members {
		switch {
		case isKey(m.Key, "cache_control"):
			automatic = m.Value
		case isKey(m.Key, "tools"):
			tools = m.Value
		case isKey(m.Key, "system"):
			system = m.Value
		case isKey(m.Key, "messages"):
			messages = m.Value
		}
	}
	for _, l := range []struct {
		raw   []byte
		level blockLevel
	}{{tools, leafBlocks}, {system, leafBlocks}, {messages, messageList}} {
		if marked, ok = readBreakpoints(&cursor{data: l.raw}, l.level, marked); !ok {
			return nil, nil, false
		}
	}
	if string(automatic) == "null" {
		automatic = nil
	}
	return automatic, marked, true
}

func readBreakpoints(c *cursor, level blockLevel, marked []json.RawMessage) ([]json.RawMessage, bool) {
	if !c.open('[') {
		c.value()
		return marked, true
	}
	listed := len(marked)
	for c.next(']') {
		if !c.open('{') {
			if string(c.value()) != "null" {
				for c.next(']') {
					c.value()
				}
				return marked[:listed], true
			}
			continue
		}
		var cacheControl []byte
		seenContent := false
		for c.next('}') {
			k := c.key()
			switch {
			case escapedKey(k):
				return nil, false
			case isKey(k, "cache_control"):
				cacheControl = c.value()
			case isKey(k, "content") && level != leafBlocks:
				if seenContent {
					return nil, false
				}
				seenContent = true
				var ok bool
				if marked, ok = readBreakpoints(c, level-1, marked); !ok {
					return nil, false
				}
			default:
				c.value()
			}
		}
		if level != messageList && cacheControl != nil && string(cacheControl) != "null" {
			marked = append(marked, cacheControl)
		}
	}
	return marked, true
}
