package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"runtime"
	"slices"
	"strings"

	"github.com/stdotwork/pluxy/next/format/anthropicmessages"
	"github.com/stdotwork/pluxy/next/format/openaichat"
	"github.com/stdotwork/pluxy/next/format/openairesponses"
	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
	"github.com/stdotwork/pluxy/next/sdk"
	"github.com/stdotwork/pluxy/next/wirecase"
)

const (
	id      = "pluxy/kimi"
	version = "0.1.0"
)

const anthropicVersion = "2023-06-01"

func main() {
	err := sdk.Serve(sdk.Extension{
		ID:           id,
		Version:      version,
		Generate:     generate,
		LoginMethods: loginMethods,
		Login:        login,
		Refresh:      refresh,
		Lease:        lease,
		Models:       models,
		Quota:        quota,
		Catalogue:    &protocol.Catalogue{Providers: []string{"moonshotai"}},
		Credential:   &protocol.CredentialShape{Public: []string{"device_id"}, KeyPrefixes: []string{"sk-kimi-"}},
		CountTokens:  countTokens,
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, "kimi:", err)
		os.Exit(1)
	}
}

const (
	domainCom = "kimi.com"
	domainAI  = "kimi.ai"
)

type settings struct {
	Domain      string `json:"domain"`
	BaseURL     string `json:"base_url"`
	AuthBaseURL string `json:"auth_base_url"`
}

func readSettings(raw json.RawMessage) (settings, error) {
	var s settings
	if len(raw) > 0 && string(raw) != "null" {
		if err := json.Unmarshal(raw, &s); err != nil {
			return s, &llm.Error{Code: llm.CodeInvalidRequest, Message: "account settings are not valid JSON", Scope: llm.ScopeCredential}
		}
	}
	switch s.Domain {
	case "", domainCom:
		s.Domain = domainCom
	case domainAI:
	default:
		return s, &llm.Error{Code: llm.CodeInvalidRequest, Message: fmt.Sprintf("account setting domain must be %q or %q", domainCom, domainAI), Scope: llm.ScopeCredential}
	}
	if s.BaseURL == "" {
		s.BaseURL = "https://api." + s.Domain + "/coding"
	}
	if s.AuthBaseURL = sdk.TestLoginHost(s.AuthBaseURL); s.AuthBaseURL == "" {
		s.AuthBaseURL = "https://auth." + s.Domain
	}
	s.BaseURL = strings.TrimSuffix(strings.TrimRight(s.BaseURL, "/"), "/v1")
	s.AuthBaseURL = strings.TrimRight(s.AuthBaseURL, "/")
	return s, nil
}

var client = sdk.NewClient()

func deviceHeaders(h http.Header, deviceID string) {
	h.Set("X-Msh-Platform", "pluxy")
	h.Set("X-Msh-Version", version)
	h.Set("X-Msh-Device-Model", runtime.GOOS+" "+runtime.GOARCH)
	if deviceID != "" {
		h.Set("X-Msh-Device-Id", deviceID)
	}
}

type credentialData struct {
	DeviceID string `json:"device_id"`
}

type upstream struct {
	format, path string
}

var (
	upChat      = upstream{llm.FormatOpenAIChat, "/v1/chat/completions"}
	upResponses = upstream{llm.FormatOpenAIResponses, "/v1/responses"}
	// ?beta=true is how Anthropic's SDKs call Messages with betas; Kimi takes it the same way.
	upMessages = upstream{llm.FormatAnthropicMessages, "/v1/messages?beta=true"}
)

func bearer(c *protocol.Credential) (string, credentialData, error) {
	var data credentialData
	switch {
	case c == nil:
	case c.Kind == protocol.CredentialOAuth && c.AccessToken != "":
		_ = json.Unmarshal(c.Data, &data)
		return c.AccessToken, data, nil
	case c.Kind == protocol.CredentialAPIKey && c.APIKey != "":
		return c.APIKey, data, nil
	}
	return "", data, &llm.Error{Code: llm.CodeAuth, Message: "the account has no Kimi login or API key", Scope: llm.ScopeCredential}
}

func upstreamFor(req llm.Request) upstream {
	if req.Native != nil {
		switch req.Native.Format {
		case llm.FormatOpenAIResponses:
			return upResponses
		case llm.FormatAnthropicMessages:
			return upMessages
		}
	}
	return upChat
}

func generate(ctx context.Context, call sdk.Call, out *sdk.Stream) error {
	s, err := readSettings(call.Account.Settings)
	if err != nil {
		return err
	}
	token, data, err := bearer(call.Account.Credential)
	if err != nil {
		return err
	}

	up := upstreamFor(call.Request)
	var turn *replayTurn
	if up == upMessages {
		turn = newReplayTurn(replays, call.Request)
	}
	body, tr, err := buildBody(call.Request, up, turn)
	if err != nil {
		return err
	}
	send := &reporting{Stream: out, tr: tr, names: replyNames(call.Request, tr), calls: openairesponses.NewCustomCallCheck(call.Request, tr)}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.BaseURL+up.path, bytes.NewReader(body))
	if err != nil {
		return &llm.Error{Code: llm.CodeInvalidRequest, Message: "bad base_url: " + err.Error(), Scope: llm.ScopeCredential}
	}
	req.Header.Set("Content-Type", "application/json")
	if call.Request.Stream {
		req.Header.Set("Accept", "text/event-stream")
		if up == upMessages {
			req.Header.Set("Accept-Encoding", "identity")
		}
	} else {
		req.Header.Set("Accept", "application/json")
	}
	if up == upMessages {
		req.Header.Set("Anthropic-Version", anthropicVersion)
		for _, h := range slices.Concat(anthropicmessages.Headers, anthropicmessages.ClientHeaders) {
			if v := call.Request.Native.Headers[h]; v != "" {
				req.Header.Set(h, v)
			}
		}
	} else {
		req.Header.Set("User-Agent", "pluxy-kimi/"+version)
		deviceHeaders(req.Header, data.DeviceID)
	}
	req.Header.Set("Authorization", "Bearer "+token)

	resp, err := client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return &llm.Error{Code: llm.CodeUnavailable, Message: "upstream unreachable: " + err.Error(), Scope: llm.ScopeEndpoint, Retryable: sdk.Retryable(err)}
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		turn.rejected(resp.StatusCode)
		return replyError(resp, call.Request.Model)
	}
	newDecoder := streamDecoders[up.format]
	if wirecase.IsEventStream(resp.Header.Get("Content-Type")) {
		if turn == nil {
			return sdk.RelayStream(ctx, resp.Body, send, newDecoder(), sdk.ReportLosses(call.Request.BodyReachesClient(up.format, true)))
		}
		capture := newReplayCapture()
		err := sdk.RelayStream(ctx, resp.Body, send, replayDecoder{newDecoder(), capture, turn}, sdk.ReportLosses(call.Request.BodyReachesClient(up.format, true)))
		if capture.failed {
			turn.forget()
		}
		return err
	}
	raw, err := sdk.ReadReply(ctx, resp)
	if err != nil {
		return err
	}
	events, losses, err := decodeResponse(up.format, raw, call.Request.Stream)
	if err != nil {
		return err
	}
	for _, l := range llm.ReplyLosses(losses, call.Request.BodyReachesClient(up.format, false)) {
		logReplyLoss(l)
	}
	turn.keepResponse(raw)
	for _, ev := range events {
		if err := send.Send(ev); err != nil {
			return err
		}
	}
	return nil
}

type reporting struct {
	*sdk.Stream
	tr    *llm.Translation
	names map[string]string
	calls *openairesponses.CustomCallCheck
}

func (r *reporting) Send(ev llm.Event) error {
	if ev.Type == llm.EventResponseStart && ev.Response != nil {
		info := *ev.Response
		info.Translation = r.tr
		ev.Response = &info
	}
	r.restore(&ev)
	if err := r.calls.Check(ev); err != nil {
		return err
	}
	return r.Stream.Send(ev)
}

func (r *reporting) restore(ev *llm.Event) {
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
	back := map[string]string{}
	for from, to := range openaichat.ToolNames(req) {
		back[to] = from
	}
	return back
}

var streamDecoders = map[string]func() sdk.StreamDecoder{
	llm.FormatOpenAIChat:        func() sdk.StreamDecoder { return openaichat.NewStreamDecoder() },
	llm.FormatOpenAIResponses:   func() sdk.StreamDecoder { return openairesponses.NewStreamDecoder() },
	llm.FormatAnthropicMessages: func() sdk.StreamDecoder { return anthropicmessages.NewStreamDecoder() },
}

func decodeResponse(format string, raw []byte, clientStreams bool) ([]llm.Event, []llm.Loss, error) {
	switch format {
	case llm.FormatOpenAIChat:
		return openaichat.DecodeResponseLosses(raw)
	case llm.FormatOpenAIResponses:
		return openairesponses.DecodeResponseLosses(raw)
	case llm.FormatAnthropicMessages:
		return anthropicmessages.DecodeResponseLosses(raw, clientStreams)
	}
	return nil, nil, &llm.Error{Code: llm.CodeInternal, Message: "no decoder for upstream format " + format}
}

func logReplyLoss(l llm.Loss) {
	fmt.Fprintf(os.Stderr, "reply loss: %s %s (%s)\n", l.Kind, l.Path, l.Detail)
}
