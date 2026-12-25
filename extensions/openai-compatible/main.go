package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"

	"github.com/stdotwork/pluxy/internal/jsonscan"
	"github.com/stdotwork/pluxy/sdk"
	"github.com/stdotwork/pluxy/sdk/bounded"
	"github.com/stdotwork/pluxy/sdk/format/anthropicmessages"
	"github.com/stdotwork/pluxy/sdk/format/geminigenerate"
	"github.com/stdotwork/pluxy/sdk/format/openaichat"
	"github.com/stdotwork/pluxy/sdk/format/openairesponses"
	"github.com/stdotwork/pluxy/sdk/llm"
	"github.com/stdotwork/pluxy/sdk/protocol"
	"github.com/stdotwork/pluxy/sdk/protocol/nativeonly"
	"github.com/stdotwork/pluxy/sdk/wirecase"
)

const (
	id      = "pluxy/openai-compatible"
	version = "0.1.0"
)

func main() {
	if err := sdk.Serve(sdk.Extension{ID: id, Version: version, Login: login, LoginMethods: loginMethods, Lease: lease, Generate: maskGoogle(generate), CountTokens: maskGoogle(countTokens), Models: listModels, Check: check, Quota: quota, Endpoint: maskGoogle(endpointCall), StoredResponses: onResponsesWire, EndpointFormats: []string{llm.FormatOpenAIResponsesCompact, llm.FormatOpenAIResponsesInputTokens, llm.FormatOpenAIEmbeddings, llm.FormatGeminiEmbedContent, llm.FormatGeminiBatchEmbedContents, llm.FormatOpenAIImagesGenerations, llm.FormatOpenAIImagesEdits, llm.FormatOpenAIAudioSpeech, llm.FormatOpenAIAudioTranscriptions, llm.FormatOpenAIAudioTranslations, llm.FormatOpenAIREST, llm.FormatXAIVideosRetrieve, llm.FormatXAIVideosEdits, llm.FormatXAIVideosExtensions},
		SendsNative: nativeonly.Formats(),
		Catalogue:   &protocol.Catalogue{Any: true}, PayloadChannel: "openai", HeadersWithReply: true,
		Credential: &protocol.CredentialShape{KeyPrefixes: []string{"sk-svcacct-", "sk-admin-", "sk-proj-", "sk-or-v1-", "sk-kimi-", "sk-", "xai-", "gsk_"}}}); err != nil {
		fmt.Fprintln(os.Stderr, "openai-compatible:", err)
		os.Exit(1)
	}
}

type settings struct {
	BaseURL           string   `json:"base_url"`
	WireAPI           string   `json:"wire_api"`
	ReasoningLevels   []string `json:"reasoning_levels"`
	DeveloperRole     string   `json:"developer_role"`
	StringContent     *bool    `json:"string_content"`
	ReasoningPassback *bool    `json:"reasoning_passback"`
	MaxTokensField    string   `json:"max_tokens_field"`
	Quota             string   `json:"quota"`
}

const (
	wireChat      = "chat"
	wireResponses = "responses"
	wireMessages  = "messages"
	wireGemini    = "gemini"
)

const anthropicVersion = "2023-06-01"

const modelsMaxBody = 8 << 20

var wires = map[string]wireInfo{
	wireChat:      {llm.FormatOpenAIChat, "/chat/completions"},
	wireResponses: {llm.FormatOpenAIResponses, "/responses"},
	wireMessages:  {llm.FormatAnthropicMessages, "/messages"},
	wireGemini:    {llm.FormatGeminiGenerate, "/models/"},
}

func endpoint(wire string, req llm.Request) string {
	e := wires[wire].endpoint
	if wire != wireGemini {
		return e
	}
	if req.Stream {
		return e + url.PathEscape(req.Model) + ":streamGenerateContent?alt=sse"
	}
	return e + url.PathEscape(req.Model) + ":generateContent"
}

var client = sdk.NewClient()

var toolCache anthropicmessages.ToolCache

const credentialNone = "none"

type wireInfo struct{ format, endpoint string }

func account(call sdk.Call) (settings, wireInfo, string, error) {
	var s settings
	if err := sdk.DecodeSettings(call.Account.Settings, &s); err != nil {
		return s, wireInfo{}, "", err
	}
	if s.BaseURL == "" {
		return s, wireInfo{}, "", &llm.Error{Code: llm.CodeInvalidRequest, Message: "account settings need base_url", Scope: llm.ScopeCredential}
	}
	if s.WireAPI == "" {
		s.WireAPI = wireChat
	}
	if reason := checkShaping(s); reason != "" {
		return s, wireInfo{}, "", &llm.Error{Code: llm.CodeInvalidRequest, Message: reason, Scope: llm.ScopeCredential}
	}
	wire, ok := wires[s.WireAPI]
	if !ok {
		return s, wireInfo{}, "", &llm.Error{Code: llm.CodeInvalidRequest, Message: fmt.Sprintf("account setting wire_api must be %q, %q, %q or %q", wireChat, wireResponses, wireMessages, wireGemini), Scope: llm.ScopeCredential}
	}
	if _, err := quotaVendor(s); err != nil {
		return s, wireInfo{}, "", err
	}
	cred := call.Account.Credential
	if cred != nil && cred.Kind == credentialNone {
		return s, wire, "", nil
	}
	if cred == nil || cred.Kind != protocol.CredentialAPIKey || cred.APIKey == "" {
		return s, wireInfo{}, "", &llm.Error{Code: llm.CodeAuth, Message: "account has no API key", Scope: llm.ScopeCredential}
	}
	return s, wire, cred.APIKey, nil
}

func generate(ctx context.Context, call sdk.Call, out *sdk.Stream) error {
	s, wire, key, err := account(call)
	if err != nil {
		return err
	}
	if s.WireAPI != wireResponses {
		if handled, err := sdk.CompactionTurn(ctx, call, out, func(ctx context.Context, call sdk.Call, reply *sdk.CompactionReply) error {
			return compactTo(ctx, call, reply)
		}); handled {
			return err
		}
	}
	if err := ensureParsed(&call.Request, wire.format); err != nil {
		return err
	}
	body, tr, err := upstreamBodyFor(call.Request, wire.format, s, call.Account.ID)
	if err != nil {
		return err
	}
	send := &reporting{Stream: out, tr: tr, names: replyNames(call.Request, tr), calls: openairesponses.NewCustomCallCheck(call.Request, tr), costUSD: s.profile().reportsUSD}
	resp, err := postBody(ctx, call, s, wire, key, endpoint(s.WireAPI, call.Request), body)
	if err != nil {
		return storedFileNotHere(err, call.Request)
	}
	defer resp.Body.Close()
	send.headers = llm.ExtractRateLimitHeaders(wire.format, resp.Header)
	if wirecase.IsEventStream(resp.Header.Get("Content-Type")) {
		return send.costOnError(sdk.RelayStream(ctx, resp.Body, send, streamDecoders[wire.format](s.profile().reasoningTag()), sdk.ReportLosses(call.Request.BodyReachesClient(wire.format, true)),
			sdk.StreamFailuresAs(func(status int, raw []byte) *llm.Error {
				return statusError(status, resp.Header, raw, call.Request.Model, wire.format)
			})))
	}
	raw, err := sdk.ReadReply(ctx, resp)
	if err != nil {
		return err
	}
	events, losses, err := decodeResponse(wire.format, raw, call.Request.Stream, s.profile().reasoningTag())
	if err != nil {
		return llm.MarkContextOverflow(err)
	}
	for _, l := range llm.ReplyLosses(losses, call.Request.BodyReachesClient(wire.format, false)) {
		logReplyLoss(l)
	}
	for _, ev := range events {
		if err := send.Send(ev); err != nil {
			return err
		}
	}
	return nil
}

func ensureParsed(req *llm.Request, target string) error {
	if req.Native == nil || req.Native.Format == target {
		return nil
	}
	if len(req.Items) > 0 || len(req.Tools) > 0 || req.Origin != nil {
		return nil
	}
	if err := nativeonly.Parse(req); err != nil {
		return &llm.Error{Code: llm.CodeInternal, Message: "the request's native body does not parse: " + err.Error()}
	}
	return nil
}

func upstreamBody(req llm.Request, format string, s settings) ([]byte, *llm.Translation, error) {
	return upstreamBodyFor(req, format, s, "")
}

func upstreamBodyFor(req llm.Request, format string, s settings, cacheScope string) ([]byte, *llm.Translation, error) {
	body, tr, err := buildBodyFor(req, format, s, cacheScope)
	if err != nil {
		return nil, nil, err
	}
	sent := body
	var losses []llm.Loss
	if body, losses, err = applyReasoning(body, req, format, s.ReasoningLevels); err != nil {
		return nil, nil, err
	}
	for _, l := range losses {
		tr.Losses = llm.AddLoss(tr.Losses, l)
	}
	if format == llm.FormatOpenAIChat {
		if body, losses, err = shapeChat(body, s); err != nil {
			return nil, nil, err
		}
		for _, l := range losses {
			tr.Losses = llm.AddLoss(tr.Losses, l)
		}
	}
	if tr.Passthrough && (len(tr.Losses) > 0 || !bytes.Equal(sent, body)) {
		tr.Passthrough = false
	}
	if format == llm.FormatOpenAIChat && req.Stream {
		body = withStreamUsage(body)
	}
	return body, tr, nil
}

func withStreamUsage(body []byte) []byte {
	if !isObject(body) {
		return body
	}
	var space [32]jsonscan.Member
	members := jsonscan.AppendMembers(space[:0], body)
	var had *jsonscan.Member
	for i := range members {
		if names(members[i].Key, "stream_options") {
			had = &members[i]
		}
	}
	const usage = `{"include_usage":true}`
	switch {
	case len(members) == 0:
		return []byte(`{"stream_options":` + usage + `}`)
	case had == nil:
		end := members[len(members)-1].End
		return slices.Concat(body[:end], []byte(`,"stream_options":`+usage), body[end:])
	case jsonscan.IsNull(had.Value):
		return slices.Concat(body[:had.Start], []byte(usage), body[had.End:])
	}
	var opts map[string]json.RawMessage
	if jsonscan.Unmarshal(had.Value, &opts) != nil || opts == nil || string(opts["include_usage"]) == "true" {
		return body
	}
	opts["include_usage"] = json.RawMessage("true")
	value, err := jsonscan.Marshal(opts)
	if err != nil {
		return body
	}
	return slices.Concat(body[:had.Start], value, body[had.End:])
}

func listModels(ctx context.Context, call sdk.ModelsCall) (*protocol.ModelList, error) {
	s, wire, key, err := account(sdk.Call{ID: call.ID, Account: call.Account})
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(s.BaseURL, "/")+"/models", nil)
	if err != nil {
		return nil, &llm.Error{Code: llm.CodeInvalidRequest, Message: "bad base_url: " + err.Error(), Scope: llm.ScopeCredential}
	}
	req.URL.RawQuery = openRouterModelsQuery(s.BaseURL)
	setKey(req, wire, key, nil)
	req.Header.Set("Accept", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, &llm.Error{Code: llm.CodeUnavailable, Message: "upstream unreachable: " + err.Error(), Scope: llm.ScopeEndpoint}
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusMethodNotAllowed || resp.StatusCode == http.StatusNotImplemented {
		return &protocol.ModelList{Models: []protocol.Model{}}, nil
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return nil, replyError(resp, "", "")
	}
	raw, err := bounded.ReadAll(resp.Body, modelsMaxBody)
	if errors.Is(err, bounded.ErrTooLarge) {
		return nil, &llm.Error{Code: llm.CodeUpstream, Message: fmt.Sprintf("the upstream model list is larger than %d MiB", modelsMaxBody>>20), Scope: llm.ScopeEndpoint}
	}
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, &llm.Error{Code: llm.CodeUpstream, Message: "reading upstream model list: " + err.Error(), Scope: llm.ScopeEndpoint}
	}
	var payload struct {
		Data   []json.RawMessage `json:"data"`
		Models []struct {
			Name                       string   `json:"name"`
			DisplayName                string   `json:"displayName"`
			Description                string   `json:"description"`
			Version                    string   `json:"version"`
			InputTokenLimit            int      `json:"inputTokenLimit"`
			OutputTokenLimit           int      `json:"outputTokenLimit"`
			SupportedGenerationMethods []string `json:"supportedGenerationMethods"`
		} `json:"models"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil || (payload.Data == nil && payload.Models == nil) {
		return nil, &llm.Error{Code: llm.CodeUpstream, Message: "upstream model list is not an OpenAI or Gemini list", Scope: llm.ScopeEndpoint}
	}
	models := make([]protocol.Model, 0, len(payload.Data)+len(payload.Models))
	seen := map[string]bool{}
	add := func(m protocol.Model) {
		if m.ID == "" || seen[m.ID] {
			return
		}
		seen[m.ID] = true
		models = append(models, m)
	}
	anthropic := wire.format == llm.FormatAnthropicMessages
	for _, raw := range payload.Data {
		m := decodeListedModel(raw).protocolModel()
		if native := (protocol.NativeModel{Format: protocol.NativeModelsAnthropic, Entry: raw}); anthropic && native.Valid() {
			m.Native = &native
		}
		add(m)
	}
	for _, item := range payload.Models {
		if len(item.SupportedGenerationMethods) > 0 && !slices.ContainsFunc(item.SupportedGenerationMethods, generationMethod) {
			continue
		}
		name := strings.TrimSpace(item.Name)
		id := strings.TrimPrefix(name, "models/")
		m := protocol.Model{
			ID:                id,
			DisplayName:       strings.TrimSpace(item.DisplayName),
			Description:       strings.TrimSpace(item.Description),
			Version:           strings.TrimSpace(item.Version),
			InputTokenLimit:   max(item.InputTokenLimit, 0),
			OutputTokenLimit:  max(item.OutputTokenLimit, 0),
			GenerationMethods: item.SupportedGenerationMethods,
		}
		if id != "" && name != id {
			m.Name = "models/" + id
		}
		add(m)
	}
	list := &protocol.ModelList{Models: models}
	if anthropic {
		list.NativeFormat = protocol.NativeModelsAnthropic
	}
	return list, nil
}

func generationMethod(method string) bool {
	return method == "generateContent" || method == "streamGenerateContent"
}

func check(ctx context.Context, call sdk.CheckCall) (*protocol.CheckResult, error) {
	s, wire, key, err := account(sdk.Call{ID: call.ID, Account: call.Account})
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(s.BaseURL, "/")+"/models", nil)
	if err != nil {
		return nil, &llm.Error{Code: llm.CodeInvalidRequest, Message: "bad base_url: " + err.Error(), Scope: llm.ScopeCredential}
	}
	setKey(req, wire, key, nil)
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
		return nil, replyError(resp, "", "")
	}
	var list struct {
		Data   []json.RawMessage `json:"data"`
		Models []json.RawMessage `json:"models"`
	}
	raw, _ := sdk.ReadReply(ctx, resp)
	if json.Unmarshal(raw, &list) != nil || (list.Data == nil && list.Models == nil) {
		return &protocol.CheckResult{Detail: "the upstream accepted the key"}, nil
	}
	return &protocol.CheckResult{Detail: fmt.Sprintf("the upstream lists %d models", len(list.Data)+len(list.Models))}, nil
}

func setKey(req *http.Request, wire wireInfo, key string, native *llm.Native) {
	switch wire.format {
	case llm.FormatGeminiGenerate:
		if key != "" {
			req.Header.Set("X-Goog-Api-Key", key)
		}
	case llm.FormatAnthropicMessages:
		if key != "" {
			req.Header.Set("X-Api-Key", key)
		}
		req.Header.Set("Anthropic-Version", anthropicVersion)
		if native != nil && native.Format == wire.format {
			for _, h := range anthropicmessages.Headers {
				if v := native.Headers[h]; v != "" {
					req.Header.Set(h, v)
				}
			}
		}
	default:
		if key != "" {
			req.Header.Set("Authorization", "Bearer "+key)
		}
	}
	setUserAgent(req, native)
}

func setUserAgent(req *http.Request, native *llm.Native) {
	if native != nil {
		if ua := native.Headers["user-agent"]; ua != "" {
			req.Header.Set("User-Agent", ua)
			return
		}
	}
	req.Header.Set("User-Agent", "pluxy-openai-compatible/"+version)
}

func isOpenAIResponses(target string) bool {
	u, err := url.Parse(target)
	return err == nil && u.User == nil && strings.EqualFold(u.Scheme, "https") && strings.EqualFold(u.Hostname(), "api.openai.com") &&
		(u.Port() == "" || u.Port() == "443") && u.Path == "/v1/responses"
}

func postBody(ctx context.Context, call sdk.Call, s settings, wire wireInfo, key, path string, body []byte) (*http.Response, error) {
	target := strings.TrimRight(s.BaseURL, "/") + path
	sendCtx := ctx
	if isOpenAIResponses(target) {
		sendCtx = sdk.WithZstdBody(ctx)
	}
	req, err := http.NewRequestWithContext(sendCtx, http.MethodPost, target, bytes.NewReader(body))
	if err != nil {
		return nil, &llm.Error{Code: llm.CodeInvalidRequest, Message: "bad base_url: " + err.Error(), Scope: llm.ScopeCredential}
	}
	req.Header.Set("Content-Type", "application/json")
	setKey(req, wire, key, call.Request.Native)
	if call.Request.Stream {
		req.Header.Set("Accept", "text/event-stream")
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, requestFailed(ctx, err)
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		defer resp.Body.Close()
		return nil, replyError(resp, call.Request.Model, wire.format)
	}
	return resp, nil
}

func requestFailed(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return &llm.Error{Code: llm.CodeUnavailable, Message: "upstream unreachable: " + err.Error(), Scope: llm.ScopeEndpoint, Retryable: sdk.Retryable(err)}
}

func countTokens(ctx context.Context, call sdk.Call, out *sdk.Stream) error {
	s, wire, key, err := account(call)
	if err != nil {
		return err
	}
	req := call.Request
	req.Stream = false
	call.Request = req
	var path string
	switch wire.format {
	case llm.FormatAnthropicMessages:
		path = "/messages/count_tokens"
	case llm.FormatGeminiGenerate:
		path = "/models/" + url.PathEscape(req.Model) + ":countTokens"
	default:
		return &llm.Error{Code: llm.CodeUnsupported, Scope: llm.ScopeCredential, Retryable: true,
			Message: "this account's upstream speaks " + formatNames[wire.format] + ", which has no token count endpoint"}
	}
	if err := ensureParsed(&req, wire.format); err != nil {
		return err
	}
	call.Request = req
	body, tr, err := buildBodyFor(req, wire.format, s, call.Account.ID)
	if err != nil {
		return err
	}
	count := anthropicmessages.CountRequest
	switch {
	case tr.Passthrough && wire.format == llm.FormatAnthropicMessages:
		count = anthropicmessages.CountBody
	case tr.Passthrough:
		count = nil
	}
	if count != nil {
		if body, err = count(body); err != nil {
			return err
		}
	}
	resp, err := postBody(ctx, call, s, wire, key, path, body)
	if err != nil {
		return noCountEndpoint(err, "token count", path)
	}
	defer resp.Body.Close()
	raw, err := sdk.ReadReply(ctx, resp)
	if err != nil {
		return err
	}
	var n int64
	if wire.format == llm.FormatAnthropicMessages {
		if n, err = anthropicmessages.DecodeCount(raw); err != nil {
			return err
		}
	} else {
		var r struct {
			TotalTokens *int64 `json:"totalTokens"`
		}
		if json.Unmarshal(raw, &r) != nil || r.TotalTokens == nil {
			return &llm.Error{Code: llm.CodeUpstream, Scope: llm.ScopeEndpoint, Message: "the upstream's countTokens reply has no totalTokens", Raw: llm.RawJSON(raw)}
		}
		n = *r.TotalTokens
	}
	if err := out.Start(llm.ResponseInfo{
		Model:   req.Model,
		Format:  wire.format,
		Headers: llm.ExtractRateLimitHeaders(wire.format, resp.Header),
	}); err != nil {
		return err
	}
	return out.Finish(llm.Finish{Reason: llm.FinishStop}, &llm.Usage{InputTokens: &n, Raw: llm.RawJSON(raw)})
}

var formatNames = map[string]string{
	llm.FormatOpenAIChat:        "Chat Completions",
	llm.FormatOpenAIResponses:   "OpenAI Responses",
	llm.FormatAnthropicMessages: "Anthropic Messages",
	llm.FormatGeminiGenerate:    "Gemini GenerateContent",
}

func buildBodyFor(req llm.Request, target string, s settings, cacheScope string) ([]byte, *llm.Translation, error) {
	tr := &llm.Translation{To: target}
	dropBilling := !keepsBillingLine(s)
	if n := req.Native; n != nil {
		tr.From = n.Format
		if n.Format == target {
			tr.Passthrough = true
			if target != llm.FormatAnthropicMessages {
				return n.Body, tr, nil
			}
			body := n.Body
			if dropBilling {
				if b, err := withoutBillingBlock(body); err == nil {
					body = b
				}
			}
			if dropped, losses, err := anthropicmessages.DropTaggedThinking(body); err == nil {
				body, tr.Losses = dropped, losses
			}
			if err := refuseDrops(req, tr, target); err != nil {
				return nil, nil, err
			}
			return body, tr, nil
		}
	}
	if dropBilling {
		req.Items = anthropicmessages.WithoutBillingLine(req.Items)
	}
	f := tierFieldsOf(s, target)
	var encode func(llm.Request) ([]byte, []llm.Loss, error)
	switch target {
	case llm.FormatOpenAIChat:
		encode = func(r llm.Request) ([]byte, []llm.Loss, error) {
			return openaichat.EncodeRequestWith(r, openaichat.EncodeOptions{ServiceTier: f.serviceTier, Verbosity: f.verbosity, WebSearch: f.webSearch, CandidateCount: f.candidateCount, CandidateCountAnyModel: f.candidateCountAnyModel, CandidateCountMax: f.candidateCountMax, AssistantAnnotations: f.assistantAnnotations, RemoteMedia: f.remoteMedia, TopK: f.topK, Modalities: f.modalities,
				ReasoningTag: s.profile().reasoningTag()})
		}
	case llm.FormatOpenAIResponses:
		encode = func(r llm.Request) ([]byte, []llm.Loss, error) {
			return openairesponses.EncodeRequestWith(r, openairesponses.EncodeOptions{ServiceTier: f.serviceTier, Verbosity: f.verbosity, WebSearch: f.webSearch, CodeExecution: f.codeExecution, RemoteMedia: f.remoteMedia})
		}
	case llm.FormatAnthropicMessages:
		encode = func(r llm.Request) ([]byte, []llm.Loss, error) {
			opts := anthropicmessages.EncodeOptions{
				ServiceTier:           f.serviceTier,
				WebSearch:             f.webSearch,
				CodeExecution:         f.codeExecution,
				StructuredOutputRules: f.structuredOutput,
			}
			if cacheScope != "" {
				opts.ToolCache = &toolCache
				opts.CacheScope = cacheScope
			}
			return anthropicmessages.EncodeRequestWith(r, opts)
		}
	case llm.FormatGeminiGenerate:
		encode = func(r llm.Request) ([]byte, []llm.Loss, error) {
			return geminigenerate.EncodeRequestWith(r, geminigenerate.EncodeOptions{ServiceTier: f.serviceTier, WebSearch: f.webSearch, CodeExecution: f.codeExecution, CandidateCount: f.candidateCount, RemoteURLs: f.remoteURLs})
		}
	default:
		return nil, nil, &llm.Error{Code: llm.CodeUnsupported, Scope: llm.ScopeCredential, Retryable: true,
			Message: "the upstream speaks an unknown format " + strconv.Quote(target)}
	}
	body, losses, err := encode(req)
	if err != nil {
		return nil, nil, err
	}
	tr.Losses = losses
	if err := refuseDrops(req, tr, target); err != nil {
		return nil, nil, err
	}
	return body, tr, nil
}

func refuseDrops(req llm.Request, tr *llm.Translation, target string) error {
	if req.DropPolicy == llm.DropReject && tr.Dropped() {
		paths := tr.DroppedPaths()
		return &llm.Error{Code: llm.CodeUnsupported, Scope: llm.ScopeCredential, Retryable: true, Dropped: paths,
			Message: formatNames[target] + " cannot carry parts of this request: " + strings.Join(paths, ", ")}
	}
	return nil
}

type reporting struct {
	*sdk.Stream
	tr      *llm.Translation
	headers map[string]string
	names   map[string]string
	calls   *openairesponses.CustomCallCheck
	costUSD bool
}

func (r *reporting) Send(ev llm.Event) error {
	if ev.Type == llm.EventResponseStart && ev.Response != nil {
		info := *ev.Response
		info.Translation = r.tr
		info.Headers = r.headers
		ev.Response = &info
	}
	r.restore(&ev)
	if r.costUSD {
		ev = withReportedCost(ev)
	}
	if err := r.calls.Check(ev); err != nil {
		return err
	}
	return r.Stream.Send(ev)
}

func withReportedCost(ev llm.Event) llm.Event {
	ev.Usage = usageWithCost(ev.Usage)
	if ev.Error != nil && ev.Error.Usage != nil {
		e := *ev.Error
		e.Usage = usageWithCost(e.Usage)
		ev.Error = &e
	}
	return ev
}

func usageWithCost(u *llm.Usage) *llm.Usage {
	if u == nil || len(u.Raw) == 0 {
		return u
	}
	var wire struct {
		Cost json.RawMessage `json:"cost"`
	}
	var cost float64
	if json.Unmarshal(u.Raw, &wire) != nil || len(wire.Cost) == 0 || wire.Cost[0] == '"' || string(wire.Cost) == "null" || json.Unmarshal(wire.Cost, &cost) != nil || math.IsNaN(cost) || math.IsInf(cost, 0) {
		return u
	}
	out := *u
	out.CostUSD = &cost
	return &out
}

func (r *reporting) costOnError(err error) error {
	var e *llm.Error
	if !r.costUSD || !errors.As(err, &e) || e.Usage == nil {
		return err
	}
	c := *e
	c.Usage = usageWithCost(c.Usage)
	return &c
}

func (r *reporting) restore(ev *llm.Event) {
	if ev.Type == llm.EventCandidate && ev.Candidate != nil && ev.Candidate.Kind == llm.CandidateToolCallStart {
		if name, ok := r.names[ev.Candidate.Name]; ok {
			c := *ev.Candidate
			c.Name = name
			ev.Candidate = &c
		}
		return
	}
	if ev.Type != llm.EventItemStart || ev.Item == nil || ev.Item.Kind != llm.ItemToolCall {
		return
	}
	if name, ok := r.names[ev.Item.Name]; ok {
		item := *ev.Item
		item.Name = name
		ev.Item = &item
	}
}

func replyNames(req llm.Request, tr *llm.Translation) map[string]string {
	if tr.Passthrough {
		return nil
	}
	var changed map[string]string
	switch tr.To {
	case llm.FormatOpenAIChat:
		changed = openaichat.ToolNames(req)
	case llm.FormatGeminiGenerate:
		changed = geminigenerate.ToolNames(req)
	case llm.FormatAnthropicMessages:
		changed = anthropicmessages.ToolNames(req)
	default:
		return nil
	}
	back := map[string]string{}
	for from, to := range changed {
		back[to] = from
	}
	return back
}

var streamDecoders = map[string]func(reasoningTag string) sdk.StreamDecoder{
	llm.FormatOpenAIChat: func(tag string) sdk.StreamDecoder {
		return openaichat.NewStreamDecoderWith(openaichat.DecodeOptions{ReasoningTag: tag})
	},
	llm.FormatOpenAIResponses:   func(string) sdk.StreamDecoder { return openairesponses.NewStreamDecoder() },
	llm.FormatAnthropicMessages: func(string) sdk.StreamDecoder { return anthropicmessages.NewStreamDecoder() },
	llm.FormatGeminiGenerate:    func(string) sdk.StreamDecoder { return geminigenerate.NewStreamDecoder() },
}

func logReplyLoss(l llm.Loss) {
	fmt.Fprintf(os.Stderr, "reply loss: %s %s (%s)\n", l.Kind, l.Path, l.Detail)
}

func decodeResponse(format string, raw []byte, clientStreams bool, reasoningTag string) ([]llm.Event, []llm.Loss, error) {
	switch format {
	case llm.FormatOpenAIChat:
		return openaichat.DecodeResponseLossesWith(raw, openaichat.DecodeOptions{ReasoningTag: reasoningTag})
	case llm.FormatGeminiGenerate:
		return geminigenerate.DecodeResponseLosses(raw)
	case llm.FormatOpenAIResponses:
		return openairesponses.DecodeResponseLosses(raw)
	case llm.FormatAnthropicMessages:
		return anthropicmessages.DecodeResponseLosses(raw, clientStreams)
	}
	return nil, nil, &llm.Error{Code: llm.CodeInternal, Message: "no decoder for upstream format " + format}
}

func onResponsesWire(a protocol.Account) bool {
	_, wire, _, err := account(sdk.Call{Account: a})
	return err != nil || wire.format == llm.FormatOpenAIResponses
}
