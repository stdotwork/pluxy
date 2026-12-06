package main

import (
	"crypto/sha1"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"

	"github.com/stdotwork/pluxy/next/llm"
)

func withPromptCacheKey(body []byte, req llm.Request, accountID string) ([]byte, string, error) {
	m, err := decodeObject(body)
	if err != nil {
		return nil, "", err
	}
	if key, _ := m["prompt_cache_key"].(string); strings.TrimSpace(key) != "" {
		return body, strings.TrimSpace(key), nil
	}
	delete(m, "prompt_cache_key")
	key := derivedPromptCacheKey(m, req, accountID)
	if key == "" {
		return body, "", nil
	}
	m["prompt_cache_key"] = key
	out, err := marshal(m)
	if err != nil {
		return nil, "", err
	}
	return out, key, nil
}

func derivedPromptCacheKey(m map[string]any, req llm.Request, accountID string) string {
	if session := claudeCodeSession(req); session != "" {
		agent := "main"
		if a := strings.TrimSpace(req.Native.Headers["x-claude-code-agent-id"]); a != "" {
			agent = a
		}
		return uuid5("pluxy:xai:claude-code\x00" + accountID + "\x00" + req.Model + "\x00" + session + "\x00" + agent)
	}
	if root := conversationRoot(m["input"]); root != "" {
		return uuid5("pluxy:xai:prompt-cache\x00" + accountID + "\x00" + req.Model + "\x00" + root)
	}
	return ""
}

var sessionSuffix = regexp.MustCompile(`_session_([a-f0-9-]+)$`)

func claudeCodeSession(req llm.Request) string {
	if req.Native == nil || req.Native.Format != llm.FormatAnthropicMessages {
		return ""
	}
	if s := strings.TrimSpace(req.Native.Headers["x-claude-code-session-id"]); s != "" {
		return s
	}
	var b struct {
		Metadata struct {
			UserID string `json:"user_id"`
		} `json:"metadata"`
	}
	if json.Unmarshal(req.Native.Body, &b) != nil {
		return ""
	}
	id := b.Metadata.UserID
	if match := sessionSuffix.FindStringSubmatch(id); match != nil {
		return match[1]
	}
	if strings.HasPrefix(id, "{") {
		var u struct {
			SessionID string `json:"session_id"`
		}
		if json.Unmarshal([]byte(id), &u) == nil {
			return strings.TrimSpace(u.SessionID)
		}
	}
	return ""
}

func conversationRoot(input any) string {
	if s, ok := input.(string); ok {
		if strings.TrimSpace(s) == "" {
			return ""
		}
		return "user\x00" + s + "\x00"
	}
	items, _ := input.([]any)
	var b strings.Builder
	for _, v := range items {
		item, _ := v.(map[string]any)
		role := textField(item, "role")
		if role != "developer" && role != "user" {
			continue
		}
		b.WriteString(role)
		b.WriteByte(0)
		b.WriteString(contentText(item["content"]))
		b.WriteByte(0)
		if role == "user" {
			return b.String()
		}
	}
	return ""
}

func contentText(content any) string {
	if s, ok := content.(string); ok {
		return s
	}
	parts, _ := content.([]any)
	var b strings.Builder
	for _, p := range parts {
		if pm, ok := p.(map[string]any); ok {
			b.WriteString(str(pm, "text"))
		}
	}
	return b.String()
}

func uuid5(name string) string {
	ns := []byte{0x6b, 0xa7, 0xb8, 0x12, 0x9d, 0xad, 0x11, 0xd1, 0x80, 0xb4, 0x00, 0xc0, 0x4f, 0xd4, 0x30, 0xc8}
	h := sha1.New()
	h.Write(ns)
	h.Write([]byte(name))
	u := h.Sum(nil)[:16]
	u[6] = u[6]&0x0f | 0x50
	u[8] = u[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", u[0:4], u[4:6], u[6:8], u[8:10], u[10:16])
}
