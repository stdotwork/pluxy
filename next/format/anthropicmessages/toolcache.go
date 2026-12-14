package anthropicmessages

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"sync"

	"github.com/stdotwork/pluxy/next/llm"
)

const (
	toolCacheEntries = 512
	toolCacheBytes   = 2 << 20
	toolCacheLargest = 64 << 10
)

// ToolCache keeps function tools as encoded for Messages, keyed by EncodeOptions.CacheScope and
// everything the encoding reads, so a request of a scope that sends the tools an earlier one sent
// skips their conversion. It holds two generations of at most 512 tools and 2 MiB each. The zero
// value is ready to use; a nil *ToolCache caches nothing.
type ToolCache struct {
	mu            sync.Mutex
	current, last map[[sha256.Size]byte]json.RawMessage
	bytes         int
}

func (c *ToolCache) functionTool(scope, name string, t llm.Tool, kept json.RawMessage) json.RawMessage {
	if c == nil {
		return encodeFunctionTool(name, t, kept)
	}
	key := toolKey(scope, name, t, kept)
	if b, ok := c.get(key); ok {
		return b
	}
	b := encodeFunctionTool(name, t, kept)
	c.put(key, b)
	return b
}

func encodeFunctionTool(name string, t llm.Tool, kept json.RawMessage) json.RawMessage {
	ft := map[string]any{"name": name, "input_schema": inputSchema(t.Parameters)}
	if t.Description != "" {
		ft["description"] = t.Description
	}
	if t.Strict != nil {
		ft["strict"] = *t.Strict
	}
	return marshal(ft, kept)
}

func toolKey(scope, name string, t llm.Tool, kept json.RawMessage) [sha256.Size]byte {
	h := sha256.New()
	field := func(b []byte) {
		h.Write(binary.BigEndian.AppendUint64(nil, uint64(len(b))))
		h.Write(b)
	}
	field([]byte(scope))
	field([]byte(name))
	field([]byte(t.Description))
	field(t.Parameters)
	field(kept)
	strict := byte(0)
	if t.Strict != nil {
		strict = 1
		if *t.Strict {
			strict = 2
		}
	}
	h.Write([]byte{strict})
	var key [sha256.Size]byte
	h.Sum(key[:0])
	return key
}

func (c *ToolCache) get(key [sha256.Size]byte) (json.RawMessage, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if b, ok := c.current[key]; ok {
		return b, true
	}
	b, ok := c.last[key]
	if ok {
		c.add(key, b)
	}
	return b, ok
}

func (c *ToolCache) put(key [sha256.Size]byte, b json.RawMessage) {
	if len(b) > toolCacheLargest {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.add(key, b[:len(b):len(b)])
}

func (c *ToolCache) add(key [sha256.Size]byte, b json.RawMessage) {
	if c.current == nil || len(c.current) >= toolCacheEntries || c.bytes+len(b) > toolCacheBytes {
		c.last, c.current, c.bytes = c.current, map[[sha256.Size]byte]json.RawMessage{}, 0
	}
	c.current[key] = b
	c.bytes += len(b)
}
