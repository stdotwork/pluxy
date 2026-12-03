package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/stdotwork/pluxy/next/bounded"
	"github.com/stdotwork/pluxy/next/format/geminigenerate"
	"github.com/stdotwork/pluxy/next/format/sse"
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
		ID:           id,
		Version:      version,
		Generate:     generate,
		Endpoint:     endpoint,
		CountTokens:  countTokens,
		LoginMethods: loginMethods,
		Login:        login,
		Refresh:      refresh,
		Models:       listModels,
		Quota:        quota,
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
	UpdaterURL     string   `json:"updater_url"`
	CallbackListen *bool    `json:"callback_listen"`
	QuotaBaseURLs  []string `json:"quota_base_urls"`

	BaseURLSet bool   `json:"-"`
	AppVersion string `json:"-"`
}

func readSettings(ctx context.Context, raw json.RawMessage) (settings, error) {
	var s settings
	if len(raw) > 0 && string(raw) != "null" {
		if err := json.Unmarshal(raw, &s); err != nil {
			return s, &llm.Error{Code: llm.CodeInvalidRequest, Message: "account settings are not valid JSON", Scope: llm.ScopeCredential}
		}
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
	s.UpdaterURL = strings.TrimSpace(sdk.TestLoginHost(s.UpdaterURL))
	s.AppVersion = appVersion(ctx, s.BaseURL, s.UpdaterURL)
	if s.UserAgent == "" {
		s.UserAgent = userAgentFor(s.AppVersion)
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

var client = &http.Client{
	Transport: sdk.Upstream(&http.Transport{
		DialContext:         (&net.Dialer{Timeout: 30 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
		TLSHandshakeTimeout: 30 * time.Second,
		ForceAttemptHTTP2:   true,
		MaxIdleConns:        100,
		IdleConnTimeout:     90 * time.Second,
	}),
	CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if !wirecase.SameOrigin(req.URL, via[0].URL) {
			return http.ErrUseLastResponse
		}
		if len(via) >= 10 {
			return errors.New("stopped after 10 redirects")
		}
		return nil
	},
}

// streamOnly reports whether Cloud Code answers model only on its stream method.
func streamOnly(model string) bool {
	m := strings.ToLower(model)
	return strings.Contains(m, "claude") || strings.Contains(m, "gemini-3-pro") || strings.Contains(m, "gemini-3.1-flash-image")
}

func generate(ctx context.Context, call sdk.Call, out *sdk.Stream) error {
	return generateTo(ctx, call, out)
}

func signedInAccount(ctx context.Context, call sdk.Call) (settings, *protocol.Credential, credentialData, error) {
	s, err := readSettings(ctx, call.Account.Settings)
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
	s, c, data, err := signedInAccount(ctx, call)
	if err != nil {
		return err
	}
	meta := metaFor(call.Account.ID, data.ProjectID, s.BaseURL, call.Request.Model)
	built, err := buildBody(call.Request, meta)
	if err != nil {
		return err
	}
	scope := signatureScope{caller: call.Request.Caller, account: call.Account.ID, model: call.Request.Model, conversation: openingHash(built.inner["contents"])}
	replayed := replaySignatures(built.inner, scope)
	resp, err := sendGenerate(ctx, call, s, c, data, built)
	if refusedSignature(asLLMError(err)) && len(replayed) > 0 {
		signatures.drop(replayed)
		if built, err = buildBody(call.Request, meta); err != nil {
			return err
		}
		resp, err = sendGenerate(ctx, call, s, c, data, built)
	}
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	recorded := &signatureRecorder{out: out, scope: scope}
	var send interface{ Send(llm.Event) error } = &reporting{out: recorded, tr: built.tr}
	if built.webSearch {
		send = newGroundingLinkRewriter(ctx, send)
	}
	if wirecase.IsEventStream(resp.Header.Get("Content-Type")) {
		return relayStream(ctx, resp.Body, send, built.added)
	}
	raw, err := bounded.ReadAll(resp.Body, protocol.MaxFrame)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return &llm.Error{Code: llm.CodeUpstream, Message: "reading upstream response: " + err.Error(), Scope: llm.ScopeEndpoint}
	}
	events, err := geminigenerate.DecodeResponse(built.added.strip(unwrap(raw)))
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

func asLLMError(err error) *llm.Error {
	var e *llm.Error
	if errors.As(err, &e) {
		return e
	}
	return nil
}

func sendGenerate(ctx context.Context, call sdk.Call, s settings, c *protocol.Credential, data credentialData, built builtBody) (*http.Response, error) {
	body, err := envelope(built.inner, call.Request.Model, data.ProjectID, built.image, built.webSearch)
	if err != nil {
		return nil, err
	}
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

func unwrap(raw []byte) []byte {
	var env struct {
		Response json.RawMessage `json:"response"`
	}
	if json.Unmarshal(raw, &env) == nil && len(env.Response) > 0 && env.Response[0] == '{' {
		return env.Response
	}
	return raw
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

func relayStream(ctx context.Context, body io.Reader, out interface{ Send(llm.Event) error }, added placeholders) error {
	r := sse.NewReader(body)
	dec := geminigenerate.NewStreamDecoder()
	sent := false
	for {
		e, err := r.Next()
		eof := err == io.EOF
		var events []llm.Event
		switch {
		case eof:
			events, err = dec.Close()
			if err != nil {
				return err
			}
		case err != nil:
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return &llm.Error{Code: llm.CodeUpstream, Message: "upstream stream broke: " + err.Error(), Scope: llm.ScopeEndpoint, Usage: dec.Usage()}
		case strings.TrimSpace(e.Data) == "[DONE]":
			continue
		default:
			if ge := streamError([]byte(e.Data)); ge != nil {
				ge.Usage = dec.Usage()
				ge.Retryable = ge.Retryable && !sent
				return ge
			}
			events, err = dec.Decode(added.strip(unwrap([]byte(e.Data))))
			if err != nil {
				return err
			}
		}
		for _, ev := range events {
			if err := out.Send(ev); err != nil {
				return err
			}
			sent = true
			if ev.Terminal() {
				return nil
			}
		}
		if eof {
			return nil
		}
	}
}

func streamError(data []byte) *llm.Error {
	var g googleError
	if json.Unmarshal(data, &g) != nil || g.Error.Message == "" && g.Error.Code == 0 {
		return nil
	}
	status := g.Error.Code
	if status < 400 || status > 599 {
		status = http.StatusBadGateway
	}
	e := classify(status, &g, data, "", nil)
	return e
}

type googleError struct {
	Error struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
		Status  string `json:"status"`
		Details []struct {
			Type       string            `json:"@type"`
			Reason     string            `json:"reason"`
			RetryDelay string            `json:"retryDelay"`
			Metadata   map[string]string `json:"metadata"`
		} `json:"details"`
	} `json:"error"`
}

func (g *googleError) reason() string {
	for _, d := range g.Error.Details {
		if d.Reason != "" {
			return d.Reason
		}
	}
	return ""
}

var afterSeconds = regexp.MustCompile(`after\s+((?:\d+h)?(?:\d+m)?(?:\d+(?:\.\d+)?s))`)

func (g *googleError) retryDelay() int64 {
	return min(g.parsedDelay(), sdk.MaxRetryAfter.Milliseconds())
}

func (g *googleError) parsedDelay() int64 {
	for _, d := range g.Error.Details {
		if dur, err := time.ParseDuration(d.RetryDelay); d.RetryDelay != "" && err == nil && dur > 0 {
			return dur.Milliseconds()
		}
	}
	for _, d := range g.Error.Details {
		if v := d.Metadata["quotaResetDelay"]; v != "" {
			if dur, err := time.ParseDuration(v); err == nil && dur > 0 {
				return dur.Milliseconds()
			}
		}
	}
	if m := afterSeconds.FindStringSubmatch(strings.ToLower(g.Error.Message)); m != nil {
		if dur, err := time.ParseDuration(m[1]); err == nil && dur > 0 {
			return dur.Milliseconds()
		}
	}
	return 0
}

const longWait = 5 * time.Minute

func upstreamError(resp *http.Response, model string) *llm.Error {
	raw, _ := bounded.ReadAll(resp.Body, 1<<20)
	var parsed googleError
	_ = json.Unmarshal(raw, &parsed)
	return classify(resp.StatusCode, &parsed, raw, model, resp.Header)
}

func classify(status int, parsed *googleError, raw []byte, model string, h http.Header) *llm.Error {
	if h == nil {
		h = http.Header{}
	}
	return sdk.StatusError(status, h, raw, sdk.StatusOptions{Model: model, Refine: func(e *llm.Error, _ sdk.StatusBody) {
		switch e.Code {
		case llm.CodeNotFound:
			e.Retryable = model != ""
		case llm.CodeRateLimit, llm.CodeQuota:
			textQuota := e.Code == llm.CodeQuota && parsed.reason() == ""
			e.Code = llm.CodeRateLimit
			// Cloud Code limits each model on its own; a used-up credit balance is the account's.
			e.Scope = llm.ScopeModel
			if parsed.reason() == "INSUFFICIENT_G1_CREDITS_BALANCE" {
				e.Scope = llm.ScopeCredential
			}
			if e.RetryAfterMS == 0 {
				e.RetryAfterMS = parsed.retryDelay()
			}
			if textQuota || quotaUsedUp(parsed, raw, e.RetryAfterMS) {
				e.Code = llm.CodeQuota
			}
		}
	}})
}

func quotaUsedUp(g *googleError, raw []byte, waitMS int64) bool {
	if !strings.EqualFold(g.Error.Status, "RESOURCE_EXHAUSTED") {
		return false
	}
	switch g.reason() {
	case "QUOTA_EXHAUSTED", "INSUFFICIENT_G1_CREDITS_BALANCE":
		return true
	case "RATE_LIMIT_EXCEEDED":
		return waitMS >= longWait.Milliseconds()
	case "":
		low := strings.ToLower(string(raw))
		return strings.Contains(low, "quota_exhausted") || strings.Contains(low, "quota exhausted")
	}
	return false
}
