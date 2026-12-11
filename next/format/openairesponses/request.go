package openairesponses

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/stdotwork/pluxy/next/format/internal/rawjson"
	"github.com/stdotwork/pluxy/next/format/internal/responsesinput"
	"github.com/stdotwork/pluxy/next/internal/jsonscan"
	"github.com/stdotwork/pluxy/next/llm"
)

const format = llm.FormatOpenAIResponses

var Headers = []string{
	"session-id", "thread-id", "x-codex-window-id", "x-codex-turn-metadata", "x-codex-turn-state",
	"x-codex-beta-features", "x-client-request-id", "version", "originator", "user-agent",
	"x-openai-internal-codex-responses-lite", "x-openai-subagent", "x-codex-parent-thread-id", "x-codex-exclude",
	"x-codex-exclude-stream-fields",
}

func LiteRequest(headers map[string]string, m map[string]json.RawMessage) bool {
	if strings.EqualFold(strings.TrimSpace(headers["x-openai-internal-codex-responses-lite"]), "true") {
		return true
	}
	var meta struct {
		Lite json.RawMessage `json:"ws_request_header_x_openai_internal_codex_responses_lite"`
	}
	if json.Unmarshal(m["client_metadata"], &meta) != nil {
		return false
	}
	var s string
	return string(meta.Lite) == "true" || json.Unmarshal(meta.Lite, &s) == nil && strings.EqualFold(strings.TrimSpace(s), "true")
}

func invalid(msg string, args ...any) *llm.Error {
	return &llm.Error{Code: llm.CodeInvalidRequest, Message: fmt.Sprintf(msg, args...), Scope: llm.ScopeRequest}
}

type request struct {
	Model             string            `json:"model"`
	Input             json.RawMessage   `json:"input"`
	Instructions      *string           `json:"instructions"`
	Stream            bool              `json:"stream"`
	MaxOutputTokens   *int              `json:"max_output_tokens"`
	Temperature       *float64          `json:"temperature"`
	TopP              *float64          `json:"top_p"`
	ParallelToolCalls *bool             `json:"parallel_tool_calls"`
	Tools             []json.RawMessage `json:"tools"`
}

var requestFields = []string{"model", "input", "instructions", "stream", "max_output_tokens", "temperature", "top_p",
	"parallel_tool_calls", "tools", "tool_choice", "text", "reasoning"}

func ParseRequest(body []byte) (llm.Request, error) {
	body = ReplayOwnItems(body)
	var in request
	if err := json.Unmarshal(body, &in); err != nil {
		return llm.Request{}, invalid("request body is not valid JSON: %v", err)
	}
	if in.Model == "" {
		return llm.Request{}, invalid("model is required")
	}
	top := rawjson.Object(body)
	req := llm.Request{
		Model:  in.Model,
		Stream: in.Stream,
		Native: &llm.Native{Format: format, Body: append(json.RawMessage(nil), body...)},
		Options: llm.Options{
			MaxOutputTokens:   in.MaxOutputTokens,
			Temperature:       in.Temperature,
			TopP:              in.TopP,
			ParallelToolCalls: in.ParallelToolCalls,
		},
	}
	nested := map[string]json.RawMessage{}
	if raw, ok := top["tool_choice"]; ok {
		if tc := parseToolChoice(raw); tc != nil {
			req.Options.ToolChoice = tc
		} else {
			nested["tool_choice"] = raw
		}
	}
	if raw, ok := top["text"]; ok {
		m := rawjson.Object(raw)
		verbosity, hasVerbosity := rawjson.Text(m["verbosity"])
		if hasVerbosity {
			req.Options.Verbosity = verbosity
		}
		if rf := parseTextFormat(m["format"]); rf != nil {
			req.Options.ResponseFormat = rf
			rest := rawjson.Object(rawjson.Rest(m, "format", "verbosity"))
			if !hasVerbosity {
				rest = rawjson.Object(rawjson.Rest(m, "format"))
			}
			if f := rawjson.Rest(rawjson.Object(m["format"]), "type", "name", "description", "schema", "strict"); f != nil {
				if rest == nil {
					rest = map[string]json.RawMessage{}
				}
				rest["format"] = f
			}
			nested["text"] = rawjson.Encode(rest)
		} else if hasVerbosity {
			nested["text"] = rawjson.Rest(m, "verbosity")
		} else {
			nested["text"] = raw
		}
	}
	if raw, ok := top["reasoning"]; ok {
		m := rawjson.Object(raw)
		var effort string
		if json.Unmarshal(m["effort"], &effort) == nil && effort != "" {
			req.Options.ReasoningEffort = effort
			nested["reasoning"] = rawjson.Rest(m, "effort")
		} else if !bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
			nested["reasoning"] = raw
		}
	}
	modelled := requestFields
	if tier, ok := rawjson.Text(top["service_tier"]); ok {
		req.Options.ServiceTier = tier
		modelled = rawjson.With(modelled, "service_tier")
	}
	req.Origin = rawjson.Origin(format, "", top, modelled, nested)

	for i, raw := range in.Tools {
		req.Tools = append(req.Tools, parseTool(raw, fmt.Sprintf("tools[%d]", i)))
	}
	if in.Instructions != nil && *in.Instructions != "" {
		req.Items = append(req.Items, llm.Item{Type: llm.ItemTypeMessage, Role: llm.RoleSystem, TextContent: true,
			Content: []llm.Part{{Type: llm.PartText, Text: *in.Instructions}}, Origin: &llm.Origin{Format: format, Path: "instructions"}})
	}
	if len(in.Input) == 0 || bytes.Equal(in.Input, []byte("null")) {
		return req, nil
	}
	var s string
	if json.Unmarshal(in.Input, &s) == nil {
		req.Items = append(req.Items, llm.Item{Type: llm.ItemTypeMessage, Role: llm.RoleUser, TextContent: true,
			Content: []llm.Part{{Type: llm.PartText, Text: s}}, Origin: &llm.Origin{Format: format, Path: "input"}})
		return req, nil
	}
	var items []json.RawMessage
	err := json.Unmarshal(in.Input, &items)
	if err != nil {
		return llm.Request{}, invalid("input must be a string or a list of items")
	}
	for i, raw := range items {
		it, err := parseItem(raw, fmt.Sprintf("input[%d]", i))
		if err != nil {
			return llm.Request{}, invalid("input[%d]: %v", i, err)
		}
		req.Items = append(req.Items, it)
	}
	return req, nil
}

// ReplayOwnItems returns body with the items pluxy made for an earlier reply, which a client sends
// back in input, made fit for an upstream: each completed image_generation_call becomes a user
// message holding its image as an input_image, and web_search_call items and item references to
// pluxy's items are left out. The other members of body keep their order and bytes. A body that
// holds none, or that is not a JSON object with an input list, is returned as it is.
func ReplayOwnItems(body []byte) []byte {
	if !mayHoldOwnItems(body) {
		return body
	}
	members, ok := jsonscan.Object(body)
	if !ok {
		return body
	}
	var input []byte
	for _, m := range members {
		if inputMember(m.Key) {
			input = m.Value
		}
	}
	var items []json.RawMessage
	if json.Unmarshal(input, &items) != nil {
		return body
	}
	items, changed := replayOwnItems(items)
	if !changed {
		return body
	}
	out, err := withInput(body, items)
	if err != nil {
		return body
	}
	return out
}

func mayHoldOwnItems(raw []byte) bool {
	return bytes.Contains(raw, []byte(ownSearchPrefix)) || bytes.Contains(raw, []byte(ownImagePrefix)) ||
		mayHoldOwnCompaction(raw) || bytes.Contains(raw, []byte(`\u`))
}

const replayedImageBytes = 8 << 20

func replayOwnItems(items []json.RawMessage) ([]json.RawMessage, bool) {
	replayed := make([]json.RawMessage, len(items))
	own := make([]bool, len(items))
	changed := false
	for i, raw := range items {
		replayed[i], own[i] = replayOwnItem(raw)
		changed = changed || own[i]
	}
	if !changed {
		return items, false
	}
	budget := replayedImageBytes
	for i := len(items) - 1; i >= 0; i-- {
		if replayed[i] == nil {
			continue
		}
		if budget -= len(replayed[i]); budget < 0 {
			replayed[i] = nil
		}
	}
	out := make([]json.RawMessage, 0, len(items))
	var waiting []json.RawMessage
	for i, raw := range items {
		if own[i] {
			if replayed[i] != nil {
				waiting = append(waiting, replayed[i])
			}
			continue
		}
		if len(waiting) > 0 && !partOfToolCall(raw) {
			out, waiting = append(out, waiting...), nil
		}
		out = append(out, raw)
	}
	return append(out, waiting...), true
}

func partOfToolCall(raw json.RawMessage) bool {
	var item struct {
		Type string `json:"type"`
	}
	_ = json.Unmarshal(raw, &item)
	switch item.Type {
	case "function_call", "custom_tool_call", "local_shell_call", "shell_call", "computer_call", "apply_patch_call":
		return true
	}
	return strings.HasSuffix(item.Type, "_call_output")
}

func replayOwnItem(raw json.RawMessage) (json.RawMessage, bool) {
	if msg, ok := replayCompaction(raw); ok {
		return msg, true
	}
	var item struct {
		Type string `json:"type"`
		ID   string `json:"id"`
	}
	if json.Unmarshal(raw, &item) != nil {
		return nil, false
	}
	switch item.Type {
	case itemWebSearch:
		return nil, strings.HasPrefix(item.ID, ownSearchPrefix)
	case "item_reference":
		return nil, strings.HasPrefix(item.ID, ownSearchPrefix) || strings.HasPrefix(item.ID, ownImagePrefix)
	case itemImageGeneration:
		if !strings.HasPrefix(item.ID, ownImagePrefix) {
			return nil, false
		}
		var image struct {
			Status       string `json:"status"`
			Result       string `json:"result"`
			OutputFormat string `json:"output_format"`
		}
		if json.Unmarshal(raw, &image) != nil {
			return nil, true
		}
		mediaType, ok := ownImageMediaTypes[cmp.Or(image.OutputFormat, "png")]
		if image.Status != "completed" || image.Result == "" || !ok || !llm.Base64Valid(image.Result) {
			return nil, true
		}
		type inputImage struct {
			Type     string `json:"type"`
			ImageURL string `json:"image_url"`
			Detail   string `json:"detail"`
		}
		msg, _ := json.Marshal(struct {
			Type    string       `json:"type"`
			Role    string       `json:"role"`
			Content []inputImage `json:"content"`
		}{"message", llm.RoleUser, []inputImage{{"input_image", "data:" + mediaType + ";base64," + image.Result, "auto"}}})
		return msg, true
	}
	return nil, false
}

var ownImageMediaTypes = map[string]string{"png": "image/png", "jpeg": "image/jpeg", "webp": "image/webp", "gif": "image/gif"}

func inputMember(key []byte) bool {
	k, _ := jsonscan.Unquote(key)
	return strings.EqualFold(k, "input")
}

func withInput(body []byte, items []json.RawMessage) (json.RawMessage, error) {
	members, ok := jsonscan.Object(body)
	if !ok {
		return nil, errors.New("not a JSON object")
	}
	size := len(body)
	for _, it := range items {
		size += len(it) + 1
	}
	input := make([]byte, 0, size)
	input = append(input, '[')
	for i, it := range items {
		if i > 0 {
			input = append(input, ',')
		}
		input = append(input, it...)
	}
	input = append(input, ']')
	out := make([]byte, 0, size+len(input))
	out = append(out, '{')
	for i, m := range members {
		if i > 0 {
			out = append(out, ',')
		}
		out = append(append(out, m.Key...), ':')
		if inputMember(m.Key) {
			out = append(out, input...)
		} else {
			out = append(out, m.Value...)
		}
	}
	return append(out, '}'), nil
}

func parseTool(raw json.RawMessage, path string) llm.Tool {
	var t struct {
		Type        string          `json:"type"`
		Name        string          `json:"name"`
		Description string          `json:"description"`
		Parameters  json.RawMessage `json:"parameters"`
		Strict      *bool           `json:"strict"`
	}
	err := json.Unmarshal(raw, &t)
	if err == nil && (t.Type == "web_search" || strings.HasPrefix(t.Type, "web_search_preview")) {
		var w struct {
			ExternalWebAccess *bool             `json:"external_web_access"`
			MaxUses           *int              `json:"max_uses"`
			UserLocation      *llm.UserLocation `json:"user_location"`
			Filters           *struct {
				AllowedDomains []string `json:"allowed_domains"`
				BlockedDomains []string `json:"blocked_domains"`
			} `json:"filters"`
		}
		_ = json.Unmarshal(raw, &w)
		ws := &llm.WebSearchTool{
			MaxUses:      w.MaxUses,
			UserLocation: w.UserLocation,
			Disabled:     w.ExternalWebAccess != nil && !*w.ExternalWebAccess,
		}
		if s, ok := rawjson.Text(rawjson.Object(raw)["search_context_size"]); ok {
			ws.SearchContextSize = s
		}
		if w.Filters != nil {
			if len(w.Filters.AllowedDomains) > 0 {
				ws.AllowedDomains = w.Filters.AllowedDomains
			}
			if len(w.Filters.BlockedDomains) > 0 {
				ws.BlockedDomains = w.Filters.BlockedDomains
			}
		}
		return llm.Tool{
			Type:      llm.ToolWebSearch,
			Name:      t.Name,
			WebSearch: ws,
			Origin:    &llm.Origin{Format: format, Path: path, Raw: append(json.RawMessage(nil), raw...)},
		}
	}
	if err == nil && t.Type == "code_interpreter" {
		return llm.Tool{
			Type:   llm.ToolCodeExecution,
			Origin: &llm.Origin{Format: format, Path: path, Raw: append(json.RawMessage(nil), raw...)},
		}
	}
	if err != nil || t.Type != "function" || t.Name == "" {
		return llm.Tool{Type: llm.ToolNative, Origin: &llm.Origin{Format: format, Path: path, Raw: append(json.RawMessage(nil), raw...)}}
	}
	return llm.Tool{Name: t.Name, Description: t.Description, Parameters: t.Parameters, Strict: t.Strict,
		Origin: rawjson.Origin(format, path, rawjson.Object(raw), []string{"type", "name", "description", "parameters", "strict"}, nil)}
}

func parseToolChoice(raw json.RawMessage) *llm.ToolChoice {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		switch s {
		case llm.ToolChoiceAuto, llm.ToolChoiceNone, llm.ToolChoiceRequired:
			return &llm.ToolChoice{Mode: s}
		}
		return nil
	}
	var o struct {
		Type  string                 `json:"type"`
		Name  string                 `json:"name"`
		Mode  string                 `json:"mode"`
		Tools []responsesAllowedTool `json:"tools"`
	}
	if json.Unmarshal(raw, &o) != nil {
		return nil
	}
	if o.Type == "allowed_tools" {
		return allowedToolChoice(o.Mode, o.Tools)
	}
	if o.Type == "code_interpreter" && len(rawjson.Object(raw)) == 1 {
		return &llm.ToolChoice{Mode: llm.ToolChoiceCodeExecution}
	}
	if o.Type == "function" && o.Name != "" && len(rawjson.Object(raw)) == 2 {
		return &llm.ToolChoice{Mode: llm.ToolChoiceTool, Name: o.Name}
	}
	return nil
}

type responsesAllowedTool struct {
	Type      string `json:"type"`
	Name      string `json:"name"`
	Namespace string `json:"namespace"`
	Function  struct {
		Name string `json:"name"`
	} `json:"function"`
}

func allowedToolChoice(mode string, tools []responsesAllowedTool) *llm.ToolChoice {
	if len(tools) == 0 || (mode != llm.ToolChoiceAuto && mode != llm.ToolChoiceRequired) {
		return nil
	}
	names := make([]string, 0, len(tools))
	for _, t := range tools {
		name := t.Name
		if name == "" {
			name = t.Function.Name
		}
		if t.Type != "function" || name == "" || t.Namespace != "" {
			return nil
		}
		names = append(names, name)
	}
	return &llm.ToolChoice{Mode: mode, Allowed: names}
}

func parseTextFormat(raw json.RawMessage) *llm.ResponseFormat {
	var f struct {
		Type        string          `json:"type"`
		Name        string          `json:"name"`
		Description string          `json:"description"`
		Schema      json.RawMessage `json:"schema"`
		Strict      *bool           `json:"strict"`
	}
	if len(raw) == 0 || json.Unmarshal(raw, &f) != nil {
		return nil
	}
	switch f.Type {
	case llm.ResponseFormatText, llm.ResponseFormatJSONObject:
		return &llm.ResponseFormat{Type: f.Type}
	case llm.ResponseFormatJSONSchema:
		return &llm.ResponseFormat{Type: f.Type, Name: f.Name, Description: f.Description, Schema: f.Schema, Strict: f.Strict}
	}
	return nil
}

var itemBookkeeping = []string{"type", "id", "status"}

func parseItem(raw json.RawMessage, path string) (llm.Item, error) {
	m := rawjson.Object(raw)
	if m == nil {
		return llm.Item{}, fmt.Errorf("item must be an object")
	}
	var head struct {
		Type string `json:"type"`
		Role string `json:"role"`
		ID   string `json:"id"`
	}
	_ = json.Unmarshal(raw, &head)
	if head.Type == "" && head.Role != "" {
		head.Type = "message"
	}
	switch head.Type {
	case "message":
		switch head.Role {
		case llm.RoleSystem, llm.RoleDeveloper, llm.RoleUser, llm.RoleAssistant:
		default:
			return llm.Item{}, fmt.Errorf("unsupported role %q", head.Role)
		}
		parts, textContent, err := responsesinput.Content(m["content"], path+".content")
		if err != nil {
			return llm.Item{}, err
		}
		return llm.Item{Type: llm.ItemTypeMessage, ID: head.ID, Role: head.Role, Content: parts, TextContent: textContent,
			Origin: rawjson.Origin(format, path, m, append([]string{"role", "content"}, itemBookkeeping...), nil)}, nil
	case "agent_message":
		parts, textContent, err := parseAgentMessageContent(m["content"], path+".content")
		if err != nil {
			return llm.Item{}, err
		}
		return llm.Item{Type: llm.ItemTypeMessage, ID: head.ID, Role: llm.RoleUser, Content: parts, TextContent: textContent,
			Origin: &llm.Origin{Format: format, Path: path, Raw: append(json.RawMessage(nil), raw...)}}, nil
	case "function_call":
		var c struct {
			CallID    string `json:"call_id"`
			Name      string `json:"name"`
			Arguments string `json:"arguments"`
		}
		if err := json.Unmarshal(raw, &c); err != nil {
			return llm.Item{}, err
		}
		return llm.Item{Type: llm.ItemTypeToolCall, ID: head.ID, CallID: c.CallID, Name: c.Name, Arguments: c.Arguments,
			Origin: rawjson.Origin(format, path, m, append([]string{"call_id", "name", "arguments"}, itemBookkeeping...), nil)}, nil
	case "function_call_output":
		var o struct {
			CallID string `json:"call_id"`
		}
		if err := json.Unmarshal(raw, &o); err != nil {
			return llm.Item{}, err
		}
		it := llm.Item{Type: llm.ItemTypeToolResult, ID: head.ID, CallID: o.CallID}
		modelled := append([]string{"call_id"}, itemBookkeeping...)
		if responsesinput.ToolOutput(&it, m["output"], path) {
			modelled = append(modelled, "output")
		}
		it.Origin = rawjson.Origin(format, path, m, modelled, nil)
		return it, nil
	case "reasoning":
		var r struct {
			Summary []struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"summary"`
		}
		if err := json.Unmarshal(raw, &r); err != nil {
			return llm.Item{}, err
		}
		var text strings.Builder
		for _, s := range r.Summary {
			if s.Type == "summary_text" {
				text.WriteString(s.Text)
			}
		}
		return llm.Item{Type: llm.ItemTypeReasoning, ID: head.ID, Text: text.String(),
			Origin: rawjson.Origin(format, path, m, append([]string{"summary"}, itemBookkeeping...), nil)}, nil
	}
	return llm.Item{Type: llm.ItemTypeNative, ID: head.ID, Origin: &llm.Origin{Format: format, Path: path, Raw: append(json.RawMessage(nil), raw...)}}, nil
}

func parseAgentMessageContent(raw json.RawMessage, path string) ([]llm.Part, bool, error) {
	if len(raw) == 0 || bytes.Equal(raw, []byte("null")) {
		return nil, false, nil
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return []llm.Part{{Type: llm.PartText, Text: s}}, true, nil
	}
	var rawParts []json.RawMessage
	if err := json.Unmarshal(raw, &rawParts); err != nil {
		return nil, false, fmt.Errorf("content must be a string or a list of parts")
	}
	parts := make([]llm.Part, 0, len(rawParts))
	for i, rp := range rawParts {
		pp := fmt.Sprintf("%s[%d]", path, i)
		m := rawjson.Object(rp)
		var p struct {
			Type             string `json:"type"`
			Text             string `json:"text"`
			EncryptedContent string `json:"encrypted_content"`
		}
		if m == nil || json.Unmarshal(rp, &p) != nil {
			return nil, false, fmt.Errorf("content[%d] must be an object", i)
		}
		switch p.Type {
		case "input_text":
			parts = append(parts, llm.Part{Type: llm.PartText, Text: p.Text,
				Origin: rawjson.Origin(format, pp, m, []string{"type", "text"}, nil)})
		case "encrypted_content":
			parts = append(parts, llm.Part{Type: llm.PartText, Text: p.EncryptedContent,
				Origin: rawjson.Origin(format, pp, m, []string{"type", "encrypted_content"}, nil)})
		default:
			return nil, false, fmt.Errorf("content[%d]: unsupported part type %q", i, p.Type)
		}
	}
	return parts, false, nil
}
