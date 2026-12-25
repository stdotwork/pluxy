package main

import (
	"bytes"
	"context"
	"net/http"

	"github.com/stdotwork/pluxy/internal/jsonscan"
	"github.com/stdotwork/pluxy/sdk"
	"github.com/stdotwork/pluxy/sdk/llm"
)

const codexOriginator = "codex-tui"

func codexUserAgentFor(version string) string {
	return "codex-tui/" + version + " (Mac OS 26.5.2; arm64) iTerm.app/3.6.11 (codex-tui; " + version + ")"
}

func (s settings) clientVersion() string {
	if s.CodexClientVersion == "" {
		return codexClients.current()
	}
	return s.CodexClientVersion
}

func (s settings) userAgent() string {
	return codexUserAgentFor(s.clientVersion())
}

var passedHeaders = []string{
	"x-codex-beta-features", "version", "x-codex-turn-metadata", "x-codex-turn-state",
	"x-client-request-id", "x-codex-window-id", "thread-id", "session-id",
	"x-openai-internal-codex-responses-lite", "x-openai-subagent", "x-codex-parent-thread-id", "x-codex-exclude",
	"x-codex-exclude-stream-fields",
}

var client = sdk.NewClient()

func generate(ctx context.Context, call sdk.Call, out *sdk.Stream) error {
	ctx, s, a, err := accountFor(ctx, call.Account)
	if err != nil {
		return err
	}
	if a.siwc && codexClient(call.Request) {
		return siwcCodexClient()
	}
	ur, err := buildRequest(call.Request, call.Account.ID, s, a, false)
	if err != nil {
		return err
	}
	var resp *http.Response
	var refused []reasoningKey
	for {
		if resp, err = send(ctx, call, ur, ur.body, s, a, out); err != nil {
			return err
		}
		reportQuota(out, a, resp.Header)
		if !failed(resp) {
			break
		}
		e := replyError(resp, ur.model, s.ModelLevelCooling)
		resp.Body.Close()
		if !foreignReasoning(e) || call.Request.DropPolicy == llm.DropReject {
			return e
		}
		dropped, ok := ur.dropRefusedReasoning()
		if !ok {
			return e
		}
		refused = append(refused, dropped...)
	}
	defer resp.Body.Close()
	seenReasoning.remember(reasoningRefused, refused...)
	headers := llm.ExtractRateLimitHeaders(llm.FormatOpenAIResponses, resp.Header)
	rep := ur.repairs()
	rep.req = &call.Request
	if codexClient(call.Request) {
		rep.turnState = resp.Header.Get(turnStateKey)
	}
	rep.followQuota(out, a)
	return relay(ctx, resp, renamer{&reporting{Stream: out, tr: ur.tr, headers: headers, owner: ur.owner}, ur.names}, rep)
}

func post(ctx context.Context, cr llm.Request, ur *upstreamRequest, body []byte, s settings, a account) (*http.Response, error) {
	sendCtx := ctx
	if a.subscription && isChatGPTBackend(baseURL(s, a)) || isOpenAIAPI(baseURL(s, a)) {
		sendCtx = sdk.WithZstdBody(ctx)
	}
	req, err := http.NewRequestWithContext(sendCtx, http.MethodPost, baseURL(s, a)+"/responses", bytes.NewReader(body))
	if err != nil {
		return nil, &llm.Error{Code: llm.CodeInvalidRequest, Message: "bad base_url: " + err.Error(), Scope: llm.ScopeCredential}
	}
	setHeaders(req.Header, cr, ur, s, a)
	resp, err := client.Do(req)
	if err != nil {
		return nil, requestFailed(ctx, err)
	}
	return resp, nil
}

func failed(resp *http.Response) bool { return resp.StatusCode < 200 || resp.StatusCode > 299 }

func setHeaders(h http.Header, req llm.Request, ur *upstreamRequest, s settings, a account) {
	h.Set("Content-Type", "application/json")
	h.Set("Accept", "text/event-stream")
	h.Set("Authorization", "Bearer "+a.token)
	if a.siwc {
		setSIWCHeaders(h, ur.sessionID, s)
		return
	}
	if ur.sessionID != "" {
		h.Set("Session-Id", ur.sessionID)
	}
	setClientHeaders(h, req, ur, s, a)
	if h.Get(turnStateKey) == "" {
		if v := clientTurnState(ur.body); v != "" {
			h.Set(turnStateKey, v)
		}
	}
}

func clientTurnState(body []byte) string {
	var b struct {
		Metadata map[string]string `json:"client_metadata"`
	}
	_ = jsonscan.Unmarshal(body, &b)
	return b.Metadata[turnStateKey]
}

func setSIWCHeaders(h http.Header, sessionID string, s settings) {
	if sessionID != "" {
		h["session_id"] = []string{sessionID}
		h.Set("X-Client-Request-Id", sessionID)
	}
	h.Set("User-Agent", siwcUserAgent(s))
}

func setClientHeaders(h http.Header, req llm.Request, ur *upstreamRequest, s settings, a account) {
	var client map[string]string
	if req.Native != nil {
		client = req.Native.Headers
	}
	codexClients.note(client["version"])
	for _, name := range passedHeaders {
		if v := client[name]; v != "" {
			h.Set(name, v)
		}
	}
	setIdentity(h, client, s, a)
	if a.subscription {
		hint := "model=" + ur.model
		var body struct {
			ServiceTier string `json:"service_tier"`
		}
		if jsonscan.Unmarshal(ur.body, &body) == nil && body.ServiceTier != "" {
			hint += ";tier=" + body.ServiceTier
		}
		h.Set("X-Codex-Routing-Hint", hint)
	}
}

func setIdentity(h http.Header, client map[string]string, s settings, a account) {
	switch {
	case s.identity():
		h.Set("User-Agent", s.userAgent())
		h.Set("Originator", codexOriginator)
	case client["originator"] != "":
		h.Set("Originator", client["originator"])
	case a.subscription:
		h.Set("Originator", codexOriginator)
	}
	if a.subscription && a.accountID != "" {
		h.Set("Chatgpt-Account-Id", a.accountID)
	}
}
