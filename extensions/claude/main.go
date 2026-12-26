package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strings"

	"github.com/stdotwork/pluxy/sdk"
	"github.com/stdotwork/pluxy/sdk/format/anthropicmessages"
	"github.com/stdotwork/pluxy/sdk/format/openairesponses"
	"github.com/stdotwork/pluxy/sdk/llm"
	"github.com/stdotwork/pluxy/sdk/protocol"
	"github.com/stdotwork/pluxy/sdk/wirecase"
)

const (
	id      = "pluxy/claude"
	version = "0.1.0"
)

const defaultBaseURL = "https://api.anthropic.com"

const anthropicVersion = "2023-06-01"

func main() {
	err := sdk.Serve(sdk.Extension{
		ID:                 id,
		Version:            version,
		Generate:           generate,
		LoginMethods:       loginMethods,
		Login:              login,
		Refresh:            refresh,
		Lease:              lease,
		CountTokens:        countTokens,
		Models:             listModels,
		Check:              check,
		Quota:              quota,
		UseReset:           useReset,
		Catalogue:          &protocol.Catalogue{Providers: []string{"anthropic"}},
		Credential:         &protocol.CredentialShape{Public: []string{"base_url"}, KeyPrefixes: []string{"sk-ant-admin01-", "sk-ant-api03-", "sk-ant-oat01-", "sk-ant-ort01-", "sk-ant-"}, TokenPrefixes: []string{oauthTokenPrefix}},
		Endpoint:           endpoint,
		EndpointFormats:    []string{llm.FormatOpenAIResponsesCompact, llm.FormatAnthropicREST},
		KeyEndpointFormats: []string{llm.FormatAnthropicREST},
		SendsNative:        []string{llm.FormatAnthropicMessages},
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, "claude:", err)
		os.Exit(1)
	}
}

type settings struct {
	BaseURL                 string `json:"base_url"`
	AuthorizeURL            string `json:"authorize_url"`
	TokenURL                string `json:"token_url"`
	ClientID                string `json:"client_id"`
	CallbackListen          *bool  `json:"callback_listen"`
	RebuildMidSystemMessage bool   `json:"rebuild_mid_system_message"`
	ModelLevelCooling       bool   `json:"model_level_cooling"`
	CacheTTL                string `json:"cache_ttl"`
	hourForClaudeCode       bool
	listedOutput            map[string]int
}

func readSettings(raw json.RawMessage) (settings, error) {
	var s settings
	if err := sdk.DecodeSettings(raw, &s); err != nil {
		return s, err
	}
	if s.BaseURL = sdk.BaseURL(s.BaseURL); s.BaseURL == "" {
		s.BaseURL = defaultBaseURL
	}
	for _, suffix := range []string{"/v1/messages", "/v1"} {
		if base, ok := strings.CutSuffix(s.BaseURL, suffix); ok {
			s.BaseURL = base
			break
		}
	}
	if s.AuthorizeURL = sdk.TestLoginHost(s.AuthorizeURL); s.AuthorizeURL == "" {
		s.AuthorizeURL = defaultAuthorizeURL
	}
	if s.TokenURL = sdk.TestLoginHost(s.TokenURL); s.TokenURL == "" {
		s.TokenURL = defaultTokenURL
	}
	if s.ClientID == "" {
		s.ClientID = defaultClientID
	}
	s.CacheTTL = strings.ToLower(strings.TrimSpace(s.CacheTTL))
	s.hourForClaudeCode = s.CacheTTL != cacheTTL5m
	switch s.CacheTTL {
	case "", cacheTTL5m:
		s.CacheTTL = cacheTTL5m
	case cacheTTL1h:
	default:
		return s, &llm.Error{Code: llm.CodeInvalidRequest, Scope: llm.ScopeCredential,
			Message: fmt.Sprintf("cache_ttl must be %q or %q, not %q", cacheTTL5m, cacheTTL1h, s.CacheTTL)}
	}
	return s, nil
}

var client = identifiedClient(sdk.NewClient())

var toolCache anthropicmessages.ToolCache

func accountSettings(account protocol.Account) (settings, error) {
	s, err := readSettings(account.Settings)
	if err != nil {
		return s, err
	}
	var own struct {
		BaseURL string `json:"base_url"`
	}
	_ = json.Unmarshal(account.Settings, &own)
	if bound, ok := sdk.KeyAddress(account.Credential); ok && bound != "" && strings.TrimSpace(own.BaseURL) == "" {
		s.BaseURL = bound
	}
	return s, nil
}

func generate(ctx context.Context, call sdk.Call, out *sdk.Stream) error {
	if handled, err := sdk.CompactionTurn(ctx, call, out, func(ctx context.Context, call sdk.Call, reply *sdk.CompactionReply) error {
		return compact(ctx, call, reply)
	}); handled {
		return err
	}
	s, err := accountSettings(call.Account)
	if err != nil {
		return err
	}
	s.listedOutput = listedOrReadOutputLimits(call.Account, call.Request.Model)
	s.hourForClaudeCode = s.hourForClaudeCode && hasPlan(call.Account.Credential) && !onExtraUsage.is(call.Account.ID)
	body, tr, err := buildBodyFor(call.Request, s, serviceOptions(anthropicmessages.EncodeOptions{
		SearchResultOwned: func(enc string) bool { return searchOwners.mintedBy(enc, call.Account.ID) },
		ToolCache:         &toolCache, CacheScope: call.Account.ID,
	}, call.Request, s.BaseURL))
	if err != nil {
		return err
	}
	send := &reporting{Stream: out, tr: tr, names: replyNames(call.Request, tr), account: call.Account.ID,
		calls:  openairesponses.NewCustomCallCheck(call.Request, tr),
		native: call.Request.BodyReachesClient(llm.FormatAnthropicMessages, true)}
	resp, err := postResendingWithoutSearch(ctx, call, s, "/v1/messages", body, tr, call.Request.Stream, out)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	send.headers = llm.ExtractRateLimitHeaders(llm.FormatAnthropicMessages, resp.Header)
	if wirecase.IsEventStream(resp.Header.Get("Content-Type")) {
		return sdk.RelayStream(ctx, resp.Body, send, anthropicmessages.NewStreamDecoder(), sdk.ReportLosses(call.Request.BodyReachesClient(llm.FormatAnthropicMessages, true)),
			sdk.StreamFailuresAs(streamFailure(resp.Header, call.Request.Model, s.ModelLevelCooling)))
	}
	raw, err := sdk.ReadReply(ctx, resp)
	if err != nil {
		return err
	}
	events, losses, err := anthropicmessages.DecodeResponseLosses(raw, call.Request.Stream)
	for _, l := range llm.ReplyLosses(losses, call.Request.BodyReachesClient(llm.FormatAnthropicMessages, false)) {
		fmt.Fprintf(os.Stderr, "reply loss: %s %s (%s)\n", l.Kind, l.Path, l.Detail)
	}
	if err != nil {
		return llm.MarkContextOverflow(err)
	}
	for _, ev := range events {
		if err := send.Send(ev); err != nil {
			return err
		}
	}
	return nil
}

type quotaSender interface{ Quota(*protocol.Quota) }

func post(ctx context.Context, call sdk.Call, s settings, path string, body []byte, passthrough, stream bool, out quotaSender) (*http.Response, error) {
	body, betas := bodyBetas(body, path == "/v1/messages/count_tokens")
	sendCtx := ctx
	if isAnthropicBase(s.BaseURL) {
		sendCtx = sdk.WithGzipBody(ctx)
	}
	req, err := http.NewRequestWithContext(sendCtx, http.MethodPost, s.BaseURL+path+"?beta=true", bytes.NewReader(body))
	if err != nil {
		return nil, &llm.Error{Code: llm.CodeInvalidRequest, Message: "bad base_url: " + err.Error(), Scope: llm.ScopeCredential}
	}
	req.Header.Set("Content-Type", "application/json")
	if stream {
		req.Header.Set("Accept", "text/event-stream")
		req.Header.Set("Accept-Encoding", "identity")
	} else {
		req.Header.Set("Accept", "application/json")
	}
	req.Header.Set("Anthropic-Version", anthropicVersion)
	if passthrough {
		names := slices.Concat(anthropicmessages.Headers, anthropicmessages.ClientHeaders)
		if anthropicmessages.IsClaudeCode(call.Request.Native.Headers) {
			names = append(names, anthropicmessages.ClaudeCodeHeaders...)
		}
		for _, h := range names {
			if v := call.Request.Native.Headers[h]; v != "" {
				req.Header.Set(h, v)
			}
		}
	}
	fast := isFast(body, req.Header.Get("Anthropic-Beta")) || slices.Contains(betas, fastBeta)
	if fast {
		req.Header.Set("Anthropic-Beta", withBeta(req.Header.Get("Anthropic-Beta"), fastBeta))
	}
	if req, err = authorize(req, call.Account.Credential); err != nil {
		return nil, err
	}
	if list := addBetas(req.Header.Get("Anthropic-Beta"), betas); list != "" {
		req.Header.Set("Anthropic-Beta", list)
	}
	resp, err := client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, &llm.Error{Code: llm.CodeUnavailable, Message: "upstream unreachable: " + err.Error(), Scope: llm.ScopeEndpoint, Retryable: sdk.Retryable(err)}
	}
	onExtraUsage.note(call.Account.ID, resp.Header)
	if q := headerQuota(resp.Header); q != nil && hasPlan(call.Account.Credential) {
		out.Quota(q)
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		defer resp.Body.Close()
		e := replyError(resp, call.Request.Model, s.ModelLevelCooling)
		if fast && fastRefusal(e) {
			e.Scope = llm.ScopeRequest
		}
		refineClaudeCodeOnly(call.Account.Credential, resp.Header, e)
		return nil, fileNotHere(e, body)
	}
	return resp, nil
}

func check(ctx context.Context, call sdk.CheckCall) (*protocol.CheckResult, error) {
	cred := call.Account.Credential
	s, err := accountSettings(call.Account)
	if err != nil {
		return nil, err
	}
	switch {
	case isSetupToken(cred):
		detail, err := setupTokenWorks(ctx, s.BaseURL, cred)
		if err != nil {
			return nil, err
		}
		return &protocol.CheckResult{Detail: detail}, nil
	case cred != nil && cred.Kind == protocol.CredentialOAuth && cred.AccessToken == "":
		return nil, &llm.Error{Code: llm.CodeUnsupported, Message: "the sign-in has no access token yet; core renews it for the next request", Scope: llm.ScopeCredential}
	case cred != nil && cred.Kind == protocol.CredentialOAuth:
		if _, err := getJSON(ctx, cred, s.BaseURL+profilePath); err != nil {
			return nil, err
		}
		return &protocol.CheckResult{Detail: "Anthropic reads the sign-in's profile"}, nil
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.BaseURL+"/v1/models", nil)
	if err != nil {
		return nil, &llm.Error{Code: llm.CodeInvalidRequest, Message: "bad base_url: " + err.Error(), Scope: llm.ScopeCredential}
	}
	req.Header.Set("Anthropic-Version", anthropicVersion)
	if req, err = authorize(req, cred); err != nil {
		return nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, &llm.Error{Code: llm.CodeUnavailable, Message: "upstream unreachable: " + err.Error(), Scope: llm.ScopeEndpoint}
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return nil, &llm.Error{Code: llm.CodeUnsupported, Message: "the upstream has no model list to check the key with", Scope: llm.ScopeCredential}
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return nil, replyError(resp, "", s.ModelLevelCooling)
	}
	var list struct {
		Data []json.RawMessage `json:"data"`
	}
	raw, _ := sdk.ReadReply(ctx, resp)
	if json.Unmarshal(raw, &list) != nil || list.Data == nil {
		return &protocol.CheckResult{Detail: "the upstream accepted the key"}, nil
	}
	return &protocol.CheckResult{Detail: fmt.Sprintf("the upstream lists %d models", len(list.Data))}, nil
}

func countTokens(ctx context.Context, call sdk.Call, out *sdk.Stream) error {
	s, err := accountSettings(call.Account)
	if err != nil {
		return err
	}
	if !isAnthropicBase(s.BaseURL) {
		return &llm.Error{Code: llm.CodeUnsupported, Scope: llm.ScopeCredential, Retryable: true,
			Message: "this account's base_url is not Anthropic's own (" + defaultBaseURL + "), which is the only one this extension sends a token count to"}
	}
	s.listedOutput = listedOutputLimits(call.Account.ID)
	body, tr, err := buildBodyFor(call.Request, s, serviceOptions(anthropicmessages.EncodeOptions{
		SearchResultOwned: func(enc string) bool { return searchOwners.mintedBy(enc, call.Account.ID) },
		ToolCache:         &toolCache, CacheScope: call.Account.ID,
	}, call.Request, s.BaseURL))
	if err != nil {
		return err
	}
	count := anthropicmessages.CountRequest
	if tr.Passthrough {
		count = anthropicmessages.CountBody
	}
	if body, err = count(body); err != nil {
		return err
	}
	resp, err := postResendingWithoutSearch(ctx, call, s, "/v1/messages/count_tokens", body, tr, false, out)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	raw, err := sdk.ReadReply(ctx, resp)
	if err != nil {
		return err
	}
	n, err := anthropicmessages.DecodeCount(raw)
	if err != nil {
		return err
	}
	if err := out.Start(llm.ResponseInfo{
		Model:   call.Request.Model,
		Format:  llm.FormatAnthropicMessages,
		Headers: llm.ExtractRateLimitHeaders(llm.FormatAnthropicMessages, resp.Header),
	}); err != nil {
		return err
	}
	return out.Finish(llm.Finish{Reason: llm.FinishStop}, &llm.Usage{InputTokens: &n, Raw: llm.RawJSON(raw)})
}

func isAnthropicBase(baseURL string) bool {
	u, err := url.Parse(strings.TrimSpace(baseURL))
	if err != nil || u.User != nil || !strings.EqualFold(u.Scheme, "https") || !strings.EqualFold(u.Hostname(), "api.anthropic.com") {
		return false
	}
	port := u.Port()
	return port == "" || port == "443"
}
