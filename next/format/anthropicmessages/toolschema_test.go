package anthropicmessages

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/llm"
)

func TestFitToolSchemasEmbedsRefusedPropertyNames(t *testing.T) {
	refused := `{"type":"object","properties":{"not[labels]":{"type":"string"},"state":{"type":"string"}},"required":["not[labels]"]}`
	nested := `{"type":"object","$defs":{"f":{"type":"object","properties":{"$schema":{"type":"string"}}}},"properties":{"filter":{"$ref":"#/$defs/f"}}}`
	inline := `{"type":"object","properties":{"items":{"type":"array","items":{"type":"object","properties":{"id[]":{"type":"string"}}}}}}`
	dataOnly := `{"type":"object","properties":{"q":{"type":"object","default":{"properties":{"a b":1}},"enum":[{"properties":{"c d":2}}]}}}`
	accepted := `{"type":"object","properties":{"user.name":{"type":"string"},"a-b_c":{"type":"string"}}}`
	body := `{"model":"claude-opus-5-5","tools":[` +
		`{"name":"list_merge_requests","description":"List merge requests.","strict":true,"cache_control":{"type":"ephemeral"},"input_schema":` + refused + `},` +
		`{"name":"nested","input_schema":` + nested + `},` +
		`{"name":"data_only","input_schema":` + dataOnly + `},` +
		`{"name":"accepted","strict":true,"input_schema":` + accepted + `},` +
		`{"type":"web_search_20250305","name":"web_search","max_uses":1}],` +
		`"messages":[{"role":"user","content":[{"type":"text","text":"hi"}]},` +
		`{"role":"assistant","content":[{"type":"tool_use","id":"t1","name":"list_merge_requests","input":{"not[labels]":"bug"}}]},` +
		`{"role":"user","content":[{"type":"tool_result","tool_use_id":"t1","content":"[]"}]},` +
		`{"role":"system","content":[{"type":"tool_addition","tool":{"type":"tool_definition","definition":{"name":"inline_tool","description":"Inline.","input_schema":` + inline + `}}}]}]}`
	out, losses, err := FitToolSchemas([]byte(body))
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		Tools    []map[string]json.RawMessage `json:"tools"`
		Messages []struct {
			Content []struct {
				Input json.RawMessage `json:"input"`
				Tool  struct {
					Definition map[string]json.RawMessage `json:"definition"`
				} `json:"tool"`
			} `json:"content"`
		} `json:"messages"`
	}
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatal(err)
	}
	embedded := func(name string, tool map[string]json.RawMessage, before, schema string) {
		t.Helper()
		var description string
		_ = json.Unmarshal(tool["description"], &description)
		if want := before + embeddedSchemaIntro + schema; description != want {
			t.Errorf("%s description = %q, want %q", name, description, want)
		}
		if string(tool["input_schema"]) != openObjectSchema {
			t.Errorf("%s input_schema = %s, want %s", name, tool["input_schema"], openObjectSchema)
		}
		if _, ok := tool["strict"]; ok {
			t.Errorf("%s keeps strict", name)
		}
	}
	embedded("tools[0]", got.Tools[0], "List merge requests.\n\n", refused)
	embedded("tools[1]", got.Tools[1], "", nested)
	embedded("inline", got.Messages[3].Content[0].Tool.Definition, "Inline.\n\n", inline)
	if !jsonEqual(got.Tools[0]["cache_control"], json.RawMessage(`{"type":"ephemeral"}`)) {
		t.Errorf("tools[0] cache_control = %s, want it kept", got.Tools[0]["cache_control"])
	}
	for i, want := range map[int]string{
		2: `{"name":"data_only","input_schema":` + dataOnly + `}`,
		3: `{"name":"accepted","strict":true,"input_schema":` + accepted + `}`,
		4: `{"type":"web_search_20250305","name":"web_search","max_uses":1}`,
	} {
		b, _ := json.Marshal(got.Tools[i])
		if !jsonEqual(b, json.RawMessage(want)) {
			t.Errorf("tools[%d] = %s, want it unchanged", i, b)
		}
	}
	if !jsonEqual(got.Messages[1].Content[0].Input, json.RawMessage(`{"not[labels]":"bug"}`)) {
		t.Errorf("replayed tool_use input = %s, want the original names", got.Messages[1].Content[0].Input)
	}
	var paths []string
	for _, l := range losses {
		paths = append(paths, l.Kind+" "+l.Path)
	}
	want := []string{
		llm.LossApproximated + " tools[0].input_schema",
		llm.LossDropped + " tools[0].strict",
		llm.LossApproximated + " tools[1].input_schema",
		llm.LossApproximated + " messages[3].content[0].tool.definition.input_schema",
	}
	if !slices.Equal(paths, want) {
		t.Errorf("losses = %v, want %v", paths, want)
	}
}

func TestFitToolSchemasLeavesAcceptedBodies(t *testing.T) {
	for _, body := range []string{
		`{"tools":[{"name":"t","input_schema":{"type":"object","$defs":{"a[b]":{"type":"string"}},"patternProperties":{"^x\\[":{}},"properties":{"file.xml":{"$ref":"#/$defs/a[b]"}}}}],"messages":[{"role":"user","content":"hi"}]}`,
		`{"messages":[{"role":"user","content":"hi"}]}`,
	} {
		out, losses, err := FitToolSchemas([]byte(body))
		if err != nil {
			t.Fatal(err)
		}
		if string(out) != body || losses != nil {
			t.Errorf("body changed to %s, losses %+v", out, losses)
		}
	}
}

func TestFitToolSchemasEmbedsSchemasTooDeepToCheck(t *testing.T) {
	depth := maxSchemaDepth + 10
	schema := strings.Repeat(`{"not":`, depth) + `{}` + strings.Repeat(`}`, depth)
	out, _, err := FitToolSchemas([]byte(`{"tools":[{"name":"deep","input_schema":` + schema + `}]}`))
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		Tools []struct {
			Description string          `json:"description"`
			InputSchema json.RawMessage `json:"input_schema"`
		} `json:"tools"`
	}
	_ = json.Unmarshal(out, &got)
	if string(got.Tools[0].InputSchema) != openObjectSchema || !strings.HasSuffix(got.Tools[0].Description, schema) {
		t.Errorf("deep tool = %.200s, want the open schema and the original in the description", out)
	}
}

func TestDropUnboundThinking(t *testing.T) {
	signed := `"messages":[{"role":"user","content":"hi"},{"role":"assistant","content":[{"type":"thinking","thinking":"","signature":"Esig"},{"type":"text","text":"ok"}]},{"role":"user","content":"more"}]`
	redacted := `"messages":[{"role":"user","content":"hi"},{"role":"assistant","content":[{"type":"redacted_thinking","data":"abc"},{"type":"text","text":"ok"}]},{"role":"user","content":"more"}]`
	unsigned := `"messages":[{"role":"user","content":"hi"},{"role":"assistant","content":[{"type":"thinking","thinking":"x","signature":""},{"type":"text","text":"ok"}]},{"role":"user","content":"more"}]`
	const drop = `{"prefix_mismatch_behavior":"drop_block"}`
	for _, c := range []struct {
		name, model, thinking, messages, want string
	}{
		{"opus 5.5, no thinking", "claude-opus-5-5", "", signed, `{"type":"adaptive","block_binding":` + drop + `}`},
		{"opus 5.5 dated", "claude-opus-5-5-20261101", "", signed, `{"type":"adaptive","block_binding":` + drop + `}`},
		{"later opus", "claude-opus-5-6", "", signed, `{"type":"adaptive","block_binding":` + drop + `}`},
		{"sonnet 5.5 adaptive, display kept", "claude-sonnet-5-5", `{"type":"adaptive","display":"summarized"}`, signed,
			`{"type":"adaptive","display":"summarized","block_binding":` + drop + `}`},
		{"haiku 5.5 redacted", "claude-haiku-5-5", "", redacted, `{"type":"adaptive","block_binding":` + drop + `}`},
		{"fable 5.1", "claude-fable-5-1", "", signed, `{"type":"adaptive","block_binding":` + drop + `}`},
		{"fable 5.2", "claude-fable-5-2", "", signed, `{"type":"adaptive","block_binding":` + drop + `}`},
		{"mythos 5.1", "claude-mythos-5-1", "", signed, `{"type":"adaptive","block_binding":` + drop + `}`},
		{"empty binding filled", "claude-opus-5-5", `{"type":"adaptive","block_binding":{}}`, signed, `{"type":"adaptive","block_binding":` + drop + `}`},
		{"caller's choice kept", "claude-opus-5-5", `{"type":"adaptive","block_binding":{"prefix_mismatch_behavior":"error"}}`, signed, ""},
		{"between_tools", "claude-sonnet-5-5", `{"type":"between_tools"}`, signed, ""},
		{"disabled", "claude-haiku-5-5", `{"type":"disabled"}`, signed, ""},
		{"no type", "claude-opus-5-5", `{"display":"summarized"}`, signed, ""},
		{"unsigned thinking", "claude-opus-5-5", "", unsigned, ""},
		{"fable 5", "claude-fable-5", "", signed, ""},
		{"opus 5", "claude-opus-5", "", signed, ""},
		{"sonnet 5", "claude-sonnet-5", "", signed, ""},
		{"haiku 4.5", "claude-haiku-4-5", "", signed, ""},
		{"mythos preview", "claude-mythos-preview", "", signed, ""},
		{"not claude", "gpt-5", "", signed, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			body := `{"model":"` + c.model + `",`
			if c.thinking != "" {
				body += `"thinking":` + c.thinking + `,`
			}
			body += c.messages + `}`
			out, bound, err := DropUnboundThinking([]byte(body), c.model)
			if err != nil {
				t.Fatal(err)
			}
			if c.want == "" {
				if bound || string(out) != body {
					t.Errorf("body changed to %s", out)
				}
				return
			}
			var got struct {
				Thinking json.RawMessage `json:"thinking"`
			}
			_ = json.Unmarshal(out, &got)
			if !bound || !jsonEqual(got.Thinking, json.RawMessage(c.want)) {
				t.Errorf("thinking = %s (set %v), want %s", got.Thinking, bound, c.want)
			}
		})
	}
}
