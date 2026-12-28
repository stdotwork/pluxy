package main

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/sdk/format/openairesponses"
	"github.com/stdotwork/pluxy/sdk/llm"
)

func TestRecursiveSchemaPreserved(t *testing.T) {
	cases := []struct {
		name   string
		params string
	}{
		{
			name:   "tree node",
			params: `{"type":"object","$defs":{"Node":{"type":"object","properties":{"value":{"type":"string"},"children":{"type":"array","items":{"$ref":"#/$defs/Node"}}}}},"properties":{"root":{"$ref":"#/$defs/Node"}}}`,
		},
		{
			name:   "branching self-ref",
			params: `{"type":"object","$defs":{"Node":{"type":"object","properties":{"left":{"$ref":"#/$defs/Node"},"right":{"$ref":"#/$defs/Node"}}}},"properties":{"root":{"$ref":"#/$defs/Node"}}}`,
		},
		{
			name:   "four-way self-ref",
			params: `{"type":"object","$defs":{"Node":{"type":"object","properties":{"a":{"$ref":"#/$defs/Node"},"b":{"$ref":"#/$defs/Node"},"c":{"$ref":"#/$defs/Node"},"d":{"$ref":"#/$defs/Node"}}}},"properties":{"root":{"$ref":"#/$defs/Node"}}}`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := responsesBody(t, `{"model":"grok-4.6","input":[],"tools":[{"type":"function","name":"walk","parameters":`+tc.params+`}]}`)
			if len(got) >= 4096 {
				t.Errorf("upstream body size = %d bytes, want < 4096", len(got))
			}
			tools := toolsOf(t, got)
			if len(tools) != 1 {
				t.Fatalf("tools = %d, want 1", len(tools))
			}
			params, _ := json.Marshal(tools[0]["parameters"])
			sameJSON(t, "parameters", params, tc.params)
		})
	}
}

func TestSchemaDefinitionsRenamedToDefs(t *testing.T) {
	t.Run("definitions renamed when no $defs", func(t *testing.T) {
		got := responsesBody(t, `{"model":"grok-4.6","input":[],"tools":[{"type":"function","name":"f","parameters":{
			"type":"object",
			"definitions":{"Node":{"type":"object","properties":{"next":{"$ref":"#/definitions/Node"}}}},
			"properties":{"xs":{"type":"array","items":{"$ref":"#/definitions/Node"}}}}}]}`)
		tools := toolsOf(t, got)
		params, _ := json.Marshal(tools[0]["parameters"])
		sameJSON(t, "parameters", params, `{
			"type":"object",
			"$defs":{"Node":{"type":"object","properties":{"next":{"$ref":"#/$defs/Node"}}}},
			"properties":{"xs":{"type":"array","items":{"$ref":"#/$defs/Node"}}}}`)
	})
	t.Run("both $defs and definitions kept as sent", func(t *testing.T) {
		want := `{
			"type":"object",
			"$defs":{"A":{"type":"string"}},
			"definitions":{"B":{"type":"integer"}},
			"properties":{"a":{"$ref":"#/$defs/A"},"b":{"$ref":"#/definitions/B"}}}`
		got := responsesBody(t, `{"model":"grok-4.6","input":[],"tools":[{"type":"function","name":"f","parameters":`+want+`}]}`)
		tools := toolsOf(t, got)
		params, _ := json.Marshal(tools[0]["parameters"])
		sameJSON(t, "parameters", params, want)
	})
}

func TestSchemaRootRefResolved(t *testing.T) {
	for _, key := range []string{"$defs", "definitions"} {
		for _, tc := range []struct{ token, want string }{
			{"a~1b", "slash"},
			{"a~01b", "tilde"},
		} {
			t.Run(key+"/"+tc.token, func(t *testing.T) {
				got := responsesBody(t, `{"model":"grok-4.6","input":[],"tools":[{"type":"function","name":"f","parameters":{
					"$ref":"#/`+key+`/`+tc.token+`",
					"`+key+`":{
						"a/b":{"type":"object","title":"slash"},
						"a~1b":{"type":"object","title":"tilde"},
						"a~01b":{"type":"object","title":"raw"}
					}}}]}`)
				params := toolsOf(t, got)[0]["parameters"].(map[string]any)
				if params["title"] != tc.want || params["$ref"] != nil {
					t.Errorf("parameters = %v, want definition %q", params, tc.want)
				}
			})
		}
	}

	t.Run("single root ref with root key precedence", func(t *testing.T) {
		got := responsesBody(t, `{"model":"grok-4.6","input":[],"tools":[{"type":"function","name":"f","parameters":{
			"$ref":"#/$defs/Args",
			"description":"from root",
			"$defs":{
				"Args":{"type":"object","description":"from def","properties":{"item":{"$ref":"#/$defs/Item"}},"required":["item"]},
				"Item":{"type":"string"}
			}}}]}`)
		tools := toolsOf(t, got)
		params, _ := json.Marshal(tools[0]["parameters"])
		sameJSON(t, "parameters", params, `{
			"type":"object",
			"description":"from root",
			"properties":{"item":{"$ref":"#/$defs/Item"}},
			"required":["item"],
			"$defs":{
				"Args":{"type":"object","description":"from def","properties":{"item":{"$ref":"#/$defs/Item"}},"required":["item"]},
				"Item":{"type":"string"}
			}}`)
	})
	t.Run("root ref through definitions", func(t *testing.T) {
		got := responsesBody(t, `{"model":"grok-4.6","input":[],"tools":[{"type":"function","name":"f","parameters":{
			"$ref":"#/definitions/Args",
			"definitions":{
				"Args":{"type":"object","properties":{"x":{"$ref":"#/definitions/X"}}},
				"X":{"type":"integer"}
			}}}]}`)
		tools := toolsOf(t, got)
		params, _ := json.Marshal(tools[0]["parameters"])
		sameJSON(t, "parameters", params, `{
			"type":"object",
			"properties":{"x":{"$ref":"#/$defs/X"}},
			"$defs":{
				"Args":{"type":"object","properties":{"x":{"$ref":"#/$defs/X"}}},
				"X":{"type":"integer"}
			}}`)
	})
	t.Run("chained root refs", func(t *testing.T) {
		got := responsesBody(t, `{"model":"grok-4.6","input":[],"tools":[{"type":"function","name":"f","parameters":{
			"$ref":"#/$defs/A",
			"title":"root",
			"$defs":{
				"A":{"$ref":"#/$defs/B","title":"a","description":"from a"},
				"B":{"type":"object","title":"b","description":"from b","properties":{"k":{"type":"string"}}}
			}}}]}`)
		tools := toolsOf(t, got)
		params, _ := json.Marshal(tools[0]["parameters"])
		sameJSON(t, "parameters", params, `{
			"type":"object",
			"title":"root",
			"description":"from a",
			"properties":{"k":{"type":"string"}},
			"$defs":{
				"A":{"$ref":"#/$defs/B","title":"a","description":"from a"},
				"B":{"type":"object","title":"b","description":"from b","properties":{"k":{"type":"string"}}}
			}}`)
	})
	t.Run("cyclic root refs stop cleanly", func(t *testing.T) {
		got := responsesBody(t, `{"model":"grok-4.6","input":[],"tools":[{"type":"function","name":"f","parameters":{
			"$ref":"#/$defs/A",
			"$defs":{
				"A":{"$ref":"#/$defs/B"},
				"B":{"$ref":"#/$defs/A"}
			}}}]}`)
		tools := toolsOf(t, got)
		p, _ := tools[0]["parameters"].(map[string]any)
		if p["$defs"] == nil {
			t.Errorf("cyclic root ref dropped $defs: %v", p)
		}
	})
}

func numberedTools(n int) []string {
	out := make([]string, n)
	for i := 0; i < n; i++ {
		out[i] = fmt.Sprintf(`{"type":"function","name":"t%d"}`, i)
	}
	return out
}

func TestToolLimit1000AndLosses(t *testing.T) {
	t.Run("1000 tools kept with no loss", func(t *testing.T) {
		req := responsesWith(t, "grok-4.6", `"tools":[`+strings.Join(numberedTools(1000), ",")+`]`)
		m, tr := sentBody(t, req)
		tools, _ := m["tools"].([]any)
		if len(tools) != 1000 {
			t.Fatalf("tools = %d, want 1000", len(tools))
		}
		if tr.Dropped() {
			t.Errorf("unexpected drops: %v", tr.DroppedPaths())
		}
	})

	t.Run("1001 tools drops last with loss", func(t *testing.T) {
		req := responsesWith(t, "grok-4.6", `"tools":[`+strings.Join(numberedTools(1001), ",")+`]`)
		m, tr := sentBody(t, req)
		tools, _ := m["tools"].([]any)
		if len(tools) != 1000 {
			t.Fatalf("tools = %d, want 1000", len(tools))
		}
		if last := tools[999].(map[string]any)["name"]; last != "t999" {
			t.Errorf("last tool = %v, want t999", last)
		}
		if got := tr.DroppedPaths(); !slices.Equal(got, []string{"tools[1000]"}) {
			t.Errorf("dropped = %v, want [tools[1000]]", got)
		}
	})

	t.Run("function tool_choice kept when last", func(t *testing.T) {
		req := responsesWith(t, "grok-4.6", `"tools":[`+strings.Join(numberedTools(1001), ",")+`],"tool_choice":{"type":"function","name":"t1000"}`)
		m, tr := sentBody(t, req)
		tools, _ := m["tools"].([]any)
		if len(tools) != 1000 {
			t.Fatalf("tools = %d, want 1000", len(tools))
		}
		if tools[0].(map[string]any)["name"] != "t0" || tools[998].(map[string]any)["name"] != "t998" || tools[999].(map[string]any)["name"] != "t1000" {
			t.Errorf("order broken: [0]=%v [998]=%v [999]=%v", tools[0], tools[998], tools[999])
		}
		if got := tr.DroppedPaths(); !slices.Equal(got, []string{"tools[999]"}) {
			t.Errorf("dropped = %v, want [tools[999]]", got)
		}
	})

	t.Run("allowed_tools targets kept in original order", func(t *testing.T) {
		list := append(numberedTools(1000), `{"type":"function","name":"picked"}`, `{"type":"code_interpreter"}`)
		req := responsesWith(t, "grok-4.6", `"tools":[`+strings.Join(list, ",")+`],"tool_choice":{"type":"allowed_tools","mode":"auto","tools":[{"type":"function","name":"picked"},{"type":"code_interpreter"}]}`)
		m, tr := sentBody(t, req)
		tools, _ := m["tools"].([]any)
		if len(tools) != 1000 {
			t.Fatalf("tools = %d, want 1000", len(tools))
		}
		if tools[997].(map[string]any)["name"] != "t997" || tools[998].(map[string]any)["name"] != "picked" || tools[999].(map[string]any)["type"] != "code_interpreter" {
			t.Errorf("tail = %v, %v, %v", tools[997], tools[998], tools[999])
		}
		if got := tr.DroppedPaths(); !slices.Equal(got, []string{"tools[998]", "tools[999]"}) {
			t.Errorf("dropped = %v, want [tools[998] tools[999]]", got)
		}
	})

	t.Run("hosted tool_choice kept when last", func(t *testing.T) {
		list := append(numberedTools(1000), `{"type":"code_interpreter"}`)
		req := responsesWith(t, "grok-4.6", `"tools":[`+strings.Join(list, ",")+`],"tool_choice":{"type":"code_interpreter"}`)
		m, tr := sentBody(t, req)
		tools, _ := m["tools"].([]any)
		if len(tools) != 1000 {
			t.Fatalf("tools = %d, want 1000", len(tools))
		}
		if tools[998].(map[string]any)["name"] != "t998" || tools[999].(map[string]any)["type"] != "code_interpreter" {
			t.Errorf("tail = %v, %v", tools[998], tools[999])
		}
		if got := tr.DroppedPaths(); !slices.Equal(got, []string{"tools[999]"}) {
			t.Errorf("dropped = %v, want [tools[999]]", got)
		}
	})

	t.Run("DropReject returns error with dropped paths", func(t *testing.T) {
		req := responsesWith(t, "grok-4.6", `"tools":[`+strings.Join(numberedTools(1002), ",")+`]`)
		req.DropPolicy = llm.DropReject
		_, _, _, err := buildRequest(req, false)
		e, ok := err.(*llm.Error)
		if !ok || e.Code != llm.CodeUnsupported || !slices.Equal(e.Dropped, []string{"tools[1000]", "tools[1001]"}) {
			t.Errorf("err = %v, want unsupported naming tools[1000] and tools[1001]", err)
		}
	})

	t.Run("injectSearch sees cut list and does not add dropped x_search to allowed_tools", func(t *testing.T) {
		list := append(numberedTools(1000), `{"type":"x_search"}`)
		req, err := openairesponses.ParseRequest([]byte(`{"model":"grok-4.6","input":[],"tools":[` + strings.Join(list, ",") + `],"tool_choice":{"type":"allowed_tools","mode":"auto","tools":[{"type":"function","name":"t0"}]}}`))
		if err != nil {
			t.Fatal(err)
		}
		raw, tr, _, err := buildRequest(req, true)
		if err != nil {
			t.Fatal(err)
		}
		var m map[string]json.RawMessage
		_ = json.Unmarshal(raw, &m)
		tools := toolsOf(t, raw)
		if len(tools) != 1000 {
			t.Fatalf("tools = %d, want 1000", len(tools))
		}
		sameJSON(t, "tool_choice", m["tool_choice"], `{"type":"allowed_tools","mode":"auto","tools":[{"type":"function","name":"t0"}]}`)
		if got := tr.DroppedPaths(); !slices.Equal(got, []string{"tools[1000]"}) {
			t.Errorf("dropped = %v, want [tools[1000]]", got)
		}
	})
}
