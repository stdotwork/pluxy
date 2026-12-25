package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strings"

	"github.com/stdotwork/pluxy/sdk"
	"github.com/stdotwork/pluxy/sdk/format/openairesponses"
	"github.com/stdotwork/pluxy/sdk/llm"
	"github.com/stdotwork/pluxy/sdk/protocol"
	"github.com/stdotwork/pluxy/sdk/wirecase"
)

const (
	id      = "pluxy/xai"
	version = "0.1.0"
)

const defaultBaseURL = "https://api.x.ai/v1"

const cliChatBaseURL = "https://cli-chat-proxy.grok.com/v1"

const cliVersion = "1.0.46"

func main() {
	err := sdk.Serve(sdk.Extension{ID: id, Version: version, Generate: generate, Endpoint: endpoint, StoredResponses: keyAccount, EndpointFormats: []string{llm.FormatXAIVideosGenerations, llm.FormatXAIVideosEdits, llm.FormatXAIVideosExtensions, llm.FormatXAIVideosRetrieve, llm.FormatOpenAIREST, llm.FormatOpenAIResponsesCompact, llm.FormatOpenAIImagesGenerations, llm.FormatOpenAIImagesEdits, llm.FormatOpenAIAudioSpeech, llm.FormatOpenAIAudioTranscriptions, llm.FormatOpenAIEmbeddings},
		LoginMethods: loginMethods, Login: login, Refresh: refresh, Lease: lease, Models: models, Check: check, Quota: quota,
		Catalogue:  &protocol.Catalogue{Providers: []string{"xai"}},
		Credential: &protocol.CredentialShape{Public: []string{"token_endpoint", "sub"}, KeyPrefixes: []string{"xai-"}}})
	if err != nil {
		fmt.Fprintln(os.Stderr, "xai:", err)
		os.Exit(1)
	}
}

type settings struct {
	InjectXSearch bool   `json:"inject_x_search"`
	BaseURL       string `json:"base_url"`
	ClientVersion string `json:"client_version"`
	AuthIssuer    string `json:"auth_issuer"`
	OfficialAPI   bool   `json:"official_api"`
}

func readSettings(raw json.RawMessage) (settings, error) {
	var s settings
	if err := sdk.DecodeSettings(raw, &s); err != nil {
		return s, err
	}
	if s.BaseURL = sdk.BaseURL(s.BaseURL); s.BaseURL == "" {
		s.BaseURL = defaultBaseURL
	}
	if s.ClientVersion == "" {
		s.ClientVersion = cliVersion
	}
	if s.AuthIssuer = strings.TrimRight(sdk.TestLoginHost(s.AuthIssuer), "/"); s.AuthIssuer == "" {
		s.AuthIssuer = defaultIssuer
	}
	return s, nil
}

var client = sdk.NewClient()

type target struct {
	base, token string
	cli, login  bool
	user        string
}

func accountTarget(s settings, c *protocol.Credential) (target, error) {
	switch {
	case c != nil && c.Kind == protocol.CredentialAPIKey && c.APIKey != "":
		return target{base: s.BaseURL, token: c.APIKey}, nil
	case c != nil && c.Kind == protocol.CredentialOAuth && c.AccessToken != "":
		var data credentialData
		if len(c.Data) > 0 {
			_ = json.Unmarshal(c.Data, &data)
		}
		if s.OfficialAPI {
			return target{base: s.BaseURL, token: c.AccessToken, login: true, user: data.Subject}, nil
		}
		return target{base: proxyBase(s), token: c.AccessToken, cli: true, login: true, user: data.Subject}, nil
	}
	return target{}, &llm.Error{Code: llm.CodeAuth, Message: "the account has no xAI API key or Grok login", Scope: llm.ScopeCredential}
}

func proxyBase(s settings) string {
	if s.BaseURL == defaultBaseURL {
		return cliChatBaseURL
	}
	return s.BaseURL
}

func check(ctx context.Context, call sdk.CheckCall) (*protocol.CheckResult, error) {
	cred := call.Account.Credential
	if cred != nil && cred.Kind == protocol.CredentialOAuth && cred.AccessToken == "" {
		return nil, &llm.Error{Code: llm.CodeUnsupported, Message: "the sign-in has no access token yet; core renews it for the next request", Scope: llm.ScopeCredential}
	}
	s, err := readSettings(call.Account.Settings)
	if err != nil {
		return nil, err
	}
	tg, err := accountTarget(s, cred)
	if err != nil {
		return nil, err
	}
	if tg.cli {
		if _, e := proxyGet(ctx, tg, s, "/billing"); e != nil {
			return nil, e
		}
		return &protocol.CheckResult{Detail: "Grok reads the sign-in's billing"}, nil
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, tg.base+"/models", nil)
	if err != nil {
		return nil, &llm.Error{Code: llm.CodeInvalidRequest, Message: "bad base_url: " + err.Error(), Scope: llm.ScopeCredential}
	}
	req.Header.Set("Authorization", "Bearer "+tg.token)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "pluxy-xai/"+version)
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
		return nil, replyError(resp, "")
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

func setCLIIdentity(req *http.Request, clientVersion string) {
	req.Header.Set("User-Agent", "xai-grok-workspace/"+clientVersion)
	req.Header.Set("X-XAI-Token-Auth", "xai-grok-cli")
	req.Header.Set("x-grok-client-version", clientVersion)
	req.Header.Set("x-grok-client-identifier", "grok-shell")
	req.Header.Set("x-authenticateresponse", "authenticate-response")
}

func generate(ctx context.Context, call sdk.Call, out *sdk.Stream) error {
	if handled, err := sdk.CompactionTurn(ctx, call, out, compactionTurn); handled {
		return err
	}
	s, err := readSettings(call.Account.Settings)
	if err != nil {
		return err
	}
	tg, err := accountTarget(s, call.Account.Credential)
	if err != nil {
		return err
	}

	body, tr, bridge, err := buildRequest(call.Request, s.InjectXSearch)
	if err != nil {
		return err
	}
	body, fitLosses, err := fitEffort(body, call.Account.ID, call.Request)
	if err != nil {
		return err
	}
	for _, l := range fitLosses {
		tr.Losses = llm.AddLoss(tr.Losses, l)
	}
	rep := &reporting{Stream: out, tr: tr}
	var send sdk.EventSender = rep
	if bridge != nil {
		send = bridgeSender{b: bridge, next: rep}
	}
	body, _, err = withPromptCacheKey(body, call.Request, call.Account.ID)
	if err != nil {
		return err
	}
	clientVersion := s.ClientVersion
	if tg.cli {
		clientVersion = floors.cachedClientVersion(tg.base, s)
	}
	resp, err := postResponses(ctx, tg, body, call.Request.Stream, clientVersion)
	if err != nil {
		return err
	}
	if resp.StatusCode == http.StatusUpgradeRequired && tg.cli {
		if floor := floors.reread(ctx, tg, s); compareVersions(floor, clientVersion) > 0 {
			resp.Body.Close()
			clientVersion = floor
			if resp, err = postResponses(ctx, tg, body, call.Request.Stream, clientVersion); err != nil {
				return err
			}
		}
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		e := replyError(resp, call.Request.Model)
		if resp.StatusCode == http.StatusUpgradeRequired && tg.cli {
			e.Message = fmt.Sprintf("the Grok CLI proxy refused client version %s as too old; set the account's client_version setting to the version of a current Grok CLI", clientVersion)
		}
		return e
	}
	if wirecase.IsEventStream(resp.Header.Get("Content-Type")) {
		return sdk.RelayStream(ctx, resp.Body, send, &searchDecoder{StreamDecoder: openairesponses.NewStreamDecoder(), filter: newSearchFilter(body)},
			sdk.StreamFailuresAs(func(status int, raw []byte) *llm.Error {
				return statusError(streamStatus(status, raw), resp.Header, raw, call.Request.Model)
			}))
	}
	raw, err := sdk.ReadReply(ctx, resp)
	if err != nil {
		return err
	}
	raw = newSearchFilter(body).response(raw)
	events, err := openairesponses.DecodeResponse(raw)
	if err != nil {
		return err
	}
	if bridge != nil {
		if events, err = convert(bridge, events); err != nil {
			return err
		}
		send = rep
	}
	for _, ev := range events {
		if err := send.Send(ev); err != nil {
			return err
		}
	}
	return nil
}

func postResponses(ctx context.Context, tg target, body []byte, stream bool, clientVersion string) (*http.Response, error) {
	sendCtx := ctx
	if proxy, _ := floors.known(tg.base); tg.cli && proxy.zstd {
		sendCtx = sdk.WithZstdBody(ctx)
	}
	req, err := http.NewRequestWithContext(sendCtx, http.MethodPost, tg.base+"/responses", bytes.NewReader(body))
	if err != nil {
		return nil, &llm.Error{Code: llm.CodeInvalidRequest, Message: "bad base_url: " + err.Error(), Scope: llm.ScopeCredential}
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+tg.token)
	if tg.cli {
		setCLIIdentity(req, clientVersion)
	} else {
		req.Header.Set("User-Agent", "pluxy-xai/"+version)
	}
	if stream {
		req.Header.Set("Accept", "text/event-stream")
	} else {
		req.Header.Set("Accept", "application/json")
	}
	if conv := promptCacheKey(body); conv != "" {
		req.Header.Set("x-grok-conv-id", conv)
	}
	resp, err := client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, &llm.Error{Code: llm.CodeUnavailable, Message: "upstream unreachable: " + err.Error(), Scope: llm.ScopeEndpoint, Retryable: sdk.Retryable(err)}
	}
	return resp, nil
}

func convert(b transformer, events []llm.Event) ([]llm.Event, error) {
	var out []llm.Event
	for _, ev := range events {
		more, err := b.Transform(ev)
		if err != nil {
			return nil, err
		}
		out = append(out, more...)
	}
	return out, nil
}

func promptCacheKey(body []byte) string {
	var m struct {
		Key string `json:"prompt_cache_key"`
	}
	_ = json.Unmarshal(body, &m)
	return strings.TrimSpace(m.Key)
}

type reporting struct {
	*sdk.Stream
	tr *llm.Translation
}

func (r *reporting) Send(ev llm.Event) error {
	if ev.Type == llm.EventResponseStart && ev.Response != nil {
		info := *ev.Response
		info.Translation = r.tr
		ev.Response = &info
	}
	ev.Opaque = taggedReasoning(ev.Opaque)
	return r.Stream.Send(ev)
}

const reasoningTag = "grok"

func taggedReasoning(o *llm.Opaque) *llm.Opaque {
	if o == nil || o.Format != llm.FormatOpenAIResponses {
		return o
	}
	tagged := openairesponses.TagReasoning(reasoningTag, o.Data)
	if tagged == "" {
		return o
	}
	return &llm.Opaque{Format: o.Format, Data: tagged}
}

func keyAccount(a protocol.Account) bool {
	return a.Credential != nil && a.Credential.Kind == protocol.CredentialAPIKey
}
