package quotereader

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
	LoginMethod = "api_key"
	maxReply    = 1 << 20
)

var client = sdk.NewClient(sdk.NoRedirects(), sdk.WithTimeout(30*time.Second))

type Service struct {
	Name     string
	KeyLabel string
	Base     func(raw string) (string, error)
	Request  func(ctx context.Context, base, key string) (*http.Request, error)
	Refine   func(e *llm.Error, body sdk.StatusBody)
	Quota    func(body []byte, now time.Time) (*protocol.Quota, error)
}

func Extension(id, version string, svc Service) sdk.Extension {
	return sdk.Extension{
		ID:      id,
		Version: version,
		LoginMethods: []protocol.LoginMethod{{Method: LoginMethod, Kind: protocol.LoginAPIKey, Label: svc.KeyLabel, Inputs: []protocol.LoginInput{
			{Name: "api_key", Label: "API key", Secret: true},
		}}},
		Login: svc.login,
		Quota: svc.quota,
	}
}

func Serve(id, version string, svc Service) {
	if err := sdk.Serve(Extension(id, version, svc)); err != nil {
		fmt.Fprintln(os.Stderr, id+":", err)
		os.Exit(1)
	}
}

type settings struct {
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

func (svc Service) login(ctx context.Context, call sdk.LoginCall, _ *sdk.LoginSession) (*protocol.Grant, error) {
	if call.Method != LoginMethod {
		return nil, &llm.Error{Code: llm.CodeUnsupported, Message: fmt.Sprintf("no login method %q", call.Method), Scope: llm.ScopeRequest}
	}
	s, err := readSettings(call.Account.Settings)
	if err != nil {
		return nil, err
	}
	base, err := svc.Base(s.BaseURL)
	if err != nil {
		return nil, err
	}
	probe := func(ctx context.Context, key string) (*http.Request, error) { return svc.Request(ctx, base, key) }
	classify := func(r sdk.KeyReply) error {
		if r.Status != http.StatusOK {
			return svc.failure("", r.Status, r.Header, r.Body)
		}
		_, err := svc.Quota(r.Body, time.Now())
		return err
	}
	return sdk.APIKeyLogin(ctx, call, probe, classify,
		sdk.KeyClient(client),
		sdk.KeyService(svc.Name),
		sdk.RefusalMessage(svc.Name+" did not accept the key"),
		sdk.KeyGrant(func(g *protocol.Grant) { g.Label = svc.Name }))
}

func (svc Service) quota(ctx context.Context, call sdk.QuotaCall) (*protocol.Quota, error) {
	s, err := readSettings(call.Account.Settings)
	if err != nil {
		return nil, err
	}
	c := call.Account.Credential
	if c == nil || c.Kind != protocol.CredentialAPIKey || c.APIKey == "" {
		return nil, &llm.Error{Code: llm.CodeAuth, Message: "the account has no " + svc.Name + " API key", Scope: llm.ScopeCredential}
	}
	base, err := svc.Base(s.BaseURL)
	if err != nil {
		return nil, err
	}
	req, err := svc.Request(ctx, base, c.APIKey)
	if err != nil {
		return nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, &llm.Error{Code: llm.CodeUnavailable, Message: svc.Name + " is unreachable", Scope: llm.ScopeEndpoint, Retryable: true}
	}
	defer resp.Body.Close()
	body, err := bounded.ReadAll(resp.Body, maxReply)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if errors.Is(err, bounded.ErrTooLarge) {
			return nil, &llm.Error{Code: llm.CodeUpstream, Message: svc.Name + "'s reply is too large", Scope: llm.ScopeEndpoint}
		}
		return nil, &llm.Error{Code: llm.CodeUnavailable, Message: svc.Name + "'s reply broke off", Scope: llm.ScopeEndpoint, Retryable: true}
	}
	if resp.StatusCode != http.StatusOK {
		return nil, svc.failure(c.APIKey, resp.StatusCode, resp.Header, body)
	}
	return svc.Quota(body, time.Now())
}

func (svc Service) failure(key string, status int, header http.Header, body []byte) *llm.Error {
	opts := sdk.StatusOptions{Refine: svc.Refine}
	if key != "" {
		opts.Secrets = []string{key}
	}
	return sdk.StatusError(status, header, body, opts)
}

func PercentUsed(remaining float64) *float64 {
	used := min(100, max(0, 100-remaining))
	return &used
}

func Clamp(p float64) *float64 {
	p = min(100, max(0, p))
	return &p
}
