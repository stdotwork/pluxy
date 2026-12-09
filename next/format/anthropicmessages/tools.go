package anthropicmessages

import (
	"encoding/json"
	"slices"

	"github.com/stdotwork/pluxy/next/format/internal/toolname"
	"github.com/stdotwork/pluxy/next/llm"
)

var toolNameRule = toolname.Rule{MaxLen: 64}

func ToolNames(req llm.Request) map[string]string { return toolNameRule.Map(req) }

func toolName(names map[string]string, name string) string { return toolNameRule.Lookup(names, name) }

const emptySchema = `{"type":"object","properties":{}}`

func inputSchema(schema json.RawMessage) json.RawMessage {
	var root map[string]json.RawMessage
	if len(schema) == 0 || json.Unmarshal(schema, &root) != nil || root == nil {
		return json.RawMessage(emptySchema)
	}
	properties := schemaObject(root["properties"])
	for _, union := range []string{"anyOf", "oneOf", "allOf"} {
		raw, ok := root[union]
		if !ok {
			continue
		}
		delete(root, union)
		var branches []json.RawMessage
		if json.Unmarshal(raw, &branches) != nil {
			continue
		}
		for _, br := range branches {
			var branch map[string]json.RawMessage
			if json.Unmarshal(br, &branch) != nil || !canBeObject(branch) {
				continue
			}
			for name, p := range schemaObject(branch["properties"]) {
				if _, ok := properties[name]; !ok {
					properties[name] = p
				}
			}
			if union == "allOf" {
				addRequired(root, branch["required"])
			}
		}
	}
	root["type"] = json.RawMessage(`"object"`)
	p, err := json.Marshal(properties)
	if err != nil {
		return json.RawMessage(emptySchema)
	}
	root["properties"] = p
	out, err := json.Marshal(root)
	if err != nil {
		return json.RawMessage(emptySchema)
	}
	return out
}

func schemaObject(raw json.RawMessage) map[string]json.RawMessage {
	var m map[string]json.RawMessage
	if json.Unmarshal(raw, &m) != nil || m == nil {
		return map[string]json.RawMessage{}
	}
	return m
}

func canBeObject(schema map[string]json.RawMessage) bool {
	raw, ok := schema["type"]
	if !ok {
		return true
	}
	var one string
	if json.Unmarshal(raw, &one) == nil {
		return one == "object"
	}
	var many []string
	return json.Unmarshal(raw, &many) == nil && slices.Contains(many, "object")
}

func addRequired(root map[string]json.RawMessage, branch json.RawMessage) {
	var names []string
	if json.Unmarshal(branch, &names) != nil {
		return
	}
	var required []string
	if raw, ok := root["required"]; ok && json.Unmarshal(raw, &required) != nil {
		required = nil
	}
	for _, name := range names {
		if !slices.Contains(required, name) {
			required = append(required, name)
		}
	}
	if len(required) == 0 {
		return
	}
	if b, err := json.Marshal(required); err == nil {
		root["required"] = b
	}
}
