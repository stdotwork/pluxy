package toolname

import (
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/llm"
)

func TestRuleValidAndSanitize(t *testing.T) {
	portable := Rule{MaxLen: 64}
	gemini := Rule{MaxLen: 128, ExtraBytes: ".:", FirstLetterOrUnderscore: true}

	for _, c := range []struct {
		name  string
		rule  Rule
		in    string
		valid bool
		san   string
	}{
		{"portable empty", portable, "", false, ""},
		{"portable simple", portable, "get_weather-1", true, "get_weather-1"},
		{"portable digit first", portable, "1tool", true, "1tool"},
		{"portable dots", portable, "mcp.fs:read", false, "mcp_fs_read"},
		{"portable exact max", portable, strings.Repeat("a", 64), true, strings.Repeat("a", 64)},
		{"portable over max", portable, strings.Repeat("a", 65), false, strings.Repeat("a", 64)},
		{"gemini empty", gemini, "", false, ""},
		{"gemini dotted colon", gemini, "mcp:server.tool-1", true, "mcp:server.tool-1"},
		{"gemini underscore first", gemini, "_private", true, "_private"},
		{"gemini digit first", gemini, "1tool", false, "_1tool"},
		{"gemini slash", gemini, "weird/name", false, "weird_name"},
		{"gemini digit first at max", gemini, "1" + strings.Repeat("a", 127), false, "_1" + strings.Repeat("a", 126)},
		{"gemini digit first over max", gemini, "1" + strings.Repeat("a", 140), false, "_1" + strings.Repeat("a", 126)},
		{"gemini exact max", gemini, strings.Repeat("a", 128), true, strings.Repeat("a", 128)},
		{"gemini over max", gemini, strings.Repeat("a", 140), false, strings.Repeat("a", 128)},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := c.rule.Valid(c.in); got != c.valid {
				t.Errorf("Valid(%q) = %v, want %v", c.in, got, c.valid)
			}
			if got := c.rule.Sanitize(c.in); got != c.san {
				t.Errorf("Sanitize(%q) = %q, want %q", c.in, got, c.san)
			}
		})
	}
}

func TestRuleMapCollisionsAndOrder(t *testing.T) {
	portable := Rule{MaxLen: 64}
	long := strings.Repeat("x", 60) + ".tool"
	longA := strings.Repeat("y", 64) + ".a"
	longB := strings.Repeat("y", 64) + ":b"
	req := llm.Request{
		Tools: []llm.Tool{
			{Name: "get_weather"},
			{Name: "mcp.fs.read"},
			{Name: "a.b"},
			{Name: "a:b"},
			{Name: "a_b"},
			{Name: long},
			{Name: longA},
			{Name: longB},
			{Type: llm.ToolNative, Name: "ignored/native"},
		},
		Items: []llm.Item{
			{Type: llm.ItemTypeToolCall, CallID: "c1", Name: "called/only"},
			{Type: llm.ItemTypeToolCall, CallID: "c2", Name: "custom/ignored", Custom: true},
		},
	}

	got := portable.Map(req)
	if _, ok := got["get_weather"]; ok {
		t.Errorf("valid name get_weather was renamed to %q", got["get_weather"])
	}
	if _, ok := got["a_b"]; ok {
		t.Errorf("valid name a_b was renamed to %q", got["a_b"])
	}
	if _, ok := got["ignored/native"]; ok {
		t.Errorf("native tool was renamed to %q", got["ignored/native"])
	}
	if _, ok := got["custom/ignored"]; ok {
		t.Errorf("custom tool call was renamed to %q", got["custom/ignored"])
	}
	if got["mcp.fs.read"] != "mcp_fs_read" {
		t.Errorf("mcp.fs.read -> %q, want mcp_fs_read", got["mcp.fs.read"])
	}
	if got["called/only"] != "called_only" {
		t.Errorf("called/only -> %q, want called_only", got["called/only"])
	}
	if got[long] != strings.Repeat("x", 60)+"_too" {
		t.Errorf("long -> %q, want 64-byte truncation", got[long])
	}
	for _, from := range []string{"a.b", "a:b", longA, longB} {
		to := got[from]
		if !portable.Valid(to) {
			t.Errorf("%q -> %q is not valid under rule", from, to)
		}
	}
	if got["a.b"] != "a_b_2e7336dc8e" || got["a:b"] != "a_b_6783a31eab" {
		t.Errorf("colliding hashes changed: a.b=%q a:b=%q", got["a.b"], got["a:b"])
	}
	if got[longA] == got[longB] || len(got[longA]) != 64 || len(got[longB]) != 64 {
		t.Errorf("long colliding hashes: %q vs %q", got[longA], got[longB])
	}
	if got := portable.Lookup(got, "mcp.fs.read"); got != "mcp_fs_read" {
		t.Errorf("Lookup mapped = %q, want mcp_fs_read", got)
	}
	if got := portable.Lookup(got, "unmapped/name"); got != "unmapped_name" {
		t.Errorf("Lookup fallback = %q, want unmapped_name", got)
	}
	if got := portable.Lookup(got, ""); got != "" {
		t.Errorf("Lookup empty = %q, want empty", got)
	}
}

func TestRuleMapGeminiLongCollisionAndDigitLead(t *testing.T) {
	gemini := Rule{MaxLen: 128, ExtraBytes: ".:", FirstLetterOrUnderscore: true}
	longA := strings.Repeat("z", 128) + "/a"
	longB := strings.Repeat("z", 128) + "@b"
	req := llm.Request{
		Tools: []llm.Tool{
			{Name: "1digit"},
			{Name: longA},
			{Name: longB},
		},
	}
	got := gemini.Map(req)
	if got["1digit"] != "_1digit" {
		t.Errorf("1digit -> %q, want _1digit", got["1digit"])
	}
	if !gemini.Valid(got[longA]) || !gemini.Valid(got[longB]) || got[longA] == got[longB] {
		t.Errorf("longA=%q longB=%q", got[longA], got[longB])
	}
	if len(got[longA]) != 128 || len(got[longB]) != 128 {
		t.Errorf("len(longA)=%d len(longB)=%d, want 128", len(got[longA]), len(got[longB]))
	}
}
