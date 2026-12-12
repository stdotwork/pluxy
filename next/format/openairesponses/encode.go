package openairesponses

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/stdotwork/pluxy/next/format/internal/audioinput"
	mediainput "github.com/stdotwork/pluxy/next/format/internal/media"
	"github.com/stdotwork/pluxy/next/format/internal/models"
	"github.com/stdotwork/pluxy/next/format/internal/rawjson"
	"github.com/stdotwork/pluxy/next/format/internal/textdoc"
	"github.com/stdotwork/pluxy/next/format/internal/videoinput"
	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/wirecase"
)

type encoder struct {
	losses      []llm.Loss
	remoteMedia bool
}

func (e *encoder) lose(kind, path, detail string) {
	e.losses = append(e.losses, llm.Loss{Kind: kind, Path: path, Detail: detail})
}

func (e *encoder) kept(o *llm.Origin) json.RawMessage {
	if o == nil {
		return nil
	}
	if o.Format == format {
		return o.Raw
	}
	e.losses = append(e.losses, rawjson.Losses(o, format)...)
	return nil
}

func toolArguments(args string, o *llm.Origin, path string, e *encoder) string {
	if o != nil && o.Format == format {
		return args
	}
	var m map[string]json.RawMessage
	if json.Unmarshal([]byte(args), &m) == nil && m != nil {
		return args
	}
	if strings.TrimSpace(args) != "" {
		e.lose(llm.LossApproximated, path, "tool arguments that are not a JSON object, sent as {}")
	}
	return "{}"
}

func pathOf(o *llm.Origin, fallback string) string {
	if o != nil && o.Path != "" {
		return o.Path
	}
	return fallback
}

func marshal(v any, raw json.RawMessage) json.RawMessage {
	b, err := json.Marshal(v)
	if err != nil {
		return nil
	}
	return rawjson.Merge(b, raw)
}

type outRequest struct {
	Model             string            `json:"model"`
	Input             []json.RawMessage `json:"input"`
	Stream            bool              `json:"stream"`
	MaxOutputTokens   *int              `json:"max_output_tokens,omitempty"`
	Temperature       *float64          `json:"temperature,omitempty"`
	TopP              *float64          `json:"top_p,omitempty"`
	Tools             []json.RawMessage `json:"tools,omitempty"`
	ToolChoice        any               `json:"tool_choice,omitempty"`
	ParallelToolCalls *bool             `json:"parallel_tool_calls,omitempty"`
	Text              any               `json:"text,omitempty"`
	Reasoning         any               `json:"reasoning,omitempty"`
	ServiceTier       string            `json:"service_tier,omitempty"`
	Include           []json.RawMessage `json:"include,omitempty"`
}

type outFunctionTool struct {
	Type        string          `json:"type"`
	Name        string          `json:"name"`
	Description string          `json:"description,omitempty"`
	Parameters  json.RawMessage `json:"parameters,omitempty"`
	Strict      *bool           `json:"strict,omitempty"`
}

func EncodeRequest(req llm.Request) ([]byte, []llm.Loss, error) {
	return EncodeRequestWith(req, EncodeOptions{})
}

var serviceTiers = []string{"auto", "default", "flex", "scale", "priority", "fast", "ultrafast"}

type EncodeOptions struct {
	ServiceTier, Verbosity bool
	WebSearch              bool
	WebSearchBare          bool
	CodeExecution          bool
	// ReasoningTag names the provider the request goes to, as TagReasoning tags its reasoning.
	// When set, a carried signature with this tag is sent as its blob and any other is not sent;
	// when empty, only OpenAI's encrypted reasoning is sent.
	ReasoningTag string
	// RemoteMedia is set for an upstream that takes an input_video part with a URL and fetches
	// the URL itself.
	RemoteMedia bool
}

func EncodeRequestWith(req llm.Request, opts EncodeOptions) ([]byte, []llm.Loss, error) {
	e := &encoder{remoteMedia: opts.RemoteMedia}
	o := req.Options
	out := outRequest{
		Model:             req.Model,
		Input:             []json.RawMessage{},
		Stream:            req.Stream,
		MaxOutputTokens:   o.MaxOutputTokens,
		Temperature:       o.Temperature,
		TopP:              o.TopP,
		ParallelToolCalls: o.ParallelToolCalls,
	}
	own := req.SourceFormat() == format
	if o.ServiceTier != "" {
		switch {
		case !opts.ServiceTier && !own:
			e.lose(llm.LossDropped, llm.ServiceTierPath(req), llm.ServiceTierUnsent)
		case !own && !slices.Contains(serviceTiers, o.ServiceTier):
			e.lose(llm.LossDropped, llm.ServiceTierPath(req), fmt.Sprintf("Responses lists no %q service tier", o.ServiceTier))
		default:
			out.ServiceTier = o.ServiceTier
		}
	}
	if o.CandidateCount > 1 {
		e.lose(llm.LossDropped, llm.CandidateCountPath(req), "Responses has no candidate count setting")
	}
	if o.TopK != nil {
		e.lose(llm.LossDropped, llm.TopKPath(req), "Responses has no top_k setting")
	}
	if len(o.ResponseModalities) > 0 {
		e.lose(llm.LossDropped, llm.ResponseModalitiesPath(req), "Responses has no response modalities setting")
	}
	if len(o.Stop) > 0 {
		e.lose(llm.LossDropped, "stop", "Responses has no stop sequences")
	}
	if o.ReasoningEffort != "" {
		out.Reasoning = map[string]string{"effort": o.ReasoningEffort}
	}
	if rf := o.ResponseFormat; rf != nil {
		f := map[string]any{"type": rf.Type}
		if rf.Type == llm.ResponseFormatJSONSchema {
			f["name"] = rf.Name
			if rf.Description != "" {
				f["description"] = rf.Description
			}
			if len(rf.Schema) > 0 {
				f["schema"] = rf.Schema
			}
			if rf.Strict != nil {
				f["strict"] = *rf.Strict
			}
		}
		out.Text = map[string]any{"format": f}
	}
	if v := o.Verbosity; v != "" {
		switch {
		case !opts.Verbosity && !own:
			e.lose(llm.LossDropped, llm.VerbosityPath(req), llm.VerbosityUnsent)
		case !own && !slices.Contains(llm.Verbosities, v):
			e.lose(llm.LossDropped, llm.VerbosityPath(req), fmt.Sprintf("Responses lists no %q verbosity", v))
		default:
			text, _ := out.Text.(map[string]any)
			if text == nil {
				text = map[string]any{}
			}
			text["verbosity"] = v
			out.Text = text
		}
	}
	emittedCodeExec := false
	droppedCodeExec := false
	translatedCodeExec := false
	for i, t := range req.Tools {
		p := pathOf(t.Origin, fmt.Sprintf("tools[%d]", i))
		if t.Type == llm.ToolCodeExecution {
			if t.Origin != nil && t.Origin.Format == format {
				out.Tools = append(out.Tools, t.Origin.Raw)
				emittedCodeExec = true
				continue
			}
			if !opts.CodeExecution {
				e.lose(llm.LossDropped, p, llm.ToolCodeExecutionUnsent)
				droppedCodeExec = true
				continue
			}
			if !models.OpenAI(req.Model).CodeExecution {
				e.lose(llm.LossDropped, p, fmt.Sprintf("Responses model %q does not support code_interpreter", req.Model))
				droppedCodeExec = true
				continue
			}
			out.Tools = append(out.Tools, canonicalCodeExecutionTool())
			emittedCodeExec = true
			translatedCodeExec = true
			e.losses = append(e.losses, rawjson.CodeExecutionLosses(t, p, format)...)
			continue
		}
		if t.Type == llm.ToolWebSearch {
			if t.Origin != nil && t.Origin.Format == format {
				out.Tools = append(out.Tools, t.Origin.Raw)
				continue
			}
			if !opts.WebSearch {
				e.lose(llm.LossDropped, p, llm.WebSearchUnsent)
				continue
			}
			if t.WebSearch != nil && t.WebSearch.Disabled {
				continue
			}
			wt := map[string]any{"type": "web_search"}
			var carried rawjson.WebSearchCarried
			if ws := t.WebSearch; ws != nil && !opts.WebSearchBare {
				if ws.SearchContextSize != "" {
					wt["search_context_size"] = ws.SearchContextSize
					carried.SearchContextSize = true
				}
				if len(ws.AllowedDomains) > 0 {
					wt["filters"] = map[string]any{"allowed_domains": ws.AllowedDomains}
					carried.AllowedDomains = true
				} else if len(ws.BlockedDomains) > 0 {
					wt["filters"] = map[string]any{"blocked_domains": ws.BlockedDomains}
					carried.BlockedDomains = true
				}
				if u := ws.UserLocation; u != nil {
					loc := map[string]any{"type": "approximate"}
					hasAny := false
					if rawjson.IsCountryCode(u.Country) {
						loc["country"] = u.Country
						hasAny = true
					}
					if u.City != "" {
						loc["city"] = u.City
						hasAny = true
					}
					if u.Region != "" {
						loc["region"] = u.Region
						hasAny = true
					}
					if u.Timezone != "" {
						loc["timezone"] = u.Timezone
						hasAny = true
					}
					if hasAny {
						wt["user_location"] = loc
						carried.UserLocation = true
					}
				}
			}
			e.losses = append(e.losses, rawjson.WebSearchLosses(t, p, format, carried)...)
			if b, err := json.Marshal(wt); err == nil {
				out.Tools = append(out.Tools, b)
			}
			continue
		}
		if t.Type == llm.ToolNative {
			if t.Origin != nil && t.Origin.Format == format {
				out.Tools = append(out.Tools, t.Origin.Raw)
			} else {
				e.lose(llm.LossDropped, p, "Responses has no such tool")
			}
			continue
		}
		out.Tools = append(out.Tools, marshal(outFunctionTool{Type: "function", Name: t.Name, Description: t.Description, Parameters: t.Parameters, Strict: t.Strict}, e.kept(t.Origin)))
	}
	if tc := o.ToolChoice; tc != nil {
		switch {
		case tc.Mode == llm.ToolChoiceCodeExecution:
			if emittedCodeExec {
				out.ToolChoice = map[string]string{"type": "code_interpreter"}
			} else {
				e.lose(llm.LossDropped, "tool_choice", "Responses cannot force code_interpreter without a code_interpreter tool")
			}
		case droppedCodeExec && len(out.Tools) == 0 && (tc.Mode == llm.ToolChoiceRequired || tc.Mode == llm.ToolChoiceTool):
			e.lose(llm.LossDropped, "tool_choice", "Responses has no tools left to force")
		case len(tc.Allowed) > 0:
			tools := make([]any, 0, len(tc.Allowed))
			for _, name := range tc.Allowed {
				tools = append(tools, map[string]any{"type": "function", "name": name})
			}
			out.ToolChoice = map[string]any{"type": "allowed_tools", "mode": tc.Mode, "tools": tools}
		case tc.Mode == llm.ToolChoiceTool:
			out.ToolChoice = map[string]string{"type": "function", "name": tc.Name}
		default:
			out.ToolChoice = tc.Mode
		}
	}

	if translatedCodeExec {
		out.Include = withInclude(req.Origin, codeInterpreterOutputs)
	}

	for i, it := range req.Items {
		p := pathOf(it.Origin, fmt.Sprintf("items[%d]", i))
		switch it.Type {
		case llm.ItemTypeMessage:
			if it.Origin != nil && it.Origin.Format == format && rawType(it.Origin.Raw) == "agent_message" {
				out.Input = append(out.Input, it.Origin.Raw)
				break
			}
			if len(it.Content) == 0 && !it.TextContent && it.Origin != nil && it.Origin.Format != format && len(it.Origin.Raw) > 0 {
				e.kept(it.Origin)
				break
			}
			content, sendable, dropped, err := e.content(it, p)
			if err != nil {
				return nil, nil, err
			}
			if it.Role == llm.RoleUser && dropped && !sendable {
				return nil, nil, invalid("%s: nothing in this user turn can be sent to Responses", p)
			}
			m := map[string]any{"type": "message", "role": it.Role, "content": content}
			if it.ID != "" {
				m["id"] = it.ID
			}
			out.Input = append(out.Input, marshal(m, e.kept(it.Origin)))
		case llm.ItemTypeToolCall:
			if it.Custom {
				m := map[string]any{"type": "custom_tool_call", "call_id": it.CallID, "name": it.Name, "input": it.Arguments}
				out.Input = append(out.Input, marshal(m, e.kept(it.Origin)))
				break
			}
			m := map[string]any{"type": "function_call", "call_id": it.CallID, "name": it.Name, "arguments": toolArguments(it.Arguments, it.Origin, p, e)}
			if it.ID != "" {
				m["id"] = it.ID
			}
			out.Input = append(out.Input, marshal(m, e.kept(it.Origin)))
		case llm.ItemTypeToolResult:
			m := map[string]any{"type": "function_call_output", "call_id": it.CallID, "output": it.Output}
			if len(it.Content) > 0 {
				if parts, _, _, err := e.content(llm.Item{Role: llm.RoleUser, Content: it.Content}, p); err != nil {
					return nil, nil, err
				} else if len(parts) > 0 {
					m["output"] = parts
				}
			}
			if it.IsError {
				e.lose(llm.LossDropped, rawjson.Join(p, "is_error"), "Responses has no error flag on a tool result")
			}
			out.Input = append(out.Input, marshal(m, e.kept(it.Origin)))
		case llm.ItemTypeReasoning:
			if it.Origin != nil && it.Origin.Format == format {
				m := map[string]any{"type": "reasoning", "summary": []any{}}
				if it.Text != "" {
					m["summary"] = []any{map[string]string{"type": "summary_text", "text": it.Text}}
				}
				if it.ID != "" {
					m["id"] = it.ID
				}
				out.Input = append(out.Input, marshal(m, it.Origin.Raw))
				break
			}
			if sig, rest := carriedReasoning(it.Origin, opts.ReasoningTag); sig != "" {
				m := map[string]any{"type": "reasoning", "summary": []any{}, "content": nil, "encrypted_content": sig}
				out.Input = append(out.Input, marshal(m, nil))
				e.losses = append(e.losses, rawjson.Losses(&llm.Origin{Format: it.Origin.Format, Path: it.Origin.Path, Raw: rest}, format)...)
				if it.Text != "" {
					e.lose(llm.LossApproximated, p+".thinking", "the reasoning's encrypted content is sent; its summary text is not")
				}
				break
			}
			e.lose(llm.LossDropped, p, "Responses cannot replay reasoning from another provider")
		case llm.ItemTypeNative:
			if it.Origin != nil && it.Origin.Format == format {
				out.Input = append(out.Input, it.Origin.Raw)
				break
			}
			e.lose(llm.LossDropped, p, "Responses has no such item")
		default:
			return nil, nil, &llm.Error{Code: llm.CodeUnsupported, Message: fmt.Sprintf("%s: unsupported item type %q", p, it.Type), Scope: llm.ScopeRequest}
		}
	}
	b, err := json.Marshal(out)
	if err != nil {
		return nil, nil, err
	}
	return rawjson.Merge(b, e.kept(req.Origin)), e.losses, nil
}

func (e *encoder) content(it llm.Item, msgPath string) (content []json.RawMessage, sendable, dropped bool, err error) {
	content = []json.RawMessage{}
	textType := "input_text"
	if it.Role == llm.RoleAssistant {
		textType = "output_text"
	}
	for i, p := range it.Content {
		pp := pathOf(p.Origin, fmt.Sprintf("%s.content[%d]", msgPath, i))
		switch {
		case p.Type == llm.PartText:
			content = append(content, marshal(map[string]string{"type": textType, "text": p.Text}, e.kept(p.Origin)))
			if strings.TrimSpace(p.Text) != "" {
				sendable = true
			}
		case p.Type == llm.PartImage && it.Role != llm.RoleAssistant:
			if p.URL == "" && p.FileID == "" {
				e.lose(llm.LossDropped, pp, "Responses cannot take an image with no URL or file id")
				dropped = true
				break
			}
			if (p.Origin == nil || p.Origin.Format != format) && mediainput.IsDataURL(p.URL) {
				if _, problem := mediainput.AnyImage(p.URL); problem != "" {
					e.lose(llm.LossDropped, pp, "Responses cannot take this inline image: "+problem)
					dropped = true
					break
				}
			}
			m := map[string]string{"type": "input_image"}
			if p.URL != "" {
				m["image_url"] = p.URL
			}
			if p.FileID != "" {
				m["file_id"] = p.FileID
			}
			m["detail"] = "auto"
			if p.Detail != "" {
				m["detail"] = p.Detail
			}
			content = append(content, marshal(m, e.kept(p.Origin)))
			sendable = true
		case p.Type == llm.PartFile && it.Role != llm.RoleAssistant:
			if mediaType, data, ok := audioinput.Inline(p); ok {
				m := map[string]any{"type": "input_audio", "input_audio": map[string]string{"data": data, "format": audioinput.Format(mediaType)}}
				content = append(content, marshal(m, e.kept(p.Origin)))
				sendable = true
				break
			}
			if p.Origin == nil || p.Origin.Format != format {
				if p.FileID == "" && p.FileData == "" && p.URL == "" {
					e.lose(llm.LossDropped, pp, "Responses cannot take a file with no file id, data or URL")
					dropped = true
					break
				}
				if p.FileData != "" && !mediainput.FileDataOK(p.FileData) {
					e.lose(llm.LossDropped, pp, "Responses cannot take this file data: it is not base64 or a URL")
					dropped = true
					break
				}
			}
			m := map[string]string{"type": "input_file"}
			fileData, fileURL := p.FileData, p.URL
			if fileURL == "" && (p.Origin == nil || p.Origin.Format != format) && wirecase.HasScheme(fileData, "http", "https") {
				fileData, fileURL = "", fileData
			}
			for k, v := range map[string]string{"file_id": p.FileID, "file_data": fileData, "file_url": fileURL, "filename": p.Filename} {
				if v != "" {
					m[k] = v
				}
			}
			content = append(content, marshal(m, e.kept(p.Origin)))
			sendable = true
		case p.Type == llm.PartNative && p.Format == format:
			content = append(content, p.Data)
			sendable = true
		case p.Type == llm.PartNative:
			if p.Format == llm.FormatAnthropicMessages {
				if text, title, ok := textdoc.FromAnthropic(p.Data); ok {
					content = append(content, marshal(map[string]string{"type": textType, "text": textdoc.Wrap(title, text)}, nil))
					e.lose(llm.LossApproximated, pp, "a Messages plain-text document, carried as text")
					sendable = true
					break
				}
			}
			if url, ok := videoinput.URL(p); ok && e.remoteMedia && wirecase.HasScheme(url, "http", "https") {
				content = append(content, marshal(videoinput.ResponsesPart(url), nil))
				sendable = true
				break
			}
			e.lose(llm.LossDropped, pp, "a "+partFormat(p)+" content part Responses cannot carry here")
			dropped = true
		default:
			e.lose(llm.LossDropped, pp, "a "+partFormat(p)+" content part Responses cannot carry here")
			dropped = true
		}
	}
	return content, sendable, dropped, nil
}

func rawType(raw json.RawMessage) string {
	t, _ := rawjson.Text(rawjson.Object(raw)["type"])
	return t
}

func partFormat(p llm.Part) string {
	if p.Type == llm.PartNative {
		return p.Format
	}
	return p.Type
}

func carriedReasoning(o *llm.Origin, want string) (string, json.RawMessage) {
	if o == nil || o.Format != llm.FormatAnthropicMessages {
		return "", nil
	}
	m := rawjson.Object(o.Raw)
	var sig string
	if json.Unmarshal(m["signature"], &sig) != nil {
		return "", nil
	}
	switch tag, blob, tagged := TaggedReasoning(sig); {
	case want == "" && IsEncryptedReasoning(sig):
	case want != "" && tagged && tag == want:
		sig = blob
	default:
		return "", nil
	}
	return sig, rawjson.Rest(m, "signature")
}
