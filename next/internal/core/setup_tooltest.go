package core

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/stdotwork/pluxy/next/internal/events"
	"github.com/stdotwork/pluxy/next/internal/manage"
	"github.com/stdotwork/pluxy/next/internal/scrub"
	"github.com/stdotwork/pluxy/next/internal/server"
	"github.com/stdotwork/pluxy/next/internal/usage"
	"github.com/stdotwork/pluxy/next/management"
	"github.com/stdotwork/pluxy/next/protocol"
)

const (
	toolTestTimeout    = 60 * time.Second
	toolTestReplyLimit = 200
	toolTestErrorLimit = 300
	toolTestMaxTokens  = 16
	toolTestPrompt     = "Hi"
)

func ClientToolName(tool string) string {
	if _, spec, err := resolveTestTool(tool); err == nil {
		return spec.name
	}
	return ""
}

func resolveTestTool(tool string) (string, clientProbeSpec, error) {
	id, ok := clientSnippetID(tool)
	if !ok {
		norm := strings.ToLower(strings.TrimSpace(tool))
		if spec, found := clientSpecByID(norm); found {
			return spec.id, spec, nil
		}
		return "", clientProbeSpec{}, &editError{http.StatusNotFound, "not_found",
			fmt.Sprintf("unknown coding tool %q (known: %s)", tool, strings.Join(knownToolIDs(), ", "))}
	}
	spec, _ := clientSpecByID(id)
	return id, spec, nil
}

func knownToolIDs() []string {
	out := make([]string, len(clientSpecs))
	for i, s := range clientSpecs {
		out[i] = s.id
	}
	return out
}

func toolSettingsPath(id string) string {
	switch id {
	case "claude-code":
		return "~/.claude/settings.json"
	case "codex":
		return "~/.codex/config.toml"
	default:
		return ""
	}
}

func toolFileToken(id string, data []byte) string {
	switch id {
	case "claude-code":
		return claudeToken(data)
	case "codex":
		return codexToken(data)
	default:
		return ""
	}
}

func toolFileModel(id string, data []byte) string {
	var m string
	switch id {
	case "claude-code":
		m = claudeModel(data)
	case "codex":
		m = codexModel(data)
	default:
		return ""
	}
	if m == "" || m == ModelPlaceholder {
		return ""
	}
	checked, err := checkClientModel(m)
	if err != nil {
		return ""
	}
	return checked
}

func claudeModel(b []byte) string {
	root, err := claudeSettings(b)
	if err != nil {
		return ""
	}
	str := func(o jsonObj, k string) string {
		v, ok := o.get(k)
		if !ok {
			return ""
		}
		var s string
		if json.Unmarshal(v, &s) != nil {
			return ""
		}
		return strings.TrimSpace(s)
	}
	env, _, _ := root.sub("env")
	explicit := cmp.Or(str(env, "ANTHROPIC_MODEL"), str(root, "model"))
	m := withoutContextSuffix(cmp.Or(explicit, "sonnet"))
	if tier, ok := claudeAliasTiers[strings.ToLower(m)]; ok {
		if mapped := str(env, "ANTHROPIC_DEFAULT_"+tier+"_MODEL"); mapped != "" {
			return withoutContextSuffix(mapped)
		}
	}
	if explicit == "" {
		return ""
	}
	return m
}

func withoutContextSuffix(model string) string {
	return strings.TrimSpace(strings.TrimSuffix(model, "[1m]"))
}

var claudeAliasTiers = map[string]string{
	"best":     "OPUS",
	"opus":     "OPUS",
	"sonnet":   "SONNET",
	"haiku":    "HAIKU",
	"fable":    "FABLE",
	"opusplan": "SONNET",
}

func codexModel(b []byte) string {
	p := parseCodexConfigTOML(b)
	if p.refused {
		return ""
	}
	return strings.TrimSpace(p.model)
}

func toolTestRequestSpec(id, model string) (api, endpoint string, body []byte, err error) {
	var payload any
	switch id {
	case "claude-code", "claude-desktop":
		api, endpoint = "messages", "/v1/messages"
		payload = map[string]any{
			"model":      model,
			"max_tokens": toolTestMaxTokens,
			"messages":   []map[string]string{{"role": "user", "content": toolTestPrompt}},
		}
	case "codex":
		api, endpoint = "responses", "/v1/responses"
		payload = map[string]any{
			"model":             model,
			"input":             toolTestPrompt,
			"max_output_tokens": toolTestMaxTokens,
		}
	default:
		api, endpoint = "chat", "/v1/chat/completions"
		payload = map[string]any{
			"model":      model,
			"max_tokens": toolTestMaxTokens,
			"messages":   []map[string]string{{"role": "user", "content": toolTestPrompt}},
		}
	}
	body, err = json.Marshal(payload)
	return api, endpoint, body, err
}

type toolTestRecorder struct {
	header http.Header
	status int
	body   bytes.Buffer
}

func (r *toolTestRecorder) Header() http.Header {
	if r.header == nil {
		r.header = make(http.Header)
	}
	return r.header
}

func (r *toolTestRecorder) WriteHeader(code int) {
	if r.status == 0 {
		r.status = code
	}
}

func (r *toolTestRecorder) Write(p []byte) (int, error) {
	if r.status == 0 {
		r.status = http.StatusOK
	}
	return r.body.Write(p)
}

func (c *Core) TestClient(ctx context.Context, tool, keyID, model string) (management.ClientTestResult, error) {
	id, spec, err := resolveTestTool(tool)
	if err != nil {
		return management.ClientTestResult{}, err
	}

	var fileData []byte
	if settingsPath := toolSettingsPath(id); settingsPath != "" {
		f, openErr := openToolFile(userHomeDir(), settingsPath, false)
		if openErr != nil {
			if keyID == "" {
				return management.ClientTestResult{}, fileError(openErr)
			}
		} else {
			fileData = f.data
			f.close()
		}
	}

	keys := c.Config().ClientKeys
	var key string
	if keyID != "" {
		i := slices.IndexFunc(keys, func(k string) bool { return c.keyID(k) == keyID })
		if i < 0 {
			return management.ClientTestResult{}, &editError{http.StatusNotFound, "not_found", fmt.Sprintf("no client key with id %q", keyID)}
		}
		key = keys[i]
	} else if toolSettingsPath(id) != "" {
		token := toolFileToken(id, fileData)
		if token != "" {
			if i := slices.IndexFunc(keys, func(k string) bool { return sameSecret(k, token) }); i >= 0 {
				key = keys[i]
			}
		}
		if key == "" {
			return management.ClientTestResult{}, &editError{http.StatusUnprocessableEntity, "invalid_request",
				fmt.Sprintf("%s's settings hold no key pluxy knows; connect it first", spec.name)}
		}
	} else {
		return management.ClientTestResult{}, &editError{http.StatusUnprocessableEntity, "invalid_request",
			fmt.Sprintf("pluxy cannot tell which key %s sends; give key_id", spec.name)}
	}
	kv := c.keyView(key)

	if model == "" {
		model = toolFileModel(id, fileData)
	}
	if model == "" {
		model, _ = c.clientModel(ctx, id, "")
	}
	if model == "" {
		return management.ClientTestResult{}, &editError{http.StatusUnprocessableEntity, "invalid_request",
			"no model to test with: pass model or add an account that serves one"}
	}

	api, endpoint, payload, err := toolTestRequestSpec(id, model)
	if err != nil {
		return management.ClientTestResult{}, err
	}

	reqCtx, cancel := context.WithTimeout(ctx, toolTestTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, "http://127.0.0.1"+endpoint, bytes.NewReader(payload))
	if err != nil {
		return management.ClientTestResult{}, err
	}
	req.RemoteAddr = "127.0.0.1:0"
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+key)

	finished := c.events.Subscribe([]string{management.EventRequestFinished}, "")
	defer finished.Close()
	rec := &toolTestRecorder{}
	start := time.Now()
	server.WithClientIP(c.Config, server.NewHandler(c, c.Bindings())).ServeHTTP(rec, req)
	latency := time.Since(start).Milliseconds()
	trace := rec.Header().Get(server.TraceHeader)
	record := toolTestRecord(ctx, finished, trace)

	status := rec.status
	if status == 0 {
		status = http.StatusOK
	}
	ok := status >= 200 && status < 300
	res := management.ClientTestResult{
		OK:          ok,
		Tool:        id,
		API:         api,
		Model:       model,
		ServedModel: cmp.Or(rec.Header().Get(server.ModelHeader), record.ServedModel, record.UpstreamModel),
		Provider:    cmp.Or(rec.Header().Get(server.ProviderHeader), record.Provider),
		Account:     record.Account,
		AccountName: cmp.Or(record.AccountName, record.Account),
		RequestID:   trace,
		KeyID:       kv.ID,
		Key:         kv.Masked,
		Status:      status,
		LatencyMS:   latency,
	}
	if ok {
		replyText := extractToolTestReply(api, rec.body.Bytes())
		replyText = protocol.RemovePieces(replyText, key)
		res.Reply = truncateRunes(strings.TrimSpace(replyText), toolTestReplyLimit)
	} else {
		errText := extractToolTestError(status, rec.body.Bytes())
		errText = protocol.RemovePieces(scrub.Text(errText), key)
		res.Error = truncateRunes(strings.TrimSpace(errText), toolTestErrorLimit)
	}
	return res, nil
}

const toolTestRecordWait = 2 * time.Second

func toolTestRecord(ctx context.Context, finished *events.Subscription, trace string) usage.Event {
	if trace == "" {
		return usage.Event{}
	}
	wait := time.NewTimer(toolTestRecordWait)
	defer wait.Stop()
	for {
		select {
		case ev, ok := <-finished.Events():
			if !ok {
				return usage.Event{}
			}
			var rec usage.Event
			if json.Unmarshal(ev.Data, &rec) == nil && rec.ID == trace {
				return rec
			}
		case <-wait.C:
			return usage.Event{}
		case <-ctx.Done():
			return usage.Event{}
		}
	}
}

func extractToolTestReply(api string, body []byte) string {
	switch api {
	case "messages":
		var resp struct {
			Content []struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"content"`
		}
		if json.Unmarshal(body, &resp) != nil {
			return ""
		}
		var b strings.Builder
		for _, c := range resp.Content {
			if c.Type == "text" || c.Text != "" {
				b.WriteString(c.Text)
			}
		}
		return b.String()
	case "responses":
		var resp struct {
			OutputText string `json:"output_text"`
			Output     []struct {
				Type    string `json:"type"`
				Content []struct {
					Type string `json:"type"`
					Text string `json:"text"`
				} `json:"content"`
			} `json:"output"`
		}
		if json.Unmarshal(body, &resp) != nil {
			return ""
		}
		if resp.OutputText != "" {
			return resp.OutputText
		}
		var b strings.Builder
		for _, item := range resp.Output {
			for _, c := range item.Content {
				if c.Type == "output_text" || c.Type == "text" || c.Text != "" {
					b.WriteString(c.Text)
				}
			}
		}
		return b.String()
	default:
		var resp struct {
			Choices []struct {
				Message struct {
					Content string `json:"content"`
				} `json:"message"`
			} `json:"choices"`
		}
		if json.Unmarshal(body, &resp) != nil || len(resp.Choices) == 0 {
			return ""
		}
		return resp.Choices[0].Message.Content
	}
}

func extractToolTestError(status int, body []byte) string {
	var resp struct {
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
		Message string `json:"message"`
	}
	if json.Unmarshal(body, &resp) == nil {
		if m := strings.TrimSpace(resp.Error.Message); m != "" {
			return m
		}
		if m := strings.TrimSpace(resp.Message); m != "" {
			return m
		}
	}
	if s := strings.TrimSpace(string(body)); s != "" {
		return s
	}
	return http.StatusText(status)
}

func (c *Core) handleToolTest(m *server.Management) {
	m.Handle("POST /setup/clients/{id}/test", func(w http.ResponseWriter, r *http.Request) {
		var req management.ClientTestRequest
		if !manage.ReadOptionalJSON(w, r, &req) {
			return
		}
		model, err := checkClientModel(req.Model)
		if err != nil {
			manage.WriteError(w, http.StatusBadRequest, "invalid_request", err.Error())
			return
		}
		res, err := c.TestClient(r.Context(), r.PathValue("id"), strings.TrimSpace(req.KeyID), model)
		if err != nil {
			c.writeChangeError(w, err)
			return
		}
		manage.WriteJSON(w, http.StatusOK, management.ClientTestReply{Result: res})
	})
}
