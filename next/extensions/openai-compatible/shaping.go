package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/stdotwork/pluxy/next/llm"
)

const (
	roleDeveloper = "developer"
	roleSystem    = "system"

	fieldMaxTokens           = "max_tokens"
	fieldMaxCompletionTokens = "max_completion_tokens"
)

type shaping struct {
	developerRole  string
	stringContent  bool
	passback       *bool
	reasoningField string
	maxTokensField string
}

type preset struct {
	developerRole  string
	stringContent  *bool
	passback       *bool
	passbackModel  string
	reasoningField string
	maxTokensField string
}

func ptr(b bool) *bool { return &b }

// presets are the vendors whose API documentation says a Chat request needs shaping, by base URL
// host. A host not listed gets none, and an account setting always wins over a preset.
//
//   - DeepSeek: its messages are system, user, assistant and tool (no developer role), a system or
//     assistant message's content is a string, and thinking mode with tools needs the reasoning
//     of earlier turns passed back (https://api-docs.deepseek.com/api/create-chat-completion and
//     https://api-docs.deepseek.com/guides/thinking_mode).
//
//   - Mistral: its messages are system, user, assistant and tool (no developer role), and an
//     assistant message takes no field other than role, content, tool_calls and prefix, so no
//     reasoning_content (the SystemMessage and AssistantMessage schemas of
//     https://docs.mistral.ai/openapi.yaml, both "additionalProperties: false").
//
//   - OpenAI: max_tokens on Chat Completions is deprecated and not compatible with o-series
//     models, which take max_completion_tokens
//     (https://developers.openai.com/api/reference/resources/chat/subresources/completions/methods/create).
//
//   - Z.ai and Zhipu: the messages' roles are system, user, assistant and tool (no developer role)
//     (https://docs.z.ai/api-reference/llm/chat-completion and
//     https://docs.bigmodel.cn/api-reference/模型-api/对话补全); a developer message sent to Zhipu's GLM
//     Coding Plan was reported to fail with code 1214 (https://github.com/router-for-me/CLIProxyAPI/issues/7582).
//
//   - Moonshot: a thinking model's earlier assistant messages go back as returned, with their
//     reasoning_content (https://platform.kimi.ai/docs/guide/use-kimi-k2-thinking-model), and a
//     tool-call message without it is refused with a 400 ("thinking is enabled but
//     reasoning_content is missing in assistant tool call message",
//     https://github.com/MoonshotAI/kimi-cli/issues/1616).
//
//   - OpenRouter: only for the DeepSeek models it hosts (model ids under deepseek/), which keep
//     DeepSeek's rule; it takes reasoning_content as a name for reasoning
//     (https://openrouter.ai/docs/use-cases/reasoning-tokens) and answers 400 to an empty one
//     (https://github.com/open-webui/open-webui/issues/34177).
//
//   - Groq: an assistant message's reasoning is the field reasoning, which its SDK changelog adds
//     for chat completion assistant messages
//     (https://console.groq.com/docs/changelog, June 12, 2025), and reasoning_content on one is
//     refused with a 400 ("property 'reasoning_content' is unsupported",
//     https://github.com/BerriAI/litellm/issues/47931). It also says messages[].name is refused,
//     which no setting here covers.
var presets = map[string]preset{
	"api.deepseek.com": {developerRole: roleSystem, stringContent: ptr(true), passback: ptr(true), reasoningField: llm.ReasoningFieldReasoningContent},
	"api.groq.com":     {reasoningField: llm.ReasoningFieldReasoning},
	"api.mistral.ai":   {developerRole: roleSystem, passback: ptr(false)},
	"api.moonshot.ai":  {passback: ptr(true), reasoningField: llm.ReasoningFieldReasoningContent},
	"api.moonshot.cn":  {passback: ptr(true), reasoningField: llm.ReasoningFieldReasoningContent},
	"api.openai.com":   {maxTokensField: fieldMaxCompletionTokens},
	"api.z.ai":         {developerRole: roleSystem},
	"open.bigmodel.cn": {developerRole: roleSystem},
	"openrouter.ai":    {passback: ptr(true), passbackModel: "deepseek/", reasoningField: llm.ReasoningFieldReasoningContent},
}

type tierFields struct {
	serviceTier, verbosity, webSearch, codeExecution, structuredOutput, candidateCount, assistantAnnotations, remoteMedia, remoteURLs, topK, modalities bool
	candidateCountAnyModel                                                                                                                              bool
	candidateCountMax                                                                                                                                   int
}

// tierHosts are the vendors whose API documentation names a service tier, a verbosity, a hosted
// web search tool, or a hosted code execution tool in the request, by base URL host and then by
// the format of the wire. A request from another format carries the client's tier, verbosity or
// translated hosted tools only to these; any other host gets none of them, since an upstream may
// refuse a field or tool it does not list (Mistral's Chat request does, with
// "additionalProperties: false", and the Codex CLI sends a verbosity of its own). A client's own
// body goes upstream as it came whatever the host. Mistral documents a service_tier of its own,
// whose values are not checked here, so it is not listed.
//
//   - api.openai.com: service_tier and verbosity in the Chat Completions create reference
//     (https://developers.openai.com/api/reference/resources/chat/subresources/completions/methods/create)
//     and service_tier and text.verbosity in the Responses create reference
//     (https://developers.openai.com/api/reference/resources/responses/methods/create); hosted web
//     search in OpenAI's web search guide (https://developers.openai.com/api/docs/guides/tools-web-search)
//     — Responses takes web_search (with filters, user_location and search_context_size), and Chat
//     Completions takes web_search_options, which the Chat encoder further restricts to specialized
//     search models (such as gpt-5-search-api) without function tools; hosted code execution
//     (code_interpreter) in https://developers.openai.com/api/docs/guides/tools-code-interpreter
//     for Responses only (Chat Completions has no code execution tool), gated by the Responses
//     encoder to documented models.
//   - api.anthropic.com: service_tier in the Messages create reference
//     (https://platform.claude.com/docs/en/api/messages/create), described at
//     https://platform.claude.com/docs/en/api/service-tiers. Its fast mode needs a beta header this
//     extension does not add, so the priority tier is not sent. Messages has no verbosity. Hosted
//     web search (web_search_20250305) is documented at
//     https://platform.claude.com/docs/en/agents-and-tools/tool-use/web-search-tool, and hosted
//     code execution (code_execution_20250825, requiring no beta header) at
//     https://platform.claude.com/docs/en/agents-and-tools/tool-use/code-execution-tool; the
//     Messages encoder gates newly translated tools to the documented Claude model families while
//     keeping the existing Responses web_search mapping ungated.
//   - generativelanguage.googleapis.com: serviceTier in GenerateContentRequest
//     (https://ai.google.dev/api/generate-content/generate-content), googleSearch in
//     https://ai.google.dev/gemini-api/docs/google-search and codeExecution in
//     https://aistudio.google.com/docs/code-execution (gated by the Gemini encoder to documented
//     model families without function declarations), and an https image or file URL named in
//     fileData, which Google fetches itself (https://ai.google.dev/gemini-api/docs/file-input-methods,
//     15 MB per file, a media type given with it). GenerateContent has no verbosity.
//   - openrouter.ai: replayed assistant message annotations on Chat Completions
//     (https://openrouter.ai/docs/features/multimodal/pdfs), a video URL as a video_url part
//     on Chat Completions or an input_video part on Responses, which OpenRouter forwards to
//     providers that fetch it (https://openrouter.ai/docs/guides/overview/multimodal/videos), and
//     top_k and modalities (with "image") in the Chat Completions reference
//     (https://openrouter.ai/docs/api/api-reference/chat/send-chat-completion-request).
//   - api.together.xyz, api.fireworks.ai, api.deepinfra.com, api.mistral.ai and api.x.ai: n on
//     Chat Completions for every model, from 1 to 128 at Together
//     (https://docs.together.ai/reference/chat-completions-1) and Fireworks
//     (https://docs.fireworks.ai/api-reference/post-chatcompletions), to 4 at DeepInfra
//     (https://docs.deepinfra.com/api-reference/chat-completions/openai-chat-completions); Mistral
//     (https://docs.mistral.ai/api/endpoint/chat) and xAI
//     (https://docs.grok.com/developers/rest-api-reference/inference/chat-completions) document n
//     without a range.
//   - api.together.xyz: top_k on Chat Completions (https://docs.together.ai/reference/chat-completions-1).
//   - api.fireworks.ai: top_k on Chat Completions (https://docs.fireworks.ai/api-reference/post-chatcompletions).
//   - api.deepinfra.com: top_k on Chat Completions
//     (https://docs.deepinfra.com/api-reference/chat-completions/openai-chat-completions).
var tierHosts = map[string]map[string]tierFields{
	"api.openai.com": {
		llm.FormatOpenAIChat:      {serviceTier: true, verbosity: true, webSearch: true, candidateCount: true},
		llm.FormatOpenAIResponses: {serviceTier: true, verbosity: true, webSearch: true, codeExecution: true},
	},
	"api.anthropic.com":                 {llm.FormatAnthropicMessages: {serviceTier: true, webSearch: true, codeExecution: true, structuredOutput: true}},
	"generativelanguage.googleapis.com": {llm.FormatGeminiGenerate: {serviceTier: true, webSearch: true, codeExecution: true, candidateCount: true, remoteURLs: true}},
	"openrouter.ai": {
		llm.FormatOpenAIChat:      {assistantAnnotations: true, remoteMedia: true, topK: true, modalities: true},
		llm.FormatOpenAIResponses: {remoteMedia: true},
	},
	"api.together.xyz":  {llm.FormatOpenAIChat: {candidateCount: true, candidateCountAnyModel: true, topK: true}},
	"api.fireworks.ai":  {llm.FormatOpenAIChat: {candidateCount: true, candidateCountAnyModel: true, topK: true}},
	"api.deepinfra.com": {llm.FormatOpenAIChat: {candidateCount: true, candidateCountAnyModel: true, candidateCountMax: 4, topK: true}},
	"api.mistral.ai":    {llm.FormatOpenAIChat: {candidateCount: true, candidateCountAnyModel: true}},
	"api.x.ai":          {llm.FormatOpenAIChat: {candidateCount: true, candidateCountAnyModel: true}},
}

func tierFieldsOf(s settings, format string) tierFields {
	return tierHosts[s.profile().name()][format]
}

func shapingOf(s settings, body []byte) shaping {
	p := presets[s.profile().name()]
	if p.passbackModel != "" && !strings.HasPrefix(strings.ToLower(requestModel(body)), p.passbackModel) {
		p.passback, p.reasoningField = nil, ""
	}
	sh := shaping{developerRole: roleDeveloper, passback: p.passback, reasoningField: p.reasoningField, maxTokensField: p.maxTokensField}
	if p.developerRole != "" {
		sh.developerRole = p.developerRole
	}
	if s.DeveloperRole != "" {
		sh.developerRole = s.DeveloperRole
	}
	sh.stringContent = p.stringContent != nil && *p.stringContent
	if s.StringContent != nil {
		sh.stringContent = *s.StringContent
	}
	if s.ReasoningPassback != nil {
		sh.passback = s.ReasoningPassback
		if *s.ReasoningPassback && sh.reasoningField == "" {
			sh.reasoningField = llm.ReasoningFieldReasoningContent
		}
	}
	if s.MaxTokensField != "" {
		sh.maxTokensField = s.MaxTokensField
	}
	return sh
}

func checkShaping(s settings) string {
	switch s.DeveloperRole {
	case "", roleDeveloper, roleSystem:
	default:
		return fmt.Sprintf("account setting developer_role must be %q or %q", roleDeveloper, roleSystem)
	}
	switch s.MaxTokensField {
	case "", fieldMaxTokens, fieldMaxCompletionTokens:
	default:
		return fmt.Sprintf("account setting max_tokens_field must be %q or %q", fieldMaxTokens, fieldMaxCompletionTokens)
	}
	return ""
}

func renameMaxTokens(top map[string]json.RawMessage, field string) bool {
	other := fieldMaxTokens
	if field == fieldMaxTokens {
		other = fieldMaxCompletionTokens
	}
	raw, ok := top[other]
	if !ok {
		return false
	}
	delete(top, other)
	if have := top[field]; len(have) == 0 || string(have) == "null" {
		if string(raw) != "null" {
			top[field] = raw
		} else {
			delete(top, field)
		}
	}
	return true
}

func shapeChat(body []byte, s settings) ([]byte, []llm.Loss, error) {
	sh := shapingOf(s, body)
	stripAnnotations := !tierFieldsOf(s, llm.FormatOpenAIChat).assistantAnnotations && bytes.Contains(body, []byte(`"annotations"`))
	if sh.developerRole == roleDeveloper && !sh.stringContent && sh.passback == nil && sh.reasoningField == "" && sh.maxTokensField == "" && !stripAnnotations {
		return body, nil, nil
	}
	var top map[string]json.RawMessage
	if err := json.Unmarshal(body, &top); err != nil || top == nil {
		return body, nil, nil
	}
	changed := false
	if sh.maxTokensField != "" {
		changed = renameMaxTokens(top, sh.maxTokensField)
	}
	var messages []map[string]json.RawMessage
	if json.Unmarshal(top["messages"], &messages) != nil {
		if !changed {
			return body, nil, nil
		}
		out, err := json.Marshal(top)
		return out, nil, err
	}
	messagesChanged := false
	// Reasoning is passed back only where DeepSeek takes it: with tools, and with thinking not
	// turned off. Without tools the API ignores it.
	fill := sh.passback != nil && *sh.passback && hasTools(top) && !thinkingOff(top)
	var losses []llm.Loss
	for i, m := range messages {
		var role string
		_ = json.Unmarshal(m["role"], &role)
		if role == roleDeveloper && sh.developerRole == roleSystem {
			m["role"] = json.RawMessage(`"system"`)
			messagesChanged = true
		}
		if sh.stringContent {
			if text, ok := allText(m["content"]); ok {
				m["content"], _ = json.Marshal(text)
				messagesChanged = true
			}
		}
		if stripAnnotations && role == "assistant" {
			if _, ok := m["annotations"]; ok {
				delete(m, "annotations")
				messagesChanged = true
				losses = llm.AddLoss(losses, llm.Loss{Kind: llm.LossApproximated, Path: fmt.Sprintf("messages[%d].annotations", i),
					Detail: "Chat Completions assistant messages do not take annotations"})
			}
		}
		if role != "assistant" {
			continue
		}
		if sh.reasoningField != "" && renameReasoning(m, sh.reasoningField) {
			messagesChanged = true
		}
		if sh.passback == nil {
			continue
		}
		switch {
		case !*sh.passback:
			for _, field := range reasoningFields {
				if _, ok := m[field]; ok {
					delete(m, field)
					messagesChanged = true
				}
			}
		case fill && !hasText(m["reasoning_content"]) && !hasText(m["reasoning"]):
			// DeepSeek answers 400 to an earlier assistant turn without reasoning_content. One
			// space is the least it takes; the model gets a blank reasoning chain for the turn.
			blank := llm.ReasoningFieldReasoningContent
			if sh.reasoningField != "" {
				blank = sh.reasoningField
			}
			m[blank] = json.RawMessage(`" "`)
			messagesChanged = true
			losses = llm.AddLoss(losses, llm.Loss{Kind: llm.LossApproximated, Path: fmt.Sprintf("messages[%d].%s", i, blank),
				Detail: "no reasoning was kept for this turn; a blank one was sent, as the upstream refuses a turn without it"})
		}
	}
	if !changed && !messagesChanged {
		return body, nil, nil
	}
	if messagesChanged {
		var err error
		if top["messages"], err = json.Marshal(messages); err != nil {
			return nil, nil, err
		}
	}
	out, err := json.Marshal(top)
	return out, losses, err
}

var reasoningFields = []string{llm.ReasoningFieldReasoningContent, llm.ReasoningFieldReasoning}

func renameReasoning(m map[string]json.RawMessage, field string) bool {
	renamed := false
	for _, other := range reasoningFields {
		raw, ok := m[other]
		var text *string
		if other == field || !ok || json.Unmarshal(raw, &text) != nil {
			continue
		}
		if !hasText(m[field]) && hasText(raw) {
			m[field] = raw
		}
		delete(m, other)
		renamed = true
	}
	return renamed
}

func requestModel(body []byte) string {
	var r struct {
		Model string `json:"model"`
	}
	_ = json.Unmarshal(body, &r)
	return r.Model
}

func hasTools(top map[string]json.RawMessage) bool {
	var tools []json.RawMessage
	return json.Unmarshal(top["tools"], &tools) == nil && len(tools) > 0
}

func thinkingOff(top map[string]json.RawMessage) bool {
	var t struct {
		Type string `json:"type"`
	}
	return json.Unmarshal(top["thinking"], &t) == nil && t.Type == "disabled"
}

func hasText(raw json.RawMessage) bool {
	var s string
	return json.Unmarshal(raw, &s) == nil && s != ""
}

func allText(raw json.RawMessage) (string, bool) {
	var parts []struct {
		Type string  `json:"type"`
		Text *string `json:"text"`
	}
	if json.Unmarshal(raw, &parts) != nil || len(parts) == 0 {
		return "", false
	}
	var b strings.Builder
	for _, p := range parts {
		if p.Type != "text" || p.Text == nil {
			return "", false
		}
		b.WriteString(*p.Text)
	}
	return b.String(), true
}
