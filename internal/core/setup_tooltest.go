package core

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/stdotwork/pluxy/internal/events"
	"github.com/stdotwork/pluxy/internal/manage/respond"
	"github.com/stdotwork/pluxy/internal/scrub"
	"github.com/stdotwork/pluxy/internal/server"
	"github.com/stdotwork/pluxy/internal/thismachine"
	"github.com/stdotwork/pluxy/internal/usage"
	"github.com/stdotwork/pluxy/management"
	"github.com/stdotwork/pluxy/sdk/protocol"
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

func ClientAddon(tool string) string { return clientPackages[tool] }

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
	case "codex", "pi", "omp", "grok-build":
		api, endpoint = "responses", "/v1/responses"
		payload = map[string]any{
			"model":             model,
			"input":             toolTestPrompt,
			"max_output_tokens": toolTestMaxTokens,
		}
	case "gemini-cli":
		api, endpoint = "gemini", "/v1beta/models/"+url.PathEscape(model)+":generateContent"
		payload = map[string]any{
			"contents":         []map[string]any{{"role": "user", "parts": []map[string]string{{"text": toolTestPrompt}}}},
			"generationConfig": map[string]any{"maxOutputTokens": toolTestMaxTokens},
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

func (c *Core) toolAddressProblem(id, address string) string {
	saved, err := url.Parse(address)
	if err != nil || saved.Hostname() == "" || (saved.Scheme != "http" && saved.Scheme != "https") {
		return "the saved API address is missing or invalid"
	}
	listen, tls := c.setupCoreTarget()
	_, port, err := net.SplitHostPort(listen)
	if err != nil || port == "" || port == "0" {
		return ""
	}
	if pointsAtCore(id, address, coreAddress(listen, tls)) || !thismachine.Has(saved.Hostname()) {
		return ""
	}
	record, err := c.setup.record(id)
	if err == nil && record != nil && !record.AgentToolsOnly {
		return fmt.Sprintf("the saved local address differs from pluxy's listening address. "+
			"If you use a forwarder, run pluxy tool test %s with --model or --key-id to test inside pluxy without checking the address", id)
	}
	return ""
}

func (c *Core) toolTestInputs(ctx context.Context, spec clientProbeSpec, keyID, model string) (string, string, error) {
	id := spec.id
	keys := c.Config().ClientKeys
	if keyID != "" {
		i := slices.IndexFunc(keys, func(k string) bool { return c.keyID(k) == keyID })
		if i < 0 {
			return "", "", &editError{http.StatusNotFound, "not_found", fmt.Sprintf("no client key %q", keyID)}
		}
		if model == "" {
			_, read, _ := c.readTool(ctx, id, spec.name, userHomeDir())
			model = checkedFileModel(read.fileModel(id))
		}
		if model == "" {
			model = c.clientModel(ctx, id, "").model
		}
		if model == "" {
			return "", "", &editError{http.StatusUnprocessableEntity, "invalid_request",
				"no model to test with: pass model or add an account that serves one"}
		}
		return keys[i], model, nil
	}

	_, read, err := c.readTool(ctx, id, spec.name, userHomeDir())
	if errors.Is(err, errAddonNotInstalled) {
		return "", "", &editError{http.StatusConflict, "conflict", fmt.Sprintf(
			"%s needs the %s add-on to check its settings. Run pluxy tool connect %[3]s or use pluxy tool test %[3]s with --key-id", spec.name, clientPackages[id], id)}
	}
	if err != nil {
		return "", "", fileError(err)
	}
	if read.State == stateRefused {
		return "", "", &editError{http.StatusUnprocessableEntity, "refused",
			fmt.Sprintf("pluxy could not read %s's saved settings", spec.name)}
	}
	reconnect := func(why string) string {
		return fmt.Sprintf("%s: %s. Run pluxy tool connect %s, then restart %s", spec.name, why, id, spec.name)
	}
	mismatch := func(why string) error {
		return &editError{http.StatusUnprocessableEntity, "needs_connect", reconnect(why)}
	}
	if model == "" {
		if why := c.toolAddressProblem(id, read.BaseURL); why != "" {
			return "", "", mismatch(why)
		}
	}
	if read.KeySHA256 == "" {
		return "", "", mismatch("pluxy could not find a saved client key")
	}
	i := slices.IndexFunc(keys, func(k string) bool { return keySHA256(k) == read.KeySHA256 })
	if i < 0 {
		return "", "", mismatch("the saved client key does not match any key on this pluxy")
	}
	if model != "" {
		return keys[i], model, nil
	}
	model = checkedFileModel(read.fileModel(id))
	if model == "" {
		return "", "", mismatch("the saved model is missing or invalid")
	}
	if !slices.Contains(modelIDs(usableModels(id, c.modelsForTool(ctx, id))), model) {
		message := fmt.Sprintf("%s: no account on this computer can serve %s. To switch models, run pluxy tool connect %s --model <name>, then restart %s", spec.name, model, id, spec.name)
		if c.node != nil && c.node.Status().State == management.LinkLinked {
			message += ". To keep this model, ask whoever runs your home to check this computer's account access in Devices"
		}
		return "", "", &editError{http.StatusUnprocessableEntity, "unserved", message}
	}
	if read.State != stateConfigured {
		return "", "", mismatch("the saved settings are incomplete for this pluxy or point somewhere else")
	}
	return keys[i], model, nil
}

func (c *Core) TestClient(ctx context.Context, tool, keyID, model string) (management.ClientTestResult, error) {
	id, spec, err := resolveTestTool(tool)
	if err != nil {
		return management.ClientTestResult{}, err
	}

	key, model, err := c.toolTestInputs(ctx, spec, keyID, model)
	if err != nil {
		return management.ClientTestResult{}, err
	}
	kv := c.keyView(key)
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
		res.Reply = cutAtWord(strings.TrimSpace(replyText), toolTestReplyLimit)
	} else {
		errText := extractToolTestError(status, rec.body.Bytes())
		errText = protocol.RemovePieces(scrub.Text(errText), key)
		res.Error = cutAtWord(strings.TrimSpace(errText), toolTestErrorLimit)
	}
	return res, nil
}

func cutAtWord(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	cut := r[:n]
	if i := lastSpace(cut); i > n/2 {
		cut = cut[:i]
	}
	return strings.TrimRightFunc(string(cut), func(c rune) bool { return unicode.IsSpace(c) || unicode.IsPunct(c) }) + "…"
}

func lastSpace(r []rune) int {
	for i := len(r) - 1; i >= 0; i-- {
		if unicode.IsSpace(r[i]) {
			return i
		}
	}
	return -1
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
	case "gemini":
		var resp struct {
			Candidates []struct {
				Content struct {
					Parts []struct {
						Text string `json:"text"`
					} `json:"parts"`
				} `json:"content"`
			} `json:"candidates"`
		}
		if json.Unmarshal(body, &resp) != nil || len(resp.Candidates) == 0 {
			return ""
		}
		var b strings.Builder
		for _, p := range resp.Candidates[0].Content.Parts {
			b.WriteString(p.Text)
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
		if !respond.ReadOptional(w, r, &req) {
			return
		}
		model, err := checkClientModel(req.Model)
		if err != nil {
			respond.Error(w, http.StatusBadRequest, "invalid_request", err.Error())
			return
		}
		res, err := c.TestClient(r.Context(), r.PathValue("id"), strings.TrimSpace(req.KeyID), model)
		if err != nil {
			c.writeChangeError(w, err)
			return
		}
		respond.JSON(w, http.StatusOK, management.ClientTestReply{Result: res})
	})
}

func checkedFileModel(m string) string {
	if m == "" || m == ModelPlaceholder {
		return ""
	}
	checked, err := checkClientModel(m)
	if err != nil {
		return ""
	}
	return checked
}
