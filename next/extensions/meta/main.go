package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/stdotwork/pluxy/next/bounded"
	"github.com/stdotwork/pluxy/next/format/openairesponses"
	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
	"github.com/stdotwork/pluxy/next/sdk"
	"github.com/stdotwork/pluxy/next/wirecase"
)

const (
	id      = "pluxy/meta"
	version = "0.1.0"
)

const defaultBaseURL = "https://api.meta.ai/v1"

const notFoundCooldownMS = 5 * 60 * 1000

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
		Catalogue:    &protocol.Catalogue{Providers: []string{"meta"}},
		Credential:   &protocol.CredentialShape{Public: []string{"base_url"}},
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, "meta:", err)
		os.Exit(1)
	}
}

type settings struct {
	BaseURL     string `json:"base_url"`
	AuthBaseURL string `json:"auth_base_url"`
	MintURL     string `json:"mint_url"`
}

func readSettings(raw json.RawMessage) (settings, error) {
	var s settings
	if len(raw) > 0 && string(raw) != "null" {
		if err := json.Unmarshal(raw, &s); err != nil {
			return s, &llm.Error{Code: llm.CodeInvalidRequest, Message: "account settings are not valid JSON", Scope: llm.ScopeCredential}
		}
	}
	s.BaseURL = strings.TrimRight(s.BaseURL, "/")
	s.AuthBaseURL = strings.TrimRight(sdk.TestLoginHost(s.AuthBaseURL), "/")
	if s.AuthBaseURL == "" {
		s.AuthBaseURL = defaultAuthBaseURL
	}
	if s.MintURL = sdk.TestLoginHost(s.MintURL); s.MintURL == "" {
		s.MintURL = defaultMintURL
	}
	return s, nil
}

type credentialData struct {
	BaseURL string `json:"base_url,omitempty"`
}

var client = sdk.NewClient()

func target(s settings, c *protocol.Credential) (key, baseURL string, err error) {
	baseURL = s.BaseURL
	switch {
	case c == nil:
	case c.Kind == protocol.CredentialOAuth && c.AccessToken != "" && !strings.HasPrefix(c.AccessToken, "dca:"):
		key = c.AccessToken
		var d credentialData
		_ = json.Unmarshal(c.Data, &d)
		if baseURL == "" {
			baseURL = strings.TrimRight(d.BaseURL, "/")
		}
	case c.Kind == protocol.CredentialAPIKey && c.APIKey != "" && !strings.HasPrefix(c.APIKey, "dca:"):
		key = c.APIKey
	}
	if baseURL == "" {
		baseURL = defaultBaseURL
	}
	if key == "" {
		return "", "", &llm.Error{Code: llm.CodeAuth, Message: "the account has no Meta API key (a dca: login token is not one; log in again)", Scope: llm.ScopeCredential}
	}
	return key, baseURL, nil
}

func generate(ctx context.Context, call sdk.Call, out *sdk.Stream) error {
	s, err := readSettings(call.Account.Settings)
	if err != nil {
		return err
	}
	key, baseURL, err := target(s, call.Account.Credential)
	if err != nil {
		return err
	}
	body, tr, err := buildBody(call.Request)
	if err != nil {
		return err
	}
	send := &reporting{Stream: out, tr: tr}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, baseURL+"/responses", bytes.NewReader(body))
	if err != nil {
		return &llm.Error{Code: llm.CodeInvalidRequest, Message: "bad base_url: " + err.Error(), Scope: llm.ScopeCredential}
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+key)
	req.Header.Set("Accept", "text/event-stream")
	req.Header.Set("Cache-Control", "no-cache")
	clientIdentity(req.Header)

	resp, err := client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return &llm.Error{Code: llm.CodeUnavailable, Message: "upstream unreachable: " + err.Error(), Scope: llm.ScopeEndpoint, Retryable: sdk.Retryable(err)}
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		raw, _ := bounded.ReadAll(resp.Body, 1<<20)
		return replyError(resp.StatusCode, raw, resp.Header, call.Request.Model, time.Now())
	}
	if wirecase.IsEventStream(resp.Header.Get("Content-Type")) {
		return relay(ctx, resp.Body, send, call.Request.Model)
	}
	raw, err := sdk.ReadReply(ctx, resp)
	if err != nil {
		return err
	}
	events, err := openairesponses.DecodeResponse(raw)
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
	return r.Stream.Send(ev)
}
