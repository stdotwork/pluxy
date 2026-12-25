package main

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/stdotwork/pluxy/internal/jsonscan"
	"github.com/stdotwork/pluxy/sdk"
	"github.com/stdotwork/pluxy/sdk/llm"
)

//go:embed client_models.json
var clientModelsJSON []byte

var clientTemplates = sync.OnceValue(func() map[string]map[string]json.RawMessage {
	list, _ := jsonscan.FieldValue(jsonscan.AppendMembers(nil, clientModelsJSON), "models")
	models, _ := jsonscan.Array(list)
	out := make(map[string]map[string]json.RawMessage, len(models))
	for _, model := range models {
		fields := jsonscan.AppendMembers(nil, model)
		template := make(map[string]json.RawMessage, len(fields))
		for _, field := range fields {
			name, _ := jsonscan.Unquote(field.Key)
			template[name] = field.Value
		}
		slug, _ := jsonscan.Unquote(template["slug"])
		out[slug] = template
	}
	return out
})

func clientModels(call sdk.Call, out *sdk.Stream) error {
	body, err := buildClientModels(call.Request.Native.Body)
	if err != nil {
		return err
	}
	if err := out.StartBody("codex.models", "application/json; charset=utf-8"); err != nil {
		return err
	}
	if err := out.Body(string(body)); err != nil {
		return err
	}
	return out.Finish(llm.Finish{Reason: llm.FinishStop}, nil)
}

func buildClientModels(body []byte) ([]byte, error) {
	var wire struct {
		Version string `json:"client_version"`
		Models  []struct {
			Name        string          `json:"name"`
			Upstream    string          `json:"upstream"`
			DisplayName string          `json:"display_name"`
			NonCodex    bool            `json:"non_codex"`
			Entry       json.RawMessage `json:"entry"`
		} `json:"models"`
	}
	if err := json.Unmarshal(body, &wire); err != nil {
		return nil, &llm.Error{Code: llm.CodeInvalidRequest, Scope: llm.ScopeRequest, Message: "invalid Codex catalog request"}
	}
	codexClients.note(wire.Version)
	entries := make([]map[string]json.RawMessage, 0, len(wire.Models))
	templates := clientTemplates()
	publicNames := make(map[string]string, len(wire.Models))
	for _, n := range wire.Models {
		if _, ok := publicNames[n.Upstream]; !ok {
			publicNames[n.Upstream] = n.Name
		}
	}
	for _, n := range wire.Models {
		var m map[string]json.RawMessage
		if json.Unmarshal(n.Entry, &m) != nil || m == nil {
			template, ok := templates[n.Upstream]
			if !ok {
				continue
			}
			m = make(map[string]json.RawMessage, len(template))
			for k, v := range template {
				m[k] = v
			}
			delete(m, "cpa_capabilities")
		}
		mirrorInstructions(m)
		m["slug"], _ = json.Marshal(n.Name)
		renameUpgrade(m, publicNames)
		if n.DisplayName != "" {
			m["display_name"], _ = json.Marshal(n.DisplayName)
		}
		filterClientReasoning(m, wire.Version)
		if n.NonCodex {
			for k, v := range map[string]json.RawMessage{
				"prefer_websockets": raw(false), "service_tiers": raw([]any{}),
				"tool_mode": raw("direct"), "use_responses_lite": raw(false),
				"supports_reasoning_effort_updates": raw(false), "upgrade": raw(nil), "availability_nux": raw(nil), "supports_search_tool": raw(false),
			} {
				m[k] = v
			}
			if _, ok := m["supports_image_detail_original"]; ok {
				m["supports_image_detail_original"] = raw(false)
			}
		}
		entries = append(entries, m)
	}
	slices.SortStableFunc(entries, func(a, b map[string]json.RawMessage) int {
		var x, y int
		_ = json.Unmarshal(a["priority"], &x)
		_ = json.Unmarshal(b["priority"], &y)
		if x < y {
			return -1
		}
		if x > y {
			return 1
		}
		return 0
	})
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(map[string]any{"models": entries}); err != nil {
		return nil, err
	}
	return bytes.TrimSpace(buf.Bytes()), nil
}

// Codex 0.140 and older cannot read a list whose models lack base_instructions.
func mirrorInstructions(m map[string]json.RawMessage) {
	if _, ok := m["base_instructions"]; ok {
		return
	}
	var messages map[string]json.RawMessage
	if json.Unmarshal(m["model_messages"], &messages) != nil {
		return
	}
	if template := messages["instructions_template"]; len(template) > 0 && template[0] == '"' {
		m["base_instructions"] = template
	}
}

func renameUpgrade(m map[string]json.RawMessage, publicNames map[string]string) {
	var upgrade map[string]json.RawMessage
	if json.Unmarshal(m["upgrade"], &upgrade) != nil || upgrade == nil {
		return
	}
	var target string
	_ = json.Unmarshal(upgrade["model"], &target)
	public, ok := publicNames[target]
	if !ok {
		m["upgrade"] = raw(nil)
		return
	}
	upgrade["model"], _ = json.Marshal(public)
	m["upgrade"], _ = json.Marshal(upgrade)
}

func filterClientReasoning(m map[string]json.RawMessage, version string) {
	var levels []map[string]json.RawMessage
	if json.Unmarshal(m["supported_reasoning_levels"], &levels) != nil {
		return
	}
	allowed := map[string]bool{"none": true, "minimal": true, "low": true, "medium": true, "high": true, "xhigh": true}
	if extendedClientReasoning(version) {
		allowed["max"], allowed["ultra"] = true, true
	}
	kept := make([]map[string]json.RawMessage, 0, len(levels))
	present := map[string]bool{}
	for _, l := range levels {
		var effort string
		_ = json.Unmarshal(l["effort"], &effort)
		effort = strings.ToLower(strings.TrimSpace(effort))
		if !allowed[effort] {
			continue
		}
		l["effort"], _ = json.Marshal(effort)
		present[effort] = true
		kept = append(kept, l)
	}
	m["supported_reasoning_levels"], _ = json.Marshal(kept)
	if len(kept) == 0 {
		delete(m, "default_reasoning_level")
		return
	}
	var def string
	_ = json.Unmarshal(m["default_reasoning_level"], &def)
	def = strings.ToLower(strings.TrimSpace(def))
	if !present[def] {
		_ = json.Unmarshal(kept[0]["effort"], &def)
	}
	m["default_reasoning_level"], _ = json.Marshal(def)
}

func extendedClientReasoning(version string) bool {
	v := strings.TrimPrefix(strings.TrimPrefix(strings.TrimSpace(version), "v"), "V")
	if i := strings.IndexAny(v, "-+"); i >= 0 {
		v = v[:i]
	}
	var parts []int64
	for _, p := range strings.Split(v, ".") {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		n, err := strconv.ParseInt(p, 10, 64)
		if err != nil || n < 0 {
			return true
		}
		parts = append(parts, n)
	}
	if len(parts) == 0 {
		return true
	}
	for i, n := range []int64{0, 144, 0} {
		var actual int64
		if i < len(parts) {
			actual = parts[i]
		}
		if actual != n {
			return actual > n
		}
	}
	return true
}

type catalogEntry struct {
	tiers     []string
	verbosity bool
}

func catalogEntryOf(accountID, model string) catalogEntry {
	var e catalogEntry
	var tiers []struct {
		ID string `json:"id"`
	}
	if v, ok := shapeField(accountID, model, "service_tiers"); ok && json.Unmarshal(v, &tiers) == nil {
		for _, t := range tiers {
			e.tiers = append(e.tiers, t.ID)
		}
	}
	if v, ok := shapeField(accountID, model, "support_verbosity"); ok {
		_ = json.Unmarshal(v, &e.verbosity)
	}
	return e
}

func narrowToModel(accountID string, r llm.Request) (llm.Request, []llm.Loss) {
	e := catalogEntryOf(accountID, r.Model)
	var losses []llm.Loss
	if t := r.Options.ServiceTier; t != "" && !slices.Contains(e.tiers, llm.CanonicalServiceTier(t)) {
		r.Options.ServiceTier = ""
		if t != llm.ServiceTierAuto && t != llm.ServiceTierDefault {
			losses = append(losses, llm.Loss{Kind: llm.LossDropped, Path: llm.ServiceTierPath(r),
				Detail: "the Codex catalog lists no " + strconv.Quote(t) + " service tier for " + r.Model})
		}
	}
	if r.Options.Verbosity != "" && !e.verbosity {
		losses = append(losses, llm.Loss{Kind: llm.LossDropped, Path: llm.VerbosityPath(r),
			Detail: "the Codex catalog lists no verbosity for " + r.Model})
		r.Options.Verbosity = ""
	}
	return r, losses
}
