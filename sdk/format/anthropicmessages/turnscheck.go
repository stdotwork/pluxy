package anthropicmessages

import (
	"bytes"

	"github.com/stdotwork/pluxy/internal/jsonscan"
	"github.com/stdotwork/pluxy/sdk/format/internal/models"
)

var (
	turnKeys      = []string{"role", "content"}
	turnBlockKeys = []string{"type", "id", "tool_use_id", "text", "citations"}
)

const maxTrackedCalls = 64

type turnCheck struct {
	clean    bool
	last     string
	calls    [maxTrackedCalls][]byte
	answered [maxTrackedCalls]bool
	n        int
	other    bool
	fields   [2][]byte
	block    [5][]byte
}

func turnsNeedNoRepair(messages []byte, model string) bool {
	c := turnCheck{clean: true}
	jsonscan.EachElement(messages, func(m []byte) bool {
		c.message(m)
		return c.clean
	})
	if !c.clean {
		return false
	}
	if c.last == "user" {
		c.endRun()
	}
	return c.clean && !(c.last == "assistant" && models.Claude(model).RefusesPrefill)
}

func (c *turnCheck) message(m []byte) {
	if !jsonscan.Fields(m, turnKeys, c.fields[:]) {
		c.clean = false
		return
	}
	role, ok := jsonscan.PlainString(c.fields[0])
	if !ok {
		c.clean = false
		return
	}
	content := c.fields[1]
	if string(role) == "user" {
		if c.last != "user" {
			c.other = false
			if c.last != "assistant" {
				c.n = 0
			}
			clear(c.answered[:c.n])
		}
		c.user(content)
		c.last = "user"
		return
	}
	switch c.last {
	case "user":
		c.endRun()
	case "assistant":
		if c.n > 0 {
			c.clean = false
		}
	}
	c.n = 0
	if string(role) == "assistant" {
		c.assistant(content)
		c.last = "assistant"
		return
	}
	c.last = "other"
}

func (c *turnCheck) user(content []byte) {
	switch {
	case jsonscan.IsString(content):
		c.clean = c.clean && !jsonscan.SpaceOnly(content)
		c.other = true
	case len(content) > 0 && content[0] == '[':
		blocks := 0
		jsonscan.EachElement(content, func(b []byte) bool {
			blocks++
			c.userBlock(b)
			return c.clean
		})
		c.clean = c.clean && blocks > 0
	default:
		c.clean = false
	}
}

func (c *turnCheck) userBlock(b []byte) {
	typ, ok := c.blockType(b)
	if !ok {
		return
	}
	switch string(typ) {
	case "tool_result":
		id, plain := jsonscan.PlainString(c.block[2])
		if !plain || c.other {
			c.clean = false
			return
		}
		found := false
		for k := range c.n {
			if bytes.Equal(c.calls[k], id) {
				if c.answered[k] {
					c.clean = false
					return
				}
				c.answered[k], found = true, true
			}
		}
		c.clean = found
	case "text":
		c.other = true
		text := c.block[3]
		c.clean = jsonscan.IsString(text) && !jsonscan.SpaceOnly(text)
	default:
		c.other = true
	}
}

func (c *turnCheck) assistant(content []byte) {
	if len(content) == 0 || content[0] != '[' {
		return
	}
	jsonscan.EachElement(content, func(b []byte) bool {
		typ, ok := c.blockType(b)
		switch {
		case !ok:
		case string(typ) == "web_search_tool_result", string(typ) == "text" && c.block[4] != nil:
			c.clean = false
		case string(typ) == "tool_use":
			c.call(c.block[1])
		}
		return c.clean
	})
}

func (c *turnCheck) call(raw []byte) {
	if raw == nil {
		return
	}
	id, plain := jsonscan.PlainString(raw)
	switch {
	case !plain || c.n == maxTrackedCalls:
		c.clean = false
	case len(id) > 0:
		c.calls[c.n] = id
		c.n++
	}
}

func (c *turnCheck) blockType(b []byte) ([]byte, bool) {
	typ, ok := plainBlockType(b, &c.block)
	c.clean = c.clean && ok
	return typ, ok
}

func plainBlockType(b []byte, fields *[5][]byte) ([]byte, bool) {
	if !jsonscan.Fields(b, turnBlockKeys, fields[:]) {
		return nil, false
	}
	for _, v := range fields[:3] {
		if v != nil && !jsonscan.IsString(v) {
			return nil, false
		}
	}
	if fields[0] == nil {
		return nil, true
	}
	return jsonscan.PlainString(fields[0])
}

type historyCheck struct {
	n                     int
	role, prevRole        string
	result, prevResult    bool
	use, prevUse          bool
	endsServer, endsThink bool
	thought               bool
	fields                [2][]byte
	block                 [5][]byte
}

func historyNeedsNoFit(messages []byte, model, thinking string, on bool) bool {
	var h historyCheck
	ok := true
	jsonscan.EachElement(messages, func(m []byte) bool {
		ok = h.add(m)
		return ok
	})
	switch {
	case !ok:
		return false
	case h.n == 0:
		return true
	case thinking == "enabled" && h.n >= 2 && h.role == "user" && h.result && h.prevRole == "assistant" && h.prevUse && !h.thought:
		return false
	case models.Claude(model).RefusesPrefill || h.role != "assistant" || h.endsServer:
		return true
	}
	return !on && !h.endsThink
}

func (h *historyCheck) add(m []byte) bool {
	if !jsonscan.Fields(m, turnKeys, h.fields[:]) {
		return false
	}
	role, ok := jsonscan.PlainString(h.fields[0])
	if !ok {
		return false
	}
	h.n++
	h.prevRole, h.prevResult, h.prevUse = h.role, h.result, h.use
	h.role, h.result, h.use, h.endsServer, h.endsThink = string(role), false, false, false, false
	content := h.fields[1]
	if len(content) == 0 || content[0] != '[' {
		return true
	}
	jsonscan.EachElement(content, func(b []byte) bool {
		var typ []byte
		if typ, ok = plainBlockType(b, &h.block); !ok {
			return false
		}
		think := string(typ) == "thinking" || string(typ) == "redacted_thinking"
		h.result = h.result || string(typ) == "tool_result"
		h.use = h.use || string(typ) == "tool_use"
		h.thought = h.thought || think && h.role == "assistant"
		h.endsServer, h.endsThink = string(typ) == "server_tool_use", think
		return true
	})
	return ok
}

func (c *turnCheck) endRun() {
	for k := range c.n {
		if !c.answered[k] {
			c.clean = false
		}
	}
}
