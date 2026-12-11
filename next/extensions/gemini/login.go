package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
	"github.com/stdotwork/pluxy/next/sdk"
)

var loginMethods = []protocol.LoginMethod{
	{Method: "api_key", Kind: protocol.LoginAPIKey, Label: "API key", Inputs: []protocol.LoginInput{
		{Name: "api_key", Label: "Gemini API key, or a Vertex AI express mode key for a Vertex account", Secret: true},
	}},
	{Method: serviceAccountMethod, Kind: protocol.LoginAPIKey, Label: "Vertex AI service account", Inputs: []protocol.LoginInput{
		{Name: serviceAccountMethod, Label: "Service account key (the JSON file from Google Cloud)", Secret: true},
	}, File: serviceAccountFile},
}

func login(ctx context.Context, call sdk.LoginCall, _ *sdk.LoginSession) (*protocol.Grant, error) {
	set, err := readSettings(call.Account.Settings)
	if err != nil {
		return nil, err
	}
	switch call.Method {
	case "api_key":
		return apiKeyLogin(ctx, call, set)
	case serviceAccountMethod:
		return serviceAccountLogin(ctx, set, call.Input[serviceAccountMethod])
	}
	return nil, &llm.Error{Code: llm.CodeUnsupported, Message: fmt.Sprintf("unknown login method %q", call.Method), Scope: llm.ScopeRequest}
}

func refused(msg string) *llm.Error {
	return &llm.Error{Code: llm.CodeAuth, Message: msg, Scope: llm.ScopeCredential}
}

const vertexKeyProbeModel = "gemini-3.8-flash"

func apiKeyLogin(ctx context.Context, call sdk.LoginCall, set settings) (*protocol.Grant, error) {
	opts := []sdk.KeyOption{sdk.KeyClient(authClient), sdk.RefusalMessage("Google refused the key")}
	if set.Vertex != nil {
		return sdk.APIKeyLogin(ctx, call, vertexKeyProbe(set), vertexKeyAccepted, append(opts, sdk.KeyService("Vertex AI"))...)
	}
	probe := func(ctx context.Context, key string) (*http.Request, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, set.BaseURL+"/v1beta/models?pageSize=1", nil)
		if err != nil {
			return nil, &llm.Error{Code: llm.CodeInvalidRequest, Message: "bad base_url: " + err.Error(), Scope: llm.ScopeCredential}
		}
		req.Header.Set("X-Goog-Api-Key", key)
		return req, nil
	}
	return sdk.APIKeyLogin(ctx, call, probe, keyAccepted, append(opts, sdk.KeyService("the Gemini API"))...)
}

func vertexKeyProbe(set settings) sdk.KeyProbe {
	return func(ctx context.Context, key string) (*http.Request, error) {
		t, err := set.Vertex.resolve(ctx, set.BaseURL, &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: key}, vertexKeyProbeModel, ":countTokens")
		if err != nil {
			return nil, err
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, t.url, strings.NewReader(`{"contents":[{"role":"user","parts":[{"text":"hi"}]}]}`))
		if err != nil {
			return nil, &llm.Error{Code: llm.CodeInvalidRequest, Message: "bad base_url: " + err.Error(), Scope: llm.ScopeCredential}
		}
		req.Header.Set("Content-Type", "application/json")
		t.authorize(req.Header)
		return req, nil
	}
}

func keyAccepted(r sdk.KeyReply) error {
	return probeReply(r, "")
}

func vertexKeyAccepted(r sdk.KeyReply) error {
	err := probeReply(r, vertexKeyProbeModel)
	if e, ok := err.(*llm.Error); ok && (e.Code == llm.CodeRateLimit || e.Code == llm.CodeQuota || (e.Code == llm.CodeNotFound && e.Retryable)) {
		return nil
	}
	return err
}

func probeReply(r sdk.KeyReply, model string) error {
	if r.Status >= 200 && r.Status <= 299 {
		return nil
	}
	return statusError(context.Background(), r.Status, r.Header, r.Body, model, "")
}

func serviceAccountLogin(ctx context.Context, set settings, key string) (*protocol.Grant, error) {
	key = strings.TrimSpace(key)
	if key == "" {
		return nil, &llm.Error{Code: llm.CodeInvalidRequest, Message: errNoServiceAccount.Error(), Scope: llm.ScopeRequest}
	}
	if !json.Valid([]byte(key)) {
		return nil, &llm.Error{Code: llm.CodeInvalidRequest, Message: "the service account key is not JSON", Scope: llm.ScopeRequest}
	}
	sa, err := readServiceAccount(json.RawMessage(key))
	if err != nil {
		return nil, err
	}
	if set.Vertex == nil || set.Vertex.Project == "" {
		msg := "set the account's vertex.project setting to the Google Cloud project to use"
		if sa.ProjectID != "" {
			msg += fmt.Sprintf(" (the key belongs to %q)", sa.ProjectID)
		}
		return nil, &llm.Error{Code: llm.CodeInvalidRequest, Message: msg, Scope: llm.ScopeRequest}
	}
	ctx, sent := sdk.TrackSendContext(ctx)
	if _, err := tokens.get(ctx, sa); err != nil {
		var e *llm.Error
		if errors.As(err, &e) {
			switch {
			case e.Code == llm.CodeAuth:
				return nil, refused(e.Message)
			case e.Code == llm.CodeUnavailable && e.Status == 0:
				c := *e
				c.Retryable = !sent()
				return nil, &c
			case e.Code == llm.CodeUnavailable && e.Status >= 500:
				c := *e
				c.Retryable = false
				return nil, &c
			}
		}
		return nil, err
	}
	data := map[string]string{"client_email": sa.ClientEmail, "private_key": sa.PrivateKey}
	if sa.TokenURI != defaultTokenURI {
		data["token_uri"] = sa.TokenURI
	}
	b, _ := json.Marshal(data)
	return &protocol.Grant{
		Credential: &protocol.Credential{Kind: CredentialServiceAccount, Data: b},
		Identity:   serviceAccountIdentity(sa.ClientEmail),
	}, nil
}

func serviceAccountIdentity(clientEmail string) map[string]string {
	if clientEmail = strings.TrimSpace(clientEmail); clientEmail == "" {
		return nil
	}
	return map[string]string{"client_email": clientEmail}
}
