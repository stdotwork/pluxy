package server

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"strings"

	"github.com/stdotwork/pluxy/next/internal/jsonscan"
	"github.com/stdotwork/pluxy/next/internal/route"
	"github.com/stdotwork/pluxy/next/llm"
)

const PinHeader = "X-Pluxy-Account"

const claudeCodeSessionHeader = "X-Claude-Code-Session-Id"

var sessionHeaders = []string{
	claudeCodeSessionHeader,
	"Session-Id",
	"Session_id",
	"X-Session-Id",
	"X-Session-Affinity",
}

const parentSessionHeader = "X-Parent-Session-Id"

const maxSessionKeyBytes = 256

func routeRequest(r *http.Request, req llm.Request, body []byte) route.Request {
	if t := traceOf(r); t != nil {
		t.running.describe(req)
	}
	session, parent := sessionKey(r, body)
	return route.Request{
		LLM:     req,
		Tenant:  tenant(r),
		Session: session,
		Parent:  parent,
		Pin:     strings.TrimSpace(r.Header.Get(PinHeader)),
	}
}

func tenant(r *http.Request) string {
	token := clientToken(r, true)
	if token == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:8])
}

var scanBodySession = bodySession

func sessionKey(r *http.Request, body []byte) (session string, parent func() string) {
	session, parent = sentSession(r, body)
	if session == "" {
		return "", nil
	}
	if p := normalizeSessionID(r.Header.Get(parentSessionHeader)); p != "" && p != session {
		return session, func() string { return p }
	}
	return session, parent
}

func sentSession(r *http.Request, body []byte) (session string, parent func() string) {
	from := ""
	for _, h := range sessionHeaders {
		if k := normalizeSessionID(r.Header.Get(h)); k != "" {
			session, from = k, h
			break
		}
	}
	if session != "" {
		if from != claudeCodeSessionHeader {
			return session, nil
		}
		return session, func() string {
			_, p := scanBodySession(body)
			if p == "" || p == session {
				return ""
			}
			return p
		}
	}
	bodySess, bodyParent := scanBodySession(body)
	if bodySess == "" {
		return "", nil
	}
	if bodyParent == "" || bodyParent == bodySess {
		return bodySess, nil
	}
	return bodySess, func() string { return bodyParent }
}

func normalizeSessionID(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	for i := 0; i < len(s); i++ {
		if s[i] < 0x20 || s[i] == 0x7f {
			return ""
		}
	}
	if len(s) > maxSessionKeyBytes {
		sum := sha256.Sum256([]byte(s))
		return "sha256:" + hex.EncodeToString(sum[:16])
	}
	return s
}

func bodySession(body []byte) (session, parent string) {
	members, ok := jsonscan.Object(body)
	if !ok {
		return "", ""
	}
	var promptCache, metaUser, sessID, sessIDCamel, conv, convID string
	for _, m := range members {
		name, ok := unquoteJSON(m.Key)
		if !ok {
			continue
		}
		switch {
		case strings.EqualFold(name, "prompt_cache_key"):
			if s, ok := scanJSONString(m.Value); ok {
				promptCache = s
			}
		case strings.EqualFold(name, "metadata"):
			if s, ok := metadataUserID(m.Value); ok {
				metaUser = s
			}
		case strings.EqualFold(name, "session_id"):
			if s, ok := scanJSONString(m.Value); ok {
				sessID = s
			}
		case strings.EqualFold(name, "sessionId"):
			if s, ok := scanJSONString(m.Value); ok {
				sessIDCamel = s
			}
		case strings.EqualFold(name, "conversation"):
			if s, ok := conversationID(m.Value); ok {
				conv = s
			}
		case strings.EqualFold(name, "conversation_id"):
			if s, ok := scanJSONString(m.Value); ok {
				convID = s
			}
		}
	}
	var metaSess, metaParent string
	if metaUser != "" {
		metaSess, metaParent = parseClaudeUserID(metaUser)
	}
	normParent := normalizeSessionID(metaParent)
	for _, cand := range []string{promptCache, metaSess, sessID, sessIDCamel, conv, convID} {
		if k := normalizeSessionID(cand); k != "" {
			return k, normParent
		}
	}
	return "", normParent
}

func unquoteJSON(raw []byte) (string, bool) {
	if s, ok := jsonscan.Unquote(raw); ok {
		return s, true
	}
	var s string
	return s, json.Unmarshal(raw, &s) == nil
}

func scanJSONString(v []byte) (string, bool) {
	if !jsonscan.IsString(v) {
		return "", false
	}
	return unquoteJSON(v)
}

func metadataUserID(v []byte) (string, bool) {
	members, ok := jsonscan.Object(v)
	if !ok {
		return "", false
	}
	var uid string
	var found bool
	for _, m := range members {
		name, ok := unquoteJSON(m.Key)
		if !ok || !strings.EqualFold(name, "user_id") {
			continue
		}
		if s, ok := scanJSONString(m.Value); ok {
			uid, found = s, true
		}
	}
	return uid, found
}

func conversationID(v []byte) (string, bool) {
	if s, ok := scanJSONString(v); ok {
		return s, true
	}
	members, ok := jsonscan.Object(v)
	if !ok {
		return "", false
	}
	var id string
	var found bool
	for _, m := range members {
		name, ok := unquoteJSON(m.Key)
		if !ok || !strings.EqualFold(name, "id") {
			continue
		}
		if s, ok := scanJSONString(m.Value); ok {
			id, found = s, true
		}
	}
	return id, found
}

func parseClaudeUserID(raw string) (session, parent string) {
	s := strings.TrimSpace(raw)
	if strings.HasPrefix(s, "{") {
		members, ok := jsonscan.Object([]byte(s))
		if !ok {
			return "", ""
		}
		for _, m := range members {
			name, ok := unquoteJSON(m.Key)
			if !ok {
				continue
			}
			switch {
			case strings.EqualFold(name, "session_id"):
				if v, ok := scanJSONString(m.Value); ok {
					session = v
				}
			case strings.EqualFold(name, "parent_session_id"):
				if v, ok := scanJSONString(m.Value); ok {
					parent = v
				}
			}
		}
		return session, parent
	}
	if strings.HasPrefix(s, "user_") {
		if i := strings.LastIndex(s, "_session_"); i >= 0 && strings.Contains(s[:i], "_account_") {
			if id := s[i+len("_session_"):]; isHexOrDash(id) {
				return id, ""
			}
		}
	}
	return "", ""
}

func isHexOrDash(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !('0' <= c && c <= '9' || 'a' <= c && c <= 'f' || 'A' <= c && c <= 'F' || c == '-') {
			return false
		}
	}
	return true
}
