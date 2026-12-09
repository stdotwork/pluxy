package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"time"

	"github.com/stdotwork/pluxy/next/bounded"
	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
	"github.com/stdotwork/pluxy/next/sdk"
)

const (
	id      = "pluxy/quota-readers"
	version = "0.1.0"
)

const maxReply = 1 << 20

var client = sdk.NewClient(sdk.NoRedirects(), sdk.WithTimeout(30*time.Second))

type service struct {
	id       string
	name     string
	base     func(raw string) (string, error)
	request  func(ctx context.Context, base, key string) (*http.Request, error)
	refine   func(e *llm.Error, body sdk.StatusBody)
	quota    func(body []byte, now time.Time) (*protocol.Quota, error)
	keyLabel string
}

var services = []service{ollama, zai}

var loginMethods = func() []protocol.LoginMethod {
	methods := make([]protocol.LoginMethod, 0, len(services))
	for _, s := range services {
		methods = append(methods, protocol.LoginMethod{Method: s.id, Kind: protocol.LoginAPIKey, Label: s.keyLabel, Inputs: []protocol.LoginInput{
			{Name: "api_key", Label: "API key", Secret: true},
		}})
	}
	return methods
}()

func main() {
	err := sdk.Serve(sdk.Extension{ID: id, Version: version, LoginMethods: loginMethods, Login: login, Quota: quota})
	if err != nil {
		fmt.Fprintln(os.Stderr, "quota-readers:", err)
		os.Exit(1)
	}
}

type settings struct {
	Service string `json:"service"`
	BaseURL string `json:"base_url"`
}

func readSettings(raw json.RawMessage) (settings, error) {
	var s settings
	if len(raw) > 0 && string(raw) != "null" {
		if err := json.Unmarshal(raw, &s); err != nil {
			return s, &llm.Error{Code: llm.CodeInvalidRequest, Message: "account settings are not valid JSON", Scope: llm.ScopeCredential}
		}
	}
	return s, nil
}

func serviceByID(id string) (service, bool) {
	for _, s := range services {
		if s.id == id {
			return s, true
		}
	}
	return service{}, false
}

func login(ctx context.Context, call sdk.LoginCall, _ *sdk.LoginSession) (*protocol.Grant, error) {
	svc, ok := serviceByID(call.Method)
	if !ok {
		return nil, &llm.Error{Code: llm.CodeUnsupported, Message: fmt.Sprintf("no login method %q", call.Method), Scope: llm.ScopeRequest}
	}
	s, err := readSettings(call.Account.Settings)
	if err != nil {
		return nil, err
	}
	if s.Service != "" && s.Service != svc.id {
		return nil, &llm.Error{Code: llm.CodeInvalidRequest, Message: "this account reads another service's quota; add a new account for " + svc.name, Scope: llm.ScopeRequest}
	}
	base, err := svc.base(s.BaseURL)
	if err != nil {
		return nil, err
	}
	probe := func(ctx context.Context, key string) (*http.Request, error) { return svc.request(ctx, base, key) }
	classify := func(r sdk.KeyReply) error {
		if r.Status != http.StatusOK {
			return svc.failure("", r.Status, r.Header, r.Body)
		}
		_, err := svc.quota(r.Body, time.Now())
		return err
	}
	return sdk.APIKeyLogin(ctx, call, probe, classify,
		sdk.KeyClient(client),
		sdk.KeyService(svc.name),
		sdk.RefusalMessage(svc.name+" did not accept the key"),
		sdk.KeyGrant(func(g *protocol.Grant) {
			g.Settings, _ = json.Marshal(map[string]string{"service": svc.id})
			g.Label = svc.name
		}))
}

func quota(ctx context.Context, call sdk.QuotaCall) (*protocol.Quota, error) {
	s, err := readSettings(call.Account.Settings)
	if err != nil {
		return nil, err
	}
	svc, ok := serviceByID(s.Service)
	if !ok {
		return nil, &llm.Error{Code: llm.CodeInvalidRequest, Message: "the account names no service to read quota from; add it again", Scope: llm.ScopeCredential}
	}
	c := call.Account.Credential
	if c == nil || c.Kind != protocol.CredentialAPIKey || c.APIKey == "" {
		return nil, &llm.Error{Code: llm.CodeAuth, Message: "the account has no " + svc.name + " API key", Scope: llm.ScopeCredential}
	}
	base, err := svc.base(s.BaseURL)
	if err != nil {
		return nil, err
	}
	req, err := svc.request(ctx, base, c.APIKey)
	if err != nil {
		return nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, &llm.Error{Code: llm.CodeUnavailable, Message: svc.name + " is unreachable", Scope: llm.ScopeEndpoint, Retryable: true}
	}
	defer resp.Body.Close()
	body, err := bounded.ReadAll(resp.Body, maxReply)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if errors.Is(err, bounded.ErrTooLarge) {
			return nil, &llm.Error{Code: llm.CodeUpstream, Message: svc.name + "'s reply is too large", Scope: llm.ScopeEndpoint}
		}
		return nil, &llm.Error{Code: llm.CodeUnavailable, Message: svc.name + "'s reply broke off", Scope: llm.ScopeEndpoint, Retryable: true}
	}
	if resp.StatusCode != http.StatusOK {
		return nil, svc.failure(c.APIKey, resp.StatusCode, resp.Header, body)
	}
	return svc.quota(body, time.Now())
}

func (s service) failure(key string, status int, header http.Header, body []byte) *llm.Error {
	opts := sdk.StatusOptions{Refine: s.refine}
	if key != "" {
		opts.Secrets = []string{key}
	}
	return sdk.StatusError(status, header, body, opts)
}

func percentUsed(remaining float64) *float64 {
	used := min(100, max(0, 100-remaining))
	return &used
}

func clamp(p float64) *float64 {
	p = min(100, max(0, p))
	return &p
}
