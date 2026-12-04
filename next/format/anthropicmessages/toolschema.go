package anthropicmessages

import (
	"encoding/json"
	"strconv"
	"strings"

	"github.com/stdotwork/pluxy/next/format/internal/rawjson"
	"github.com/stdotwork/pluxy/next/llm"
)

const (
	maxPropertyName     = 64
	maxSchemaDepth      = 256
	openObjectSchema    = `{"type":"object"}`
	embeddedSchemaIntro = "The input object must conform to the following JSON Schema. Use its property names exactly as written, including any characters such as brackets:\n"
)

func acceptedPropertyName(name string) bool {
	if name == "" || len(name) > maxPropertyName {
		return false
	}
	for i := 0; i < len(name); i++ {
		if c := name[i]; !portable(c) && c != '.' {
			return false
		}
	}
	return true
}

func refusedPropertyName(schema any, depth int) bool {
	m, ok := schema.(map[string]any)
	if !ok {
		return false
	}
	if depth > maxSchemaDepth {
		return true
	}
	sub := func(v any) bool { return refusedPropertyName(v, depth+1) }
	each := func(v any) bool {
		switch v := v.(type) {
		case map[string]any:
			for _, item := range v {
				if sub(item) {
					return true
				}
			}
		case []any:
			for _, item := range v {
				if sub(item) {
					return true
				}
			}
		}
		return false
	}
	for key, v := range m {
		switch key {
		case "properties":
			props, ok := v.(map[string]any)
			if !ok {
				continue
			}
			for name, p := range props {
				if !acceptedPropertyName(name) || sub(p) {
					return true
				}
			}
		case "$defs", "definitions", "patternProperties", "dependentSchemas", "dependencies":
			if _, ok := v.(map[string]any); ok && each(v) {
				return true
			}
		case "allOf", "anyOf", "oneOf", "prefixItems":
			if _, ok := v.([]any); ok && each(v) {
				return true
			}
		case "items":
			if _, ok := v.([]any); ok {
				if each(v) {
					return true
				}
			} else if sub(v) {
				return true
			}
		case "additionalProperties", "unevaluatedProperties", "additionalItems", "unevaluatedItems",
			"contains", "propertyNames", "not", "if", "then", "else", "contentSchema":
			if sub(v) {
				return true
			}
		}
	}
	return false
}

func embedRefusedSchema(tool map[string]json.RawMessage, path string, losses []llm.Loss) ([]llm.Loss, bool) {
	var typ string
	_ = json.Unmarshal(tool["type"], &typ)
	if typ != "" && typ != "custom" {
		return losses, false
	}
	raw := tool["input_schema"]
	var schema any
	if json.Unmarshal(raw, &schema) != nil || !refusedPropertyName(schema, 0) {
		return losses, false
	}
	var description string
	_ = json.Unmarshal(tool["description"], &description)
	if strings.TrimSpace(description) != "" {
		description += "\n\n"
	}
	tool["description"], _ = json.Marshal(description + embeddedSchemaIntro + string(raw))
	tool["input_schema"] = json.RawMessage(openObjectSchema)
	losses = llm.AddLoss(losses, llm.Loss{Kind: llm.LossApproximated, Path: path + ".input_schema",
		Detail: "Claude refuses a property name outside ^[a-zA-Z0-9_.-]{1,64}$; sent as an open object with the schema in the tool's description, so the model sees every name but Claude does not check the input against it"})
	if _, ok := tool["strict"]; ok {
		delete(tool, "strict")
		losses = llm.AddLoss(losses, llm.Loss{Kind: llm.LossDropped, Path: path + ".strict",
			Detail: "the schema moved into the description, where strict tool use cannot apply it"})
	}
	return losses, true
}

// FitToolSchemas rewrites each client tool, in tools and in inline tool_addition definitions,
// whose input_schema has a property name Anthropic refuses: the schema moves into the
// description and input_schema becomes an open object, so the model still calls the tool with
// the original names and no tool call needs renaming.
func FitToolSchemas(body []byte) ([]byte, []llm.Loss, error) {
	var m map[string]json.RawMessage
	if err := json.Unmarshal(body, &m); err != nil {
		return nil, nil, err
	}
	var losses []llm.Loss
	changed := false
	var tools []map[string]json.RawMessage
	if json.Unmarshal(m["tools"], &tools) == nil {
		toolsChanged := false
		for i, t := range tools {
			var ok bool
			if losses, ok = embedRefusedSchema(t, "tools["+strconv.Itoa(i)+"]", losses); ok {
				toolsChanged = true
			}
		}
		if toolsChanged {
			m["tools"], _ = json.Marshal(tools)
			changed = true
		}
	}
	var msgs []map[string]json.RawMessage
	if json.Unmarshal(m["messages"], &msgs) == nil {
		msgsChanged := false
		for i, msg := range msgs {
			var blocks []map[string]json.RawMessage
			if json.Unmarshal(msg["content"], &blocks) != nil {
				continue
			}
			blocksChanged := false
			for j, b := range blocks {
				var typ string
				if json.Unmarshal(b["type"], &typ) != nil || typ != "tool_addition" {
					continue
				}
				added := rawjson.Object(b["tool"])
				var kind string
				_ = json.Unmarshal(added["type"], &kind)
				def := rawjson.Object(added["definition"])
				if kind != "tool_definition" || def == nil {
					continue
				}
				var ok bool
				if losses, ok = embedRefusedSchema(def, "messages["+strconv.Itoa(i)+"].content["+strconv.Itoa(j)+"].tool.definition", losses); ok {
					added["definition"], _ = json.Marshal(def)
					b["tool"], _ = json.Marshal(added)
					blocksChanged = true
				}
			}
			if blocksChanged {
				msg["content"], _ = json.Marshal(blocks)
				msgsChanged = true
			}
		}
		if msgsChanged {
			m["messages"], _ = json.Marshal(msgs)
			changed = true
		}
	}
	if !changed {
		return body, nil, nil
	}
	out, err := json.Marshal(m)
	return out, losses, err
}
