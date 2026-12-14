package anthropicmessages

import (
	"bytes"
	"encoding/json"
	"fmt"
	"testing"

	"github.com/stdotwork/pluxy/next/llm"
)

func toolRequest(t llm.Tool) llm.Request {
	return llm.Request{Model: "claude-sonnet-4-6", Tools: []llm.Tool{t},
		Items: []llm.Item{{Type: llm.ItemTypeMessage, Role: llm.RoleUser, Content: []llm.Part{{Type: llm.PartText, Text: "hi"}}}}}
}

func TestToolCacheEncodesEachToolAsWithout(t *testing.T) {
	yes, no := true, false
	base := llm.Tool{Name: "read", Description: "Reads a file", Parameters: json.RawMessage(`{"type":"object","properties":{"path":{"type":"string"}}}`)}
	variants := []llm.Tool{base}
	for _, change := range []func(*llm.Tool){
		func(t *llm.Tool) { t.Name = "write" },
		func(t *llm.Tool) { t.Description = "Writes a file" },
		func(t *llm.Tool) { t.Description = "" },
		func(t *llm.Tool) {
			t.Parameters = json.RawMessage(`{"type":"object","properties":{"file":{"type":"string"}}}`)
		},
		func(t *llm.Tool) { t.Parameters = nil },
		func(t *llm.Tool) { t.Strict = &yes },
		func(t *llm.Tool) { t.Strict = &no },
		func(t *llm.Tool) {
			t.Origin = &llm.Origin{Format: llm.FormatOpenAIChat, Raw: json.RawMessage(`{"cache_control":{"type":"ephemeral"}}`)}
		},
	} {
		v := base
		change(&v)
		variants = append(variants, v)
	}
	var cache ToolCache
	for round := range 2 {
		for i, tool := range variants {
			want, wantLosses, err := EncodeRequestWith(toolRequest(tool), EncodeOptions{})
			if err != nil {
				t.Fatal(err)
			}
			got, gotLosses, err := EncodeRequestWith(toolRequest(tool), EncodeOptions{ToolCache: &cache, CacheScope: "account"})
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(got, want) || fmt.Sprint(gotLosses) != fmt.Sprint(wantLosses) {
				t.Fatalf("round %d, tool %d: with the cache %s %v, without %s %v", round, i, got, gotLosses, want, wantLosses)
			}
		}
	}
	if n := len(cache.current); n != len(variants) {
		t.Fatalf("the cache holds %d tools, want one per variant (%d)", n, len(variants))
	}
}

func TestToolCacheKeepsScopesApart(t *testing.T) {
	var cache ToolCache
	tool := llm.Tool{Name: "read", Parameters: json.RawMessage(`{"type":"object"}`)}
	for _, scope := range []string{"account-a", "account-b", "account-a"} {
		if _, _, err := EncodeRequestWith(toolRequest(tool), EncodeOptions{ToolCache: &cache, CacheScope: scope}); err != nil {
			t.Fatal(err)
		}
	}
	if n := len(cache.current); n != 2 {
		t.Fatalf("the cache holds %d entries for one tool sent from two scopes, want 2", n)
	}
}

func TestToolCacheStaysBounded(t *testing.T) {
	var cache ToolCache
	for i := range 3 * toolCacheEntries {
		tool := llm.Tool{Name: fmt.Sprintf("tool_%d", i), Parameters: json.RawMessage(`{"type":"object"}`)}
		cache.functionTool("scope", tool.Name, tool, nil)
		if len(cache.current) > toolCacheEntries || len(cache.last) > toolCacheEntries || cache.bytes > toolCacheBytes {
			t.Fatalf("after %d tools the cache holds %d and %d entries, %d bytes", i+1, len(cache.current), len(cache.last), cache.bytes)
		}
	}
	big := llm.Tool{Name: "big", Description: string(bytes.Repeat([]byte("x"), toolCacheLargest))}
	cache.functionTool("scope", big.Name, big, nil)
	if _, ok := cache.get(toolKey("scope", big.Name, big, nil)); ok {
		t.Fatal("the cache kept a tool larger than its largest entry")
	}
}
