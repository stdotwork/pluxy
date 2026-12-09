package main

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"math"
	"math/big"
	"strconv"
	"strings"
	"time"

	"github.com/stdotwork/pluxy/next/format/geminigenerate"
	"github.com/stdotwork/pluxy/next/llm"
)

type builtBody struct {
	inner     map[string]json.RawMessage
	tr        *llm.Translation
	added     placeholders
	webSearch bool
	image     bool
}

const webSearchInstruction = "You are a search engine bot. You will be given a query from a user. Your task is to search the web for relevant information that will help the user. You MUST perform a web search. Do not respond or interact with the user, please respond as if they typed the query into a search bar."

func buildBody(req llm.Request, meta modelMeta) (builtBody, error) {
	tr := &llm.Translation{To: llm.FormatGeminiGenerate}
	var body []byte
	var losses []llm.Loss
	claude := strings.Contains(strings.ToLower(req.Model), "claude")
	if n := req.Native; n != nil && n.Format == llm.FormatGeminiGenerate {
		tr.From, tr.Passthrough = n.Format, true
		body = n.Body
	} else {
		if n != nil {
			tr.From = n.Format
		}
		var err error
		body, losses, err = geminigenerate.EncodeRequestWith(req, geminigenerate.EncodeOptions{WebSearch: searchable(req, meta.Image)})
		if err != nil {
			return builtBody{}, err
		}
		if !claude && meta.ThinkingLevel == 0 && req.Options.ReasoningEffort != "" {
			var applied bool
			body, applied, err = geminigenerate.ApplyEffort(body, req.Model, req.Options.ReasoningEffort)
			if err != nil {
				return builtBody{}, err
			}
			if applied {
				losses = dropLoss(losses, "reasoning_effort")
			}
		}
	}
	var inner map[string]json.RawMessage
	if err := json.Unmarshal(body, &inner); err != nil || inner == nil {
		return builtBody{}, &llm.Error{Code: llm.CodeInvalidRequest, Message: "the request body is not a JSON object", Scope: llm.ScopeRequest}
	}
	delete(inner, "model")
	delete(inner, "safetySettings")
	if gen, ok := object(inner["generationConfig"]); ok {
		changed := cleanResponseSchema(gen)
		if _, has := gen["maxOutputTokens"]; has && !claude {
			delete(gen, "maxOutputTokens")
			changed = true
			losses = append(losses, llm.Loss{Kind: llm.LossApproximated, Path: "max_output_tokens", Detail: "Cloud Code's Gemini models write up to their own limit"})
		}
		if claude {
			capped, budget := capOutput(gen, meta.MaxOutputTokens)
			if capped {
				changed = true
				losses = append(losses, llm.Loss{Kind: llm.LossApproximated, Path: "max_output_tokens", Detail: fmt.Sprintf("capped at the model's limit of %d tokens", meta.MaxOutputTokens)})
			}
			if budget {
				losses = append(losses, llm.Loss{Kind: llm.LossApproximated, Path: "generationConfig.thinkingConfig.thinkingBudget",
					Detail: fmt.Sprintf("lowered to %d, below the output limit of %d tokens, as Claude requires", meta.MaxOutputTokens-1, meta.MaxOutputTokens)})
			}
		}
		if changed {
			inner["generationConfig"], _ = json.Marshal(gen)
		}
	}
	if meta.ThinkingLevel != 0 {
		losses = applyThinkingLevel(inner, req, meta, claude, losses)
	} else if claude && !tr.Passthrough {
		losses = applyClaudeThinking(inner, req, meta, losses)
	}
	if claude {
		// Claude on Cloud Code checks function calls against their declarations only in VALIDATED
		// mode.
		setFunctionCallingMode(inner, "VALIDATED")
	} else {
		functionResponsesAsModel(inner)
		userBoundaries(inner)
	}
	if si, ok := object(inner["systemInstruction"]); ok && !tr.Passthrough && tr.From != llm.FormatOpenAIResponses {
		if _, has := si["role"]; !has {
			si["role"] = json.RawMessage(`"user"`)
			inner["systemInstruction"], _ = json.Marshal(si)
		}
	}
	var added placeholders
	var webSearch bool
	if raw, ok := inner["tools"]; ok {
		m := strings.ToLower(req.Model)
		group := claude || strings.Contains(m, "gemini-3-pro") || strings.Contains(m, "gemini-3.1-pro")
		inner["tools"], added = cleanTools(raw, claude, group)
		if !tr.Passthrough {
			var cleared []string
			inner["tools"], webSearch, cleared = applyWebSearch(inner["tools"], req.Tools)
			if webSearch {
				for _, p := range cleared {
					losses = dropLoss(losses, p)
				}
				prependSystemInstruction(inner, webSearchInstruction)
			}
		}
	}
	tr.Losses = losses
	if err := refuseDropped(req, tr); err != nil {
		return builtBody{}, err
	}
	return builtBody{inner: inner, tr: tr, added: added, webSearch: webSearch, image: meta.Image}, nil
}

func refuseDropped(req llm.Request, tr *llm.Translation) error {
	if req.DropPolicy != llm.DropReject || !tr.Dropped() {
		return nil
	}
	paths := tr.DroppedPaths()
	return &llm.Error{Code: llm.CodeUnsupported, Scope: llm.ScopeCredential, Retryable: true, Dropped: paths,
		Message: "Antigravity cannot carry parts of this request: " + strings.Join(paths, ", ")}
}

func searchable(req llm.Request, image bool) bool {
	if image {
		return false
	}
	tc := req.Options.ToolChoice
	return tc == nil || tc.Mode != llm.ToolChoiceNone
}

func applyWebSearch(raw json.RawMessage, reqTools []llm.Tool) (json.RawMessage, bool, []string) {
	var tools []map[string]json.RawMessage
	if json.Unmarshal(raw, &tools) != nil {
		return raw, false, nil
	}
	var kept []map[string]json.RawMessage
	var search map[string]json.RawMessage
	for _, tool := range tools {
		gsRaw, ok := tool["googleSearch"]
		if !ok {
			kept = append(kept, tool)
			continue
		}
		if search != nil {
			continue
		}
		if search, ok = object(gsRaw); !ok {
			search = map[string]json.RawMessage{}
		}
		kept = append(kept, tool)
	}
	if search == nil {
		return raw, false, nil
	}
	if _, has := search["enhancedContent"]; !has {
		search["enhancedContent"] = json.RawMessage(`{"imageSearch":{"maxResultCount":5}}`)
	}
	domains, cleared := searchDomains(reqTools)
	if len(domains) > 0 {
		search["includedDomains"], _ = json.Marshal(domains)
	}
	for _, tool := range kept {
		if _, ok := tool["googleSearch"]; ok {
			tool["googleSearch"], _ = json.Marshal(search)
		}
	}
	out, err := json.Marshal(kept)
	if err != nil {
		return raw, false, nil
	}
	return out, true, cleared
}

func searchDomains(reqTools []llm.Tool) ([]string, []string) {
	var domains, cleared []string
	seen := map[string]bool{}
	for i, t := range reqTools {
		if t.Type != llm.ToolWebSearch || t.WebSearch != nil && t.WebSearch.Disabled {
			continue
		}
		if t.WebSearch == nil || len(t.WebSearch.AllowedDomains) == 0 {
			return nil, nil
		}
		for _, d := range t.WebSearch.AllowedDomains {
			if !seen[d] {
				seen[d] = true
				domains = append(domains, d)
			}
		}
		p := fmt.Sprintf("tools[%d]", i)
		if t.Origin != nil && t.Origin.Path != "" {
			p = t.Origin.Path
		}
		if t.Origin != nil && t.Origin.Format == llm.FormatOpenAIResponses {
			cleared = append(cleared, p+".filters.allowed_domains")
		} else {
			cleared = append(cleared, p+".allowed_domains")
		}
	}
	return domains, cleared
}

func prependSystemInstruction(inner map[string]json.RawMessage, text string) {
	first, _ := json.Marshal(map[string]string{"text": text})
	si, ok := object(inner["systemInstruction"])
	if !ok {
		inner["systemInstruction"], _ = json.Marshal(map[string]any{
			"role":  "user",
			"parts": []json.RawMessage{first},
		})
		return
	}
	var parts []json.RawMessage
	_ = json.Unmarshal(si["parts"], &parts)
	si["parts"], _ = json.Marshal(append([]json.RawMessage{first}, parts...))
	inner["systemInstruction"], _ = json.Marshal(si)
}

func capOutput(gen map[string]json.RawMessage, limit int) (capped, budgetMoved bool) {
	asked, ok := wholeNumber(gen["maxOutputTokens"])
	if limit <= 0 || !ok || asked <= float64(limit) {
		return false, false
	}
	gen["maxOutputTokens"], _ = json.Marshal(limit)
	tc, ok := object(gen["thinkingConfig"])
	if budget, isNumber := wholeNumber(tc["thinkingBudget"]); ok && isNumber && budget >= float64(limit) {
		tc["thinkingBudget"], _ = json.Marshal(limit - 1)
		gen["thinkingConfig"], _ = json.Marshal(tc)
		return true, true
	}
	return true, false
}

func wholeNumber(raw json.RawMessage) (float64, bool) {
	var v any
	if len(raw) == 0 || json.Unmarshal(raw, &v) != nil {
		return 0, false
	}
	var n float64
	switch x := v.(type) {
	case float64:
		n = x
	case string:
		f, err := strconv.ParseFloat(strings.TrimSpace(x), 64)
		if err != nil {
			return 0, false
		}
		n = f
	default:
		return 0, false
	}
	return n, !math.IsNaN(n) && !math.IsInf(n, 0) && n == math.Trunc(n)
}

func envelope(inner map[string]json.RawMessage, model, project string, image, webSearch bool) ([]byte, error) {
	env := map[string]any{
		"model":     model,
		"userAgent": "antigravity",
		"project":   project,
	}
	switch {
	case image:
		env["requestType"] = "image_gen"
		env["requestId"] = fmt.Sprintf("image_gen/%d/%s/12", time.Now().UnixMilli(), newUUID())
	case webSearch:
		env["requestType"] = "web_search"
	default:
		env["requestType"] = "agent"
		env["requestId"] = "agent-" + newUUID()
		if sid, _ := stringOf(inner["sessionId"]); strings.TrimSpace(sid) == "" {
			inner["sessionId"], _ = json.Marshal(sessionID(inner["contents"]))
		}
	}
	env["request"] = inner
	return json.Marshal(env)
}

func sessionID(contents json.RawMessage) string {
	if h := openingHash(contents); h != "" {
		return h
	}
	n, _ := rand.Int(rand.Reader, big.NewInt(9_000_000_000_000_000_000))
	return "-" + n.String()
}

func openingHash(contents json.RawMessage) string {
	var turns []struct {
		Role  string `json:"role"`
		Parts []struct {
			Text string `json:"text"`
		} `json:"parts"`
	}
	_ = json.Unmarshal(contents, &turns)
	for _, t := range turns {
		if t.Role != "user" {
			continue
		}
		for _, p := range t.Parts {
			if p.Text == "" {
				continue
			}
			sum := sha256.Sum256([]byte(p.Text))
			return "-" + strconv.FormatInt(int64(binary.BigEndian.Uint64(sum[:8])&0x7FFFFFFFFFFFFFFF), 10)
		}
	}
	return ""
}

func setFunctionCallingMode(inner map[string]json.RawMessage, mode string) {
	tc, _ := object(inner["toolConfig"])
	if tc == nil {
		tc = map[string]json.RawMessage{}
	}
	fc, _ := object(tc["functionCallingConfig"])
	if fc == nil {
		fc = map[string]json.RawMessage{}
	}
	fc["mode"], _ = json.Marshal(mode)
	tc["functionCallingConfig"], _ = json.Marshal(fc)
	inner["toolConfig"], _ = json.Marshal(tc)
}

// functionResponsesAsModel gives each turn that holds only function responses the model role, the
// way Cloud Code's Gemini models take tool results from Antigravity.
func functionResponsesAsModel(inner map[string]json.RawMessage) {
	var turns []map[string]json.RawMessage
	if json.Unmarshal(inner["contents"], &turns) != nil {
		return
	}
	changed := false
	for _, t := range turns {
		var parts []map[string]json.RawMessage
		if json.Unmarshal(t["parts"], &parts) != nil || len(parts) == 0 {
			continue
		}
		all := true
		for _, p := range parts {
			if _, ok := p["functionResponse"]; !ok {
				all = false
				break
			}
		}
		if role, _ := stringOf(t["role"]); all && role != "model" {
			t["role"] = json.RawMessage(`"model"`)
			changed = true
		}
	}
	if changed {
		inner["contents"], _ = json.Marshal(turns)
	}
}

// Cloud Code refuses a request that ends with a model turn ("Requests ending with a model turn are
// not supported").
func userBoundaries(inner map[string]json.RawMessage) {
	var turns []map[string]json.RawMessage
	if json.Unmarshal(inner["contents"], &turns) != nil || len(turns) == 0 {
		return
	}
	role := func(t map[string]json.RawMessage) string { r, _ := stringOf(t["role"]); return r }
	parts := func(t map[string]json.RawMessage) []map[string]json.RawMessage {
		var p []map[string]json.RawMessage
		_ = json.Unmarshal(t["parts"], &p)
		return p
	}
	isModel := func(t map[string]json.RawMessage) bool { r := role(t); return r == "model" || r == "assistant" }
	thoughtOnly := func(t map[string]json.RawMessage) bool {
		ps := parts(t)
		if !isModel(t) || len(ps) == 0 {
			return false
		}
		for _, p := range ps {
			_, call := p["functionCall"]
			_, resp := p["functionResponse"]
			if string(p["thought"]) != "true" || call || resp {
				return false
			}
		}
		return true
	}
	answersCalls := func(t map[string]json.RawMessage) bool {
		has := false
		for _, p := range parts(t) {
			fr, ok := object(p["functionResponse"])
			if !ok {
				continue
			}
			has = true
			var nested []map[string]json.RawMessage
			_ = json.Unmarshal(fr["parts"], &nested)
			for _, n := range nested {
				for _, k := range []string{"inlineData", "inline_data", "fileData", "file_data"} {
					if _, media := n[k]; media {
						return false
					}
				}
			}
		}
		return has
	}
	n := len(turns)
	for n > 1 && thoughtOnly(turns[n-1]) {
		n--
	}
	changed := n != len(turns)
	turns = turns[:n]
	empty := map[string]json.RawMessage{"role": json.RawMessage(`"user"`), "parts": json.RawMessage(`[{"text":""}]`)}
	if role(turns[0]) == "model" {
		turns = append([]map[string]json.RawMessage{empty}, turns...)
		changed = true
	}
	if last := turns[len(turns)-1]; isModel(last) && !answersCalls(last) {
		turns = append(turns, empty)
		changed = true
	}
	if changed {
		inner["contents"], _ = json.Marshal(turns)
	}
}

func object(raw json.RawMessage) (map[string]json.RawMessage, bool) {
	var m map[string]json.RawMessage
	if len(raw) == 0 || json.Unmarshal(raw, &m) != nil || m == nil {
		return nil, false
	}
	return m, true
}

func stringOf(raw json.RawMessage) (string, bool) {
	var s string
	return s, len(raw) > 0 && json.Unmarshal(raw, &s) == nil
}

func dropLoss(losses []llm.Loss, path string) []llm.Loss {
	out := losses[:0]
	for _, l := range losses {
		if l.Path != path {
			out = append(out, l)
		}
	}
	return out
}

func newUUID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}
