package geminigenerate

import (
	"encoding/json"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"github.com/stdotwork/pluxy/sdk/format/internal/rawjson"
	"github.com/stdotwork/pluxy/sdk/llm"
)

const toolURLContext = "url_context"

var chatModalities = map[string]string{"text": "TEXT", "image": "IMAGE", "audio": "AUDIO"}

func chatFields(o *llm.Origin) map[string]json.RawMessage {
	if o == nil || o.Format != llm.FormatOpenAIChat {
		return nil
	}
	return rawjson.Object(o.Raw)
}

func (e *encoder) chatOptions(req llm.Request, opts EncodeOptions, gen, out map[string]any) *llm.Origin {
	rest := chatFields(req.Origin)
	if rest == nil {
		return req.Origin
	}
	if k, ok := wholeJSONNumber(rest["top_k"]); ok {
		gen["topK"] = k
		delete(rest, "top_k")
	}
	e.modalities(rest, gen)
	e.imageConfig(rest, gen)
	e.googleExtras(req, rest, gen, out)
	e.clientGeneration(req, opts, rest, gen)
	return &llm.Origin{Format: req.Origin.Format, Path: req.Origin.Path, Raw: rawjson.Encode(rest)}
}

func wholeJSONNumber(raw json.RawMessage) (int, bool) {
	var n *int
	if json.Unmarshal(raw, &n) != nil || n == nil {
		return 0, false
	}
	return *n, true
}

func (e *encoder) modalities(rest map[string]json.RawMessage, gen map[string]any) {
	var asked []string
	if json.Unmarshal(rest["modalities"], &asked) != nil {
		return
	}
	var sent []string
	var unknown []int
	for i, m := range asked {
		if v, ok := chatModalities[strings.ToLower(m)]; ok {
			sent = append(sent, v)
		} else {
			unknown = append(unknown, i)
		}
	}
	if len(sent) == 0 {
		return
	}
	for _, i := range unknown {
		e.lose(llm.LossDropped, fmt.Sprintf("modalities[%d]", i), "GenerateContent has no such response modality")
	}
	gen["responseModalities"] = sent
	delete(rest, "modalities")
}

func (e *encoder) imageConfig(rest map[string]json.RawMessage, gen map[string]any) {
	fields := rawjson.Object(rest["image_config"])
	cfg := map[string]any{}
	for from, to := range map[string]string{"aspect_ratio": "aspectRatio", "image_size": "imageSize"} {
		if v, ok := rawjson.Text(fields[from]); ok {
			cfg[to] = v
			delete(fields, from)
		}
	}
	if len(cfg) == 0 {
		return
	}
	gen["imageConfig"] = cfg
	e.loseMembers("image_config", fields)
	delete(rest, "image_config")
}

func (e *encoder) loseMembers(path string, m map[string]json.RawMessage) {
	for _, k := range slices.Sorted(maps.Keys(m)) {
		e.lose(llm.LossDropped, rawjson.Join(path, k), "no place for it in "+format)
	}
}

type googleExtra struct {
	path   string
	fields map[string]json.RawMessage
}

func googleExtraObjects(rest map[string]json.RawMessage) []googleExtra {
	var out []googleExtra
	if g := rawjson.Object(rawjson.Object(rest["extra_body"])["google"]); g != nil {
		out = append(out, googleExtra{"extra_body.google", g})
	}
	if g := rawjson.Object(rest["google"]); g != nil {
		out = append(out, googleExtra{"google", g})
	}
	return out
}

func eitherKey(m map[string]json.RawMessage, snake string) (string, json.RawMessage) {
	if v, ok := m[snake]; ok {
		return snake, v
	}
	c := snakeToCamel(snake)
	return c, m[c]
}

func (e *encoder) googleExtras(req llm.Request, rest map[string]json.RawMessage, gen, out map[string]any) {
	found := googleExtraObjects(rest)
	consumed := make([]bool, len(found))
	for i, g := range found {
		key, raw := eitherKey(g.fields, "cached_content")
		if name, ok := rawjson.Text(raw); ok && out["cachedContent"] == nil {
			out["cachedContent"] = name
			delete(g.fields, key)
			consumed[i] = true
		}
		key, raw = eitherKey(g.fields, "thinking_config")
		if tc := rawjson.Object(raw); tc != nil && gen["thinkingConfig"] == nil {
			cfg, left := e.googleThinking(req.Model, rawjson.Join(g.path, key), tc)
			if len(cfg) > 0 {
				gen["thinkingConfig"] = cfg
			}
			if len(left) < len(tc) {
				e.loseMembers(rawjson.Join(g.path, key), left)
				delete(g.fields, key)
				consumed[i] = true
			}
		}
	}
	for i, g := range found {
		if !consumed[i] {
			continue
		}
		e.loseMembers(g.path, g.fields)
		if g.path == "google" {
			delete(rest, "google")
			continue
		}
		extra := rawjson.Object(rest["extra_body"])
		delete(extra, "google")
		e.loseMembers("extra_body", extra)
		delete(rest, "extra_body")
	}
}

func (e *encoder) googleThinking(model, path string, tc map[string]json.RawMessage) (map[string]any, map[string]json.RawMessage) {
	left := maps.Clone(tc)
	cfg := map[string]any{}
	includeKey, raw := eitherKey(tc, "include_thoughts")
	var include *bool
	if json.Unmarshal(raw, &include) == nil && include != nil {
		cfg["includeThoughts"] = *include
		delete(left, includeKey)
	}
	budgetKey, raw := eitherKey(tc, "thinking_budget")
	budget, hasBudget := wholeJSONNumber(raw)
	levelKey, raw := eitherKey(tc, "thinking_level")
	level, hasLevel := rawjson.Text(raw)

	levels, _, _, _, known := ThinkingOf(model)
	if !known {
		if hasBudget {
			cfg["thinkingBudget"] = budget
			delete(left, budgetKey)
		}
		if hasLevel {
			cfg["thinkingLevel"] = level
			delete(left, levelKey)
		}
		return cfg, left
	}
	if !hasBudget && !hasLevel {
		return cfg, left
	}
	useLevel := hasLevel && (levels != nil || !hasBudget)
	effort, key := level, levelKey
	if !useLevel {
		effort, key = strconv.Itoa(budget), budgetKey
		if budget == -1 {
			effort = "auto"
		}
	}
	seed, err := json.Marshal(map[string]any{"generationConfig": map[string]any{"thinkingConfig": cfg}})
	if err != nil {
		return cfg, left
	}
	body, losses, applied, err := ApplyEffortReport(seed, model, effort)
	if err != nil || !applied {
		return cfg, left
	}
	for _, l := range losses {
		e.losses = llm.AddLoss(e.losses, l)
	}
	switch {
	case useLevel && levels == nil:
		e.lose(llm.LossApproximated, rawjson.Join(path, key), model+" takes a thinking budget, not a level")
	case !useLevel && levels != nil && budget != -1:
		e.lose(llm.LossApproximated, rawjson.Join(path, key), model+" takes a thinking level, not a budget")
	}
	delete(left, key)
	if hasLevel && hasBudget {
		other := budgetKey
		if !useLevel {
			other = levelKey
		}
		e.lose(llm.LossDropped, rawjson.Join(path, other), "GenerateContent takes a thinking level or a thinking budget, not both")
		delete(left, other)
	}
	var sent struct {
		GenerationConfig struct {
			ThinkingConfig map[string]any `json:"thinkingConfig"`
		} `json:"generationConfig"`
	}
	if json.Unmarshal(body, &sent) != nil {
		return cfg, left
	}
	return sent.GenerationConfig.ThinkingConfig, left
}

func (e *encoder) clientGeneration(req llm.Request, opts EncodeOptions, rest map[string]json.RawMessage, gen map[string]any) {
	client := object(rest["generationConfig"])
	if client == nil {
		return
	}
	delete(rest, "generationConfig")
	const path = "generationConfig"
	overridden := func(key string) {
		e.lose(llm.LossDropped, rawjson.Join(path, key), "the request's own fields set this")
		delete(client, key)
	}
	if rf := req.Options.ResponseFormat; rf != nil {
		var clash []string
		switch rf.Type {
		case llm.ResponseFormatText:
			clash = []string{"responseMimeType", "responseSchema", "responseJsonSchema"}
		case llm.ResponseFormatJSONSchema:
			clash = []string{"responseSchema"}
		}
		for _, k := range clash {
			if v, ok := client[k]; ok && !isNull(v) {
				overridden(k)
			}
		}
	}
	if raw := client["candidateCount"]; !isNull(raw) {
		delete(client, "candidateCount")
		const countPath = path + ".candidateCount"
		var n int32Number
		switch {
		case json.Unmarshal(raw, &n) != nil || n < 1:
			e.lose(llm.LossDropped, countPath, "GenerateContent candidateCount must be a positive integer")
		case req.Options.CandidateCount == 0:
			e.candidateCount(req, opts, int(n), countPath, gen)
		case int(n) != req.Options.CandidateCount:
			overridden("candidateCount")
		}
	}
	if tc := object(client["thinkingConfig"]); tc != nil {
		if own, ok := gen["thinkingConfig"].(map[string]any); ok && (own["thinkingBudget"] != nil || own["thinkingLevel"] != nil) {
			for _, k := range []string{"thinkingBudget", "thinkingLevel"} {
				if _, ok := tc[k]; ok {
					e.lose(llm.LossDropped, path+".thinkingConfig."+k, "the request's own fields set this")
					delete(tc, k)
				}
			}
			client["thinkingConfig"] = rawjson.Encode(tc)
		}
	}
	e.fill(gen, client, path)
}

func (e *encoder) fill(dst map[string]any, src map[string]json.RawMessage, path string) {
	for _, k := range slices.Sorted(maps.Keys(src)) {
		v := src[k]
		if len(v) == 0 || isNull(v) {
			continue
		}
		cur, set := dst[k]
		if !set {
			dst[k] = v
			continue
		}
		if own, ok := cur.(map[string]any); ok {
			if theirs := object(v); theirs != nil {
				e.fill(own, theirs, rawjson.Join(path, k))
				continue
			}
		}
		if !equalsJSON(cur, v) {
			e.lose(llm.LossDropped, rawjson.Join(path, k), "the request's own fields set this")
		}
	}
}

func equalsJSON(value any, raw json.RawMessage) bool {
	b, err := json.Marshal(value)
	if err != nil {
		return false
	}
	var x, y any
	return json.Unmarshal(b, &x) == nil && json.Unmarshal(raw, &y) == nil && reflect.DeepEqual(x, y)
}

func structuredOutput(gen map[string]any) bool {
	mime, ok := gen["responseMimeType"]
	return ok && equalsJSON(mime, json.RawMessage(`"application/json"`))
}

type encodedTool struct {
	llm.Tool
	path   string
	config json.RawMessage
}

func (e *encoder) encodedTools(tools []llm.Tool) []encodedTool {
	out := make([]encodedTool, 0, len(tools))
	for i, t := range tools {
		p := pathOf(t.Origin, fmt.Sprintf("tools[%d]", i))
		if built := e.chatBuiltIns(t, p); built != nil {
			out = append(out, built...)
			continue
		}
		out = append(out, encodedTool{Tool: t, path: p})
	}
	return out
}

func (e *encoder) chatBuiltIns(t llm.Tool, path string) []encodedTool {
	if t.Type != llm.ToolNative {
		return nil
	}
	fields := chatFields(t.Origin)
	if fields == nil {
		return nil
	}
	kind, _ := rawjson.Text(fields["type"])
	var out []encodedTool
	for _, b := range []struct{ key, tool string }{
		{"google_search", llm.ToolWebSearch},
		{"code_execution", llm.ToolCodeExecution},
		{"url_context", toolURLContext},
	} {
		config, present := fields[b.key]
		if !present && kind != b.key {
			continue
		}
		if !present || isNull(config) {
			config = json.RawMessage("{}")
		}
		if rawjson.Object(config) == nil {
			continue
		}
		delete(fields, b.key)
		if kind == b.key {
			delete(fields, "type")
		}
		out = append(out, encodedTool{
			Tool:   llm.Tool{Type: b.tool, Origin: &llm.Origin{Format: llm.FormatOpenAIChat, Path: path}},
			path:   path,
			config: config,
		})
	}
	if out != nil {
		e.loseMembers(path, fields)
	}
	return out
}

func builtInTool(name string, config json.RawMessage) json.RawMessage {
	if config == nil {
		config = json.RawMessage("{}")
	}
	return marshalWith(map[string]any{name: config}, nil)
}

func chatSetsThinking(o *llm.Origin) bool {
	fields := chatFields(o)
	if fields == nil {
		return false
	}
	configs := []map[string]json.RawMessage{object(object(fields["generationConfig"])["thinkingConfig"])}
	for _, g := range googleExtraObjects(fields) {
		_, raw := eitherKey(g.fields, "thinking_config")
		configs = append(configs, object(raw))
	}
	return slices.ContainsFunc(configs, func(tc map[string]json.RawMessage) bool {
		return tc["thinkingBudget"] != nil || tc["thinkingLevel"] != nil
	})
}
