package main

import (
	"bytes"
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"slices"
	"strings"

	"github.com/stdotwork/pluxy/sdk/format/anthropicmessages"
	"github.com/stdotwork/pluxy/sdk/llm"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

const (
	fieldNative      = "native"
	maxSystemForKey  = 2048
	headerSessionID  = "x-claude-code-session-id"
	headerAgentID    = "x-claude-code-agent-id"
	headerParentID   = "x-claude-code-parent-agent-id"
	headerApp        = "x-app"
	backgroundApp    = "cli-bg"
	subagentMark     = "cc_is_subagent=true"
	hourCacheTTL     = "1h"
	replayMaxTokens  = "1"
	replayStreamFlag = "false"
)

type attempt struct {
	key     string
	model   string
	body    json.RawMessage
	headers map[string]string
	hour    bool
}

type chatBody struct {
	Model      string          `json:"model"`
	MaxTokens  json.RawMessage `json:"max_tokens"`
	TaskBudget json.RawMessage `json:"task_budget"`
	Thinking   struct {
		BudgetTokens json.RawMessage `json:"budget_tokens"`
	} `json:"thinking"`
	System   json.RawMessage `json:"system"`
	Messages []struct {
		Role    string          `json:"role"`
		Content json.RawMessage `json:"content"`
	} `json:"messages"`
	Metadata json.RawMessage `json:"metadata"`
}

func captured(req protocol.HookRequest, raw json.RawMessage) (attempt, bool) {
	var n *llm.Native
	if err := json.Unmarshal(raw, &n); err != nil || n == nil || n.Format != llm.FormatAnthropicMessages {
		return attempt{}, false
	}
	var b chatBody
	if err := json.Unmarshal(n.Body, &b); err != nil || !present(b.MaxTokens) || present(b.Thinking.BudgetTokens) || subagent(req.Headers, b) {
		return attempt{}, false
	}
	replay, err := replayBody(n.Body)
	if err != nil {
		return attempt{}, false
	}
	model := cmp.Or(req.Model, b.Model)
	return attempt{key: sessionKey(req.Headers, b, model), model: model, body: replay, headers: n.Headers, hour: asksHourCache(n.Body)}, true
}

func present(v json.RawMessage) bool {
	return len(v) > 0 && !bytes.Equal(bytes.TrimSpace(v), []byte("null"))
}

func subagent(headers map[string]string, b chatBody) bool {
	return strings.TrimSpace(headers[headerAgentID]) != "" ||
		strings.TrimSpace(headers[headerParentID]) != "" ||
		strings.EqualFold(strings.TrimSpace(headers[headerApp]), backgroundApp) ||
		present(b.TaskBudget) ||
		strings.Contains(strings.ToLower(contentText(b.System)), subagentMark)
}

func asksHourCache(body json.RawMessage) bool {
	automatic, marked, ok := anthropicmessages.CacheBreakpoints(body)
	if !ok {
		var decoded map[string]any
		if json.Unmarshal(body, &decoded) != nil {
			return false
		}
		normalized, err := json.Marshal(decoded)
		if err != nil {
			return false
		}
		automatic, marked, ok = anthropicmessages.CacheBreakpoints(normalized)
	}
	return ok && (marksHour(automatic) || slices.ContainsFunc(marked, marksHour))
}

func marksHour(control json.RawMessage) bool {
	var policy map[string]any
	return len(control) > 0 && json.Unmarshal(control, &policy) == nil && policy["ttl"] == hourCacheTTL
}

func sessionKey(headers map[string]string, b chatBody, model string) string {
	if sid := strings.TrimSpace(headers[headerSessionID]); sid != "" {
		return digest("session", sid)
	}
	var meta struct {
		SessionID string `json:"session_id"`
	}
	if json.Unmarshal(b.Metadata, &meta) == nil && strings.TrimSpace(meta.SessionID) != "" {
		return digest("session", strings.TrimSpace(meta.SessionID))
	}
	system := contentText(b.System)
	if len(system) > maxSystemForKey {
		system = system[:maxSystemForKey]
	}
	return digest("content", strings.ToLower(strings.TrimSpace(model)), firstUserText(b), system)
}

func digest(parts ...string) string {
	sum := sha256.Sum256([]byte(strings.Join(parts, "\n")))
	return hex.EncodeToString(sum[:16])
}

func firstUserText(b chatBody) string {
	for _, m := range b.Messages {
		if m.Role == "user" {
			return contentText(m.Content)
		}
	}
	return ""
}

func contentText(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return strings.TrimSpace(s)
	}
	var blocks []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if json.Unmarshal(raw, &blocks) != nil {
		return ""
	}
	var texts []string
	for _, bl := range blocks {
		if t := strings.TrimSpace(bl.Text); bl.Type == "text" && t != "" {
			texts = append(texts, t)
		}
	}
	return strings.Join(texts, "\n")
}

func replayBody(body json.RawMessage) (json.RawMessage, error) {
	dec := json.NewDecoder(bytes.NewReader(body))
	if t, err := dec.Token(); err != nil || t != json.Delim('{') {
		return nil, errors.New("the body is not a JSON object")
	}
	type span struct {
		start, end int
		value      string
	}
	var spans []span
	for dec.More() {
		key, err := dec.Token()
		if err != nil {
			return nil, err
		}
		var v json.RawMessage
		if err := dec.Decode(&v); err != nil {
			return nil, err
		}
		end := int(dec.InputOffset())
		switch key {
		case "max_tokens":
			spans = append(spans, span{end - len(v), end, replayMaxTokens})
		case "stream":
			spans = append(spans, span{end - len(v), end, replayStreamFlag})
		}
	}
	if !slices.ContainsFunc(spans, func(s span) bool { return s.value == replayMaxTokens }) {
		return nil, errors.New("the body has no max_tokens")
	}
	out := make([]byte, 0, len(body))
	at := 0
	for _, s := range spans {
		out = append(append(out, body[at:s.start]...), s.value...)
		at = s.end
	}
	return append(out, body[at:]...), nil
}
