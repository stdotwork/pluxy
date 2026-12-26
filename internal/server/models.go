package server

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/stdotwork/pluxy/internal/route"
	"github.com/stdotwork/pluxy/sdk/llm"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

const (
	defaultMaxInputTokens  = 200000
	defaultMaxOutputTokens = 64000
)

func serveModels(mux *http.ServeMux, src Source, keys *throttle) {
	list := func(google bool, write func(w http.ResponseWriter, r *http.Request, models []route.ServedModel)) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			g, release := src.Acquire()
			defer release()
			if e := keys.refused(g.Config, r, google); e != nil {
				f := chatFormat
				switch {
				case google:
					f = geminiFormat
				case anthropicClient(r):
					f = messagesFormat
				}
				f.writeError(w, e)
				return
			}
			if !google && codexCatalog(r) {
				serveCodexModels(w, r, g)
				return
			}
			write(w, r, g.Router.ServedModelsTo(r.Context(), g.callerOf(r)))
		}
	}
	byClient := func(other, google func(w http.ResponseWriter, r *http.Request, models []route.ServedModel)) http.HandlerFunc {
		others, googles := list(false, other), list(true, google)
		return func(w http.ResponseWriter, r *http.Request) {
			if googleClient(r) && !codexCatalog(r) {
				googles(w, r)
				return
			}
			others(w, r)
		}
	}
	geminiList := func(w http.ResponseWriter, r *http.Request, models []route.ServedModel) {
		start, end, e := geminiPage(r.URL.Query(), len(models))
		if e != nil {
			writeGeminiError(w, e)
			return
		}
		out := make([]map[string]any, 0, end-start)
		for _, m := range models[start:end] {
			out = append(out, geminiModel(m.Model, true))
		}
		reply := map[string]any{"models": out}
		if end < len(models) {
			reply["nextPageToken"] = strconv.Itoa(end)
		}
		writeList(w, http.StatusOK, reply)
	}
	geminiGet := func(w http.ResponseWriter, r *http.Request, models []route.ServedModel) {
		name := r.PathValue("model")
		for _, m := range models {
			if n := cmp.Or(m.Name, m.ID); route.SameModel(n, name) || route.SameModel(n, "models/"+name) {
				writeList(w, http.StatusOK, geminiModel(m.Model, false))
				return
			}
		}
		writeGeminiError(w, &llm.Error{Code: llm.CodeNotFound, Status: http.StatusNotFound,
			Message: "models/" + strings.TrimPrefix(name, "models/") + " is not found"})
	}
	mux.HandleFunc("GET /v1/models", accessLog(byClient(func(w http.ResponseWriter, r *http.Request, models []route.ServedModel) {
		if anthropicClient(r) {
			reply, e := anthropicList(r.URL.Query(), anthropicModels(models))
			if e != nil {
				messagesFormat.writeError(w, e)
				return
			}
			writeList(w, http.StatusOK, reply)
			return
		}
		data := make([]map[string]any, len(models))
		for i, m := range models {
			data[i] = openAIModel(m, grokClient(r))
		}
		writeList(w, http.StatusOK, map[string]any{"object": "list", "data": data})
	}, geminiList)))
	mux.HandleFunc("GET /v1/models/{model...}", accessLog(byClient(func(w http.ResponseWriter, r *http.Request, models []route.ServedModel) {
		id := r.PathValue("model")
		if anthropicClient(r) {
			if i := slices.IndexFunc(models, func(m route.ServedModel) bool { return route.SameModel(m.ID, id) }); i >= 0 {
				writeList(w, http.StatusOK, anthropicEntry(models[i]))
				return
			}
			messagesFormat.writeError(w, &llm.Error{Code: llm.CodeNotFound, Status: http.StatusNotFound, Scope: llm.ScopeRequest,
				Message: "model: " + id})
			return
		}
		for _, m := range models {
			if route.SameModel(m.ID, id) {
				writeList(w, http.StatusOK, openAIModel(m, grokClient(r)))
				return
			}
		}
		writeList(w, http.StatusNotFound, map[string]any{"error": map[string]string{
			"message": "Model not found", "type": "invalid_request_error", "code": "model_not_found"}})
	}, geminiGet)))
	mux.HandleFunc("GET /v1beta/models", accessLog(list(true, geminiList)))
	mux.HandleFunc("GET /v1beta/models/{model...}", accessLog(list(true, geminiGet)))
}

const (
	geminiDefaultPageSize = 50
	geminiMaxPageSize     = 1000
)

func geminiPage(query url.Values, total int) (start, end int, e *llm.Error) {
	number := func(name string) (int, *llm.Error) {
		v := query.Get(name)
		if v == "" {
			return 0, nil
		}
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 {
			return 0, &llm.Error{Code: llm.CodeInvalidRequest, Status: http.StatusBadRequest, Scope: llm.ScopeRequest,
				Message: "invalid " + name + " " + strconv.Quote(v)}
		}
		return n, nil
	}
	size, e := number("pageSize")
	if e != nil {
		return 0, 0, e
	}
	start, e = number("pageToken")
	if e != nil {
		return 0, 0, e
	}
	start = min(start, total)
	size = min(cmp.Or(size, geminiDefaultPageSize), geminiMaxPageSize)
	return start, min(start+size, total), nil
}

func writeGeminiError(w http.ResponseWriter, e *llm.Error) {
	status, body := geminiFormat.errorBody(e)
	writeList(w, status, json.RawMessage(body))
}

const codexModelsFormat = "codex.models"

func serveCodexModels(w http.ResponseWriter, r *http.Request, g *Generation) {
	version := r.URL.Query().Get("client_version")
	caller := g.callerOf(r)
	served := g.Router.ServedModelsWithoutRenewal(r.Context(), caller)
	var own []catalogEntry
	if extension, account := codexAccount(g); account != nil {
		if g.Endpoint == nil {
			chatFormat.writeError(w, &llm.Error{Code: llm.CodeNotFound, Status: http.StatusNotFound, Message: "this endpoint is not served"})
			return
		}
		reply := &bufferedReply{header: http.Header{}}
		writeEndpointReply(reply, r, g.Endpoint(r.Context(), extension, *account, codexCatalogRequest(r.Context(), g, caller, extension, version)), codexModelsFormat, chatFormat, nil, false)
		if reply.status != http.StatusOK {
			reply.forward(w)
			return
		}
		entries, ok := parseCatalogEntries(reply.body.Bytes())
		if !ok {
			chatFormat.writeError(w, &llm.Error{Code: llm.CodeExtensionProtocol, Message: "the extension's Codex model list is not a list of models"})
			return
		}
		own = entries
	}
	writeList(w, http.StatusOK, json.RawMessage(mergeCodexCatalog(own, served, version)))
}

func codexAccount(g *Generation) (string, *protocol.Account) {
	for _, a := range g.Router.Accounts() {
		if slices.Contains(g.info(a.Extension).ModelLists, codexModelsFormat) {
			return a.Extension, &protocol.Account{ID: a.ID}
		}
	}
	return "", nil
}

func codexCatalogRequest(ctx context.Context, g *Generation, caller route.Caller, extension, version string) llm.Request {
	models := make([]map[string]any, 0)
	entries := g.Router.NativeEntries(ctx, extension, protocol.NativeModelsCodex)
	for _, n := range g.Router.ModelNames(ctx, caller, extension) {
		model := map[string]any{"name": n.Public, "upstream": n.Upstream}
		if entry, ok := entries[n.Upstream]; ok {
			model["entry"] = entry
		}
		if n.DisplayName != "" {
			model["display_name"] = n.DisplayName
		}
		if n.OtherExtension {
			model["non_codex"] = true
		}
		models = append(models, model)
	}
	body, _ := json.Marshal(map[string]any{"client_version": version, "models": models})
	return llm.Request{Native: &llm.Native{Format: codexModelsFormat, Body: body}}
}

func anthropicClient(r *http.Request) bool {
	return r.Header.Get("Anthropic-Version") != "" || strings.HasPrefix(r.Header.Get("User-Agent"), "claude-cli")
}

func codexCatalog(r *http.Request) bool {
	return r.URL.Path == "/v1/models" && r.URL.Query().Has("client_version")
}

func googleClient(r *http.Request) bool {
	return !anthropicClient(r) && (r.Header.Get("X-Goog-Api-Key") != "" || r.Header.Get("X-Goog-Api-Client") != "" || r.URL.Query().Has("key"))
}

func grokClient(r *http.Request) bool {
	return strings.Contains(r.Header.Get("User-Agent"), "grok-shell")
}

const grokBackend = "responses"

var grokEfforts = append([]string{"none"}, llm.ThinkingLevels...)

func openAIModel(m route.ServedModel, grok bool) map[string]any {
	out := map[string]any{"id": m.ID, "object": "model", "owned_by": m.OwnedBy}
	if m.Created > 0 {
		out["created"] = m.Created
	}
	if m.ContextLength > 0 {
		out["context_length"] = m.ContextLength
	}
	if m.MaxOutputTokens > 0 {
		out["max_output_tokens"] = m.MaxOutputTokens
	}
	if m.Capabilities != nil {
		out["capabilities"] = m.Capabilities
		if len(m.Capabilities.ReasoningLevels) > 0 {
			out["supported_reasoning_levels"] = m.Capabilities.ReasoningLevels
		}
	}
	if modalities := inputModalities(m); len(modalities) > 0 {
		out["input_modalities"] = modalities
	}
	if m.From != "" {
		out["from"] = m.From
	}
	if grok {
		grokFields(out, m)
	}
	return out
}

func inputModalities(m route.ServedModel) []string {
	if len(m.InputModalities) > 0 {
		out := make([]string, 0, len(m.InputModalities))
		for _, v := range m.InputModalities {
			if l := strings.ToLower(v); !slices.Contains(out, l) {
				out = append(out, l)
			}
		}
		return out
	}
	if m.AcceptsImages() {
		return []string{"text", "image"}
	}
	if m.Capabilities != nil {
		return []string{"text"}
	}
	return nil
}

func grokFields(out map[string]any, m route.ServedModel) {
	out["api_backend"] = grokBackend
	if m.ContextLength > 0 {
		out["context_window"] = m.ContextLength
	}
	if m.Capabilities == nil {
		return
	}
	efforts := []string{}
	for _, l := range m.Capabilities.ReasoningLevels {
		if slices.Contains(grokEfforts, l) && !slices.Contains(efforts, l) {
			efforts = append(efforts, l)
		}
	}
	if len(efforts) > 0 {
		out["reasoning_efforts"] = efforts
	}
}

type anthropicModel struct {
	Type           string          `json:"type"`
	ID             string          `json:"id"`
	DisplayName    string          `json:"display_name"`
	Description    string          `json:"description,omitempty"`
	CreatedAt      string          `json:"created_at"`
	Lifecycle      string          `json:"lifecycle"`
	DeprecatedAt   *string         `json:"deprecated_at"`
	RetiresAt      *string         `json:"retires_at"`
	Line           *string         `json:"line"`
	MaxInputTokens int             `json:"max_input_tokens"`
	MaxTokens      int             `json:"max_tokens"`
	Capabilities   json.RawMessage `json:"capabilities"`
	Object         string          `json:"object"`
	OwnedBy        string          `json:"owned_by"`
	created        time.Time
}

const (
	anthropicDefaultLimit = 20
	anthropicMaxLimit     = 1000
)

var anthropicLifecycles = []string{"active", "deprecated", "retired"}

func anthropicModels(models []route.ServedModel) []anthropicModel {
	out := make([]anthropicModel, 0, len(models))
	for _, m := range models {
		out = append(out, anthropicEntry(m))
	}
	slices.SortStableFunc(out, func(a, b anthropicModel) int {
		return cmp.Or(b.created.Compare(a.created), strings.Compare(a.ID, b.ID))
	})
	return out
}

func anthropicEntry(m route.ServedModel) anthropicModel {
	var native struct {
		CreatedAt    string          `json:"created_at"`
		Lifecycle    string          `json:"lifecycle"`
		DeprecatedAt string          `json:"deprecated_at"`
		RetiresAt    string          `json:"retires_at"`
		Line         *string         `json:"line"`
		Capabilities json.RawMessage `json:"capabilities"`
	}
	entry := m.Native != nil && m.Native.Format == protocol.NativeModelsAnthropic && json.Unmarshal(m.Native.Entry, &native) == nil
	listed := entry || m.NativeFormat == protocol.NativeModelsAnthropic
	out := anthropicModel{Type: "model", ID: m.ID, DisplayName: cmp.Or(m.DisplayName, m.ID), Description: m.Description,
		Object: "model", OwnedBy: m.OwnedBy, Line: native.Line,
		MaxInputTokens: cmp.Or(m.ContextLength, defaultMaxInputTokens),
		MaxTokens:      cmp.Or(m.MaxCompletionTokens, defaultMaxOutputTokens)}
	out.created = time.Unix(m.Created, 0).UTC()
	var deprecated time.Time
	if listed {
		if t, ok := rfc3339(native.CreatedAt); ok {
			out.created = t
		}
		deprecated, _ = rfc3339(native.DeprecatedAt)
	} else if m.Capabilities != nil && m.Capabilities.DeprecatedAt > 0 {
		deprecated = time.Unix(m.Capabilities.DeprecatedAt, 0).UTC()
	}
	out.CreatedAt = out.created.Format(time.RFC3339)
	if !deprecated.IsZero() {
		out.DeprecatedAt = new(deprecated.Format(time.RFC3339))
	}
	if t, ok := rfc3339(native.RetiresAt); ok {
		out.RetiresAt = new(t.Format(time.RFC3339))
	}
	out.Lifecycle = native.Lifecycle
	if !slices.Contains(anthropicLifecycles, out.Lifecycle) {
		out.Lifecycle = "active"
		if out.DeprecatedAt != nil {
			out.Lifecycle = "deprecated"
		}
	}
	switch {
	case listed:
		out.Capabilities = relayedCapabilities(native.Capabilities)
	case m.ListUnread:
		out.Capabilities = json.RawMessage("null")
	default:
		out.Capabilities = anthropicCapabilities(m.Capabilities)
	}
	return out
}

func rfc3339(s string) (time.Time, bool) {
	t, err := time.Parse(time.RFC3339Nano, s)
	return t.UTC(), err == nil
}

var noSupport = json.RawMessage(`{"supported":false}`)

func relayedCapabilities(listed json.RawMessage) json.RawMessage {
	var c map[string]json.RawMessage
	if json.Unmarshal(listed, &c) != nil || c == nil {
		return json.RawMessage("null")
	}
	c["batch"] = noSupport
	b, _ := json.Marshal(c)
	return b
}

func anthropicCapabilities(c *protocol.ModelCapabilities) json.RawMessage {
	if c == nil {
		return json.RawMessage("null")
	}
	support := func(b bool) map[string]bool { return map[string]bool{"supported": b} }
	effort := map[string]any{"supported": false}
	for _, level := range []string{"low", "medium", "high", "xhigh", "max"} {
		has := c.Reasoning && slices.Contains(c.ReasoningLevels, level)
		effort[level] = support(has)
		effort["supported"] = effort["supported"].(bool) || has
	}
	b, _ := json.Marshal(map[string]any{
		"batch":              noSupport,
		"citations":          noSupport,
		"code_execution":     noSupport,
		"context_management": map[string]any{"supported": true, "clear_thinking_20251015": noSupport, "clear_tool_uses_20250919": map[string]bool{"supported": true}, "compact_20260112": noSupport},
		"effort":             effort,
		"image_input":        support(c.Vision),
		"pdf_input":          support(c.PDF),
		"server_tools":       map[string]any{"supported": false, "code_execution": noSupport, "web_search": noSupport},
		"structured_outputs": support(c.StructuredOutput),
		"thinking": map[string]any{"supported": c.Reasoning, "types": map[string]any{
			"adaptive": support(c.Reasoning), "between_tools": noSupport, "disabled": support(true), "enabled": support(c.Reasoning)}},
	})
	return b
}

func anthropicList(q url.Values, models []anthropicModel) (map[string]any, *llm.Error) {
	invalid := func(msg string) *llm.Error {
		return &llm.Error{Code: llm.CodeInvalidRequest, Status: http.StatusBadRequest, Scope: llm.ScopeRequest, Message: msg}
	}
	limit := anthropicDefaultLimit
	if v := q.Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > anthropicMaxLimit {
			return nil, invalid(fmt.Sprintf("limit: must be a whole number from 1 to %d", anthropicMaxLimit))
		}
		limit = n
	}
	var stages []string
	for _, v := range append(q["lifecycle"], q["lifecycle[]"]...) {
		for s := range strings.SplitSeq(v, ",") {
			if !slices.Contains(anthropicLifecycles, s) {
				return nil, invalid(fmt.Sprintf("lifecycle: %q is not one of active, deprecated, retired", s))
			}
			stages = append(stages, s)
		}
	}
	if len(stages) > len(anthropicLifecycles) {
		return nil, invalid("lifecycle: at most 3 values")
	}
	if len(stages) == 0 {
		stages = anthropicLifecycles[:2]
	}
	models = slices.DeleteFunc(slices.Clone(models), func(m anthropicModel) bool { return !slices.Contains(stages, m.Lifecycle) })

	after, before := q.Get("after_id"), q.Get("before_id")
	if after != "" && before != "" {
		return nil, invalid("after_id and before_id cannot both be given")
	}
	cursor := func(name, id string) (int, *llm.Error) {
		i := slices.IndexFunc(models, func(m anthropicModel) bool { return m.ID == id })
		if i < 0 {
			return 0, invalid(fmt.Sprintf("%s: no model %q in the list", name, id))
		}
		return i, nil
	}
	start, end := 0, min(limit, len(models))
	more := end < len(models)
	switch {
	case after != "":
		i, e := cursor("after_id", after)
		if e != nil {
			return nil, e
		}
		start, end = i+1, min(i+1+limit, len(models))
		more = end < len(models)
	case before != "":
		i, e := cursor("before_id", before)
		if e != nil {
			return nil, e
		}
		start, end = max(i-limit, 0), i
		more = start > 0
	}
	page := models[start:end]
	reply := map[string]any{"data": page, "has_more": more, "first_id": nil, "last_id": nil}
	if len(page) > 0 {
		reply["first_id"], reply["last_id"] = page[0].ID, page[len(page)-1].ID
	}
	return reply, nil
}

func geminiModel(m protocol.Model, inList bool) map[string]any {
	name := cmp.Or(m.Name, m.ID)
	out := map[string]any{"name": name}
	if !strings.HasPrefix(name, "models/") {
		out["name"] = "models/" + name
	}
	set := func(k, v string) {
		if v != "" {
			out[k] = v
		}
	}
	set("version", m.Version)
	set("displayName", m.DisplayName)
	set("description", m.Description)
	if n := cmp.Or(m.InputTokenLimit, m.ContextLength); n > 0 {
		out["inputTokenLimit"] = n
	}
	if n := cmp.Or(m.OutputTokenLimit, m.MaxCompletionTokens); n > 0 {
		out["outputTokenLimit"] = n
	}
	for k, v := range map[string][]string{"supportedGenerationMethods": m.GenerationMethods,
		"supportedInputModalities": m.InputModalities, "supportedOutputModalities": m.OutputModalities} {
		if len(v) > 0 {
			out[k] = v
		}
	}
	if inList {
		if out["displayName"] == nil {
			out["displayName"] = name
		}
		if out["description"] == nil {
			out["description"] = name
		}
		if out["supportedGenerationMethods"] == nil {
			out["supportedGenerationMethods"] = []string{"generateContent"}
		}
	}
	return out
}

func writeList(w http.ResponseWriter, status int, v any) {
	b, err := json.Marshal(v)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_, _ = w.Write(b)
}
