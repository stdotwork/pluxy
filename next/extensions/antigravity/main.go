package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strings"

	"github.com/stdotwork/pluxy/next/format/geminigenerate"
	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
	"github.com/stdotwork/pluxy/next/sdk"
	"github.com/stdotwork/pluxy/next/wirecase"
)

const (
	id      = "pluxy/antigravity"
	version = "0.1.0"
)

const defaultBaseURL = "https://daily-cloudcode-pa.googleapis.com"

func main() {
	err := sdk.Serve(sdk.Extension{
		ID:              id,
		Version:         version,
		Generate:        generate,
		Endpoint:        endpoint,
		EndpointFormats: []string{llm.FormatOpenAIImagesGenerations, llm.FormatOpenAIResponsesCompact},
		CountTokens:     countTokens,
		LoginMethods:    loginMethods,
		Login:           login,
		Refresh:         refresh,
		Lease:           lease,
		Models:          listModels,
		Quota:           quota,
		UseReset:        useReset,
		Credential:      &protocol.CredentialShape{Public: []string{"project_id"}},
		Catalogue:       &protocol.Catalogue{Providers: []string{"anthropic", "google"}},
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, "antigravity:", err)
		os.Exit(1)
	}
}

type settings struct {
	BaseURL        string   `json:"base_url"`
	UserAgent      string   `json:"user_agent"`
	AuthBaseURL    string   `json:"auth_base_url"`
	CallbackListen *bool    `json:"callback_listen"`
	QuotaBaseURLs  []string `json:"quota_base_urls"`

	BaseURLSet bool `json:"-"`
}

func readSettings(raw json.RawMessage) (settings, error) {
	var s settings
	if err := sdk.DecodeSettings(raw, &s); err != nil {
		return s, err
	}
	s.BaseURL = strings.TrimRight(s.BaseURL, "/")
	s.BaseURLSet = s.BaseURL != ""
	if !s.BaseURLSet {
		s.BaseURL = defaultBaseURL
	}
	if sdk.TestLoginHost("1") != "1" {
		s.QuotaBaseURLs = nil
	} else {
		var hosts []string
		for _, u := range s.QuotaBaseURLs {
			if u = strings.TrimRight(strings.TrimSpace(u), "/"); u != "" {
				hosts = append(hosts, u)
			}
		}
		s.QuotaBaseURLs = hosts
	}
	s.AuthBaseURL = strings.TrimRight(sdk.TestLoginHost(s.AuthBaseURL), "/")
	if s.UserAgent == "" {
		s.UserAgent = clientUserAgent
	}
	return s, nil
}

type credentialData struct {
	ProjectID string `json:"project_id"`
}

func readData(c *protocol.Credential) credentialData {
	var d credentialData
	if c != nil && len(c.Data) > 0 {
		_ = json.Unmarshal(c.Data, &d)
	}
	return d
}

var client = sdk.NewClient()

func streamOnly(model string) bool {
	m := strings.ToLower(model)
	return strings.Contains(m, "claude") || strings.Contains(m, "gemini-3-pro") || strings.Contains(m, "gemini-3.1-flash-image")
}

func generate(ctx context.Context, call sdk.Call, out *sdk.Stream) error {
	if handled, err := sdk.CompactionTurn(ctx, call, out, func(ctx context.Context, call sdk.Call, reply *sdk.CompactionReply) error {
		return compactTo(ctx, call, reply)
	}); handled {
		return err
	}
	return generateTo(ctx, call, out)
}

func signedInAccount(call sdk.Call) (settings, *protocol.Credential, credentialData, error) {
	s, err := readSettings(call.Account.Settings)
	if err != nil {
		return s, nil, credentialData{}, err
	}
	c := call.Account.Credential
	if c == nil || c.Kind != protocol.CredentialOAuth || c.AccessToken == "" {
		return s, nil, credentialData{}, &llm.Error{Code: llm.CodeAuth, Message: "the account has no Antigravity login", Scope: llm.ScopeCredential}
	}
	data := readData(c)
	if data.ProjectID == "" {
		return s, nil, data, &llm.Error{Code: llm.CodeAuth, Message: "the account's login names no Google Cloud project; log in again", Scope: llm.ScopeCredential}
	}
	return s, c, data, nil
}

func generateTo(ctx context.Context, call sdk.Call, out interface{ Send(llm.Event) error }) error {
	s, c, data, err := signedInAccount(call)
	if err != nil {
		return err
	}
	meta := metaFor(call.Account.ID, data.ProjectID, s.BaseURL, call.Request.Model)
	if meta.Retired {
		return retiredModel(call.Request.Model, meta.ReplacedBy)
	}
	built, err := buildBody(call.Request, meta)
	if err != nil {
		return err
	}
	scope := signatureScope{caller: call.Request.Caller, account: call.Account.ID, model: call.Request.Model, conversation: openingHash(built.inner["contents"])}
	built.tr.Losses = append(built.tr.Losses, scrubSignatures(built.inner, scope.foreign, foreignSignatureDetail)...)
	if err := refuseDropped(call.Request, built.tr); err != nil {
		return err
	}
	replayed := replaySignatures(built.inner, scope)
	tracked := &sentTracker{out: out}
	for attempt := 0; ; attempt++ {
		var body []byte
		var resp *http.Response
		body, resp, err = sendGenerate(ctx, call, s, c, data, built)
		if refusedSignature(asLLMError(err)) {
			signatures.drop(replayed)
			unsigned, rerr := buildBody(call.Request, meta)
			if rerr != nil {
				return rerr
			}
			scrubbed := scrubSignatures(unsigned.inner, everySignature, refusedSignatureDetail)
			unsigned.tr.Losses = append(unsigned.tr.Losses, scrubbed...)
			if rerr := refuseDropped(call.Request, unsigned.tr); rerr != nil {
				return rerr
			}
			if len(scrubbed) > 0 || len(replayed) > 0 {
				built, replayed = unsigned, nil
				body, resp, err = sendGenerate(ctx, call, s, c, data, built)
			}
		}
		if err == nil {
			openNext := func(token string) (*http.Response, error) {
				next, err := withContinuation(body, token)
				if err != nil {
					return nil, err
				}
				return post(ctx, call, s, c, next)
			}
			err = relayReply(ctx, resp, built, &signatureRecorder{out: tracked, scope: scope}, openNext)
		}
		wait, again := retryOnSameAccount(err)
		if attempt > 0 || tracked.sent || !again {
			return err
		}
		if err := sleep(ctx, wait); err != nil {
			return err
		}
	}
}

func relayReply(ctx context.Context, resp *http.Response, built builtBody, out sdk.EventSender, openNext func(token string) (*http.Response, error)) error {
	var send sdk.EventSender = &reporting{out: out, tr: built.tr}
	if built.webSearch {
		send = newGroundingLinkRewriter(ctx, send)
	}
	if wirecase.IsEventStream(resp.Header.Get("Content-Type")) {
		return relayLegs(ctx, resp, send, newStreamDecoder(built.added), openNext)
	}
	defer resp.Body.Close()
	raw, err := sdk.ReadReply(ctx, resp)
	if err != nil {
		return err
	}
	reply := built.added.strip(unwrap(raw))
	if e := noticeError(reply); e != nil {
		return e
	}
	events, err := geminigenerate.DecodeResponse(reply)
	if err != nil {
		return err
	}
	for _, ev := range events {
		if err := send.Send(ev); err != nil {
			return err
		}
	}
	return nil
}

type sentTracker struct {
	out  interface{ Send(llm.Event) error }
	sent bool
}

func (t *sentTracker) Send(ev llm.Event) error {
	t.sent = true
	return t.out.Send(ev)
}

func sendGenerate(ctx context.Context, call sdk.Call, s settings, c *protocol.Credential, data credentialData, built builtBody) ([]byte, *http.Response, error) {
	body, err := envelope(built.inner, call.Request.Model, data.ProjectID, built.image, built.webSearch)
	if err != nil {
		return nil, nil, err
	}
	resp, err := post(ctx, call, s, c, body)
	return body, resp, err
}

func post(ctx context.Context, call sdk.Call, s settings, c *protocol.Credential, body []byte) (*http.Response, error) {
	stream := call.Request.Stream || streamOnly(call.Request.Model)
	endpoint := s.BaseURL + "/v1internal:generateContent"
	if stream {
		endpoint = s.BaseURL + "/v1internal:streamGenerateContent?alt=sse"
	}
	req, err := http.NewRequestWithContext(sdk.WithPayloadRoot(ctx, "request"), http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, &llm.Error{Code: llm.CodeInvalidRequest, Message: "bad base_url: " + err.Error(), Scope: llm.ScopeCredential}
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+c.AccessToken)
	req.Header.Set("User-Agent", s.UserAgent)
	resp, err := client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, &llm.Error{Code: llm.CodeUnavailable, Message: "upstream unreachable: " + err.Error(), Scope: llm.ScopeEndpoint, Retryable: sdk.Retryable(err)}
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		defer resp.Body.Close()
		return nil, upstreamError(resp, call.Request.Model)
	}
	return resp, nil
}

type reporting struct {
	out interface{ Send(llm.Event) error }
	tr  *llm.Translation
}

func (r *reporting) Send(ev llm.Event) error {
	if ev.Type == llm.EventResponseStart && ev.Response != nil {
		info := *ev.Response
		info.Translation = r.tr
		ev.Response = &info
	}
	return r.out.Send(ev)
}
