package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/stdotwork/pluxy/next/bounded"
	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
	"github.com/stdotwork/pluxy/next/sdk"
)

const (
	clientID         = "app_EMoamEEZ73f0CkXaXp7hrann"
	callbackPath     = "/auth/callback"
	loginScope       = "openid email profile offline_access"
	deviceVerifyPath = "/codex/device"
	deviceCodeLife   = 15 * time.Minute
	refreshLead      = 96 * time.Hour
)

var refreshTimeout = 45 * time.Second

var callbackPorts = []string{"1455", "1457"}

var callbackPortField = protocol.LoginInput{Name: sdk.CallbackPortInput, Label: "Callback port", Optional: true}

var loginMethods = []protocol.LoginMethod{
	{Method: "browser", Kind: protocol.LoginBrowser, Access: protocol.AccessSubscription, Label: "ChatGPT in your browser", Inputs: []protocol.LoginInput{callbackPortField},
		About: "Sign in to ChatGPT in your browser, as the Codex CLI does. Every Codex feature works this way."},
	{Method: "device", Kind: protocol.LoginDevice, Access: protocol.AccessSubscription, Label: "ChatGPT with a code",
		About: "Get a code to enter on a phone or another computer, for a computer with no browser."},
	{Method: "siwc", Kind: protocol.LoginBrowser, Access: protocol.AccessSubscription, Label: "ChatGPT for other apps", Inputs: []protocol.LoginInput{callbackPortField}, More: true,
		About: "Sign in through OpenAI's \"Sign in with ChatGPT\" for other apps, which names pluxy as the app using your plan. A few Codex features do not work this way."},
	{Method: "api_key", Kind: protocol.LoginAPIKey, Access: protocol.AccessKey, Label: "OpenAI API key", Inputs: []protocol.LoginInput{
		{Name: "api_key", Label: "API key", Secret: true},
		{Name: "base_url", Label: "Base URL, for a compatible provider including its /v1 (default OpenAI's)", Optional: true},
	}},
	cliFileLogin,
}

var authClient = sdk.NewClient(sdk.NoRedirects())

func login(ctx context.Context, call sdk.LoginCall, s *sdk.LoginSession) (*protocol.Grant, error) {
	set, err := readSettings(call.Account.Settings)
	if err != nil {
		return nil, err
	}
	switch call.Method {
	case "browser":
		return browserLogin(ctx, set, s, call.Input)
	case "device":
		return deviceLogin(ctx, set, s)
	case "siwc":
		return siwcLogin(ctx, set, s, call.Input)
	case "api_key":
		return apiKeyLogin(ctx, set, call.Input)
	case cliFileMethod:
		return cliLogin(call.Input)
	}
	return nil, &llm.Error{Code: llm.CodeUnsupported, Message: fmt.Sprintf("no login method %q", call.Method), Scope: llm.ScopeRequest}
}

const openAIHost = "api.openai.com"

func apiKeyBase(set settings, input string) (base string, chosen bool, err error) {
	raw := strings.TrimSpace(set.BaseURL)
	if raw == "" {
		raw = strings.TrimSpace(input)
	}
	if raw == "" {
		return strings.TrimRight(defaultAPIBaseURL, "/"), false, nil
	}
	raw = strings.TrimRight(raw, "/")
	u, perr := url.Parse(raw)
	if perr != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return "", true, &llm.Error{Code: llm.CodeInvalidRequest, Scope: llm.ScopeRequest,
			Message: "base_url must be an HTTP or HTTPS URL without user information, a query or a fragment"}
	}
	return raw, !strings.EqualFold(u.Hostname(), openAIHost), nil
}

func keyRefusal(e *llm.Error) bool {
	if e.Code == llm.CodeAuth || e.Code == llm.CodePermission || e.Code == llm.CodeAccountClosed {
		return true
	}
	switch strings.ToLower(e.ProviderCode) {
	case "invalid_api_key", "incorrect_api_key", "account_deactivated":
		return true
	}
	m := strings.ToLower(e.Message)
	return strings.Contains(m, "incorrect api key") || strings.Contains(m, "invalid api key")
}

func apiKeyLogin(ctx context.Context, set settings, input map[string]string) (*protocol.Grant, error) {
	key := strings.TrimSpace(input["api_key"])
	if key == "" {
		return nil, sdk.LoginRefused("enter an API key")
	}
	if strings.ContainsFunc(key, func(r rune) bool { return r < 0x20 || r == 0x7f }) {
		return nil, &llm.Error{Code: llm.CodeInvalidRequest, Message: "the API key has a line break or another control character in it; paste the key alone", Scope: llm.ScopeRequest}
	}
	base, chosen, err := apiKeyBase(set, input["base_url"])
	if err != nil {
		return nil, err
	}
	who := "OpenAI"
	if chosen {
		u, _ := url.Parse(base)
		who = "the provider at " + u.Host
	}
	grant := &protocol.Grant{Credential: &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: key}}
	if b := strings.TrimSpace(input["base_url"]); b != "" && strings.TrimSpace(set.BaseURL) == "" {
		grant.Settings, _ = json.Marshal(map[string]string{"base_url": base})
	}
	redact := protocol.NewRedactor(grant.Credential)
	clean := func(e *llm.Error) error {
		e = redact.Event(llm.Event{Type: llm.EventError, Error: e}).Error
		e.Message = sdk.UpstreamText(e.Message, key)
		e.ProviderCode = sdk.LoginCode(e.ProviderCode)
		e.Raw = nil
		e.Retryable = false
		return e
	}
	parent := ctx
	ctx, cancel := context.WithTimeout(ctx, sdk.KeyTimeoutDefault)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/models", nil)
	if err != nil {
		return nil, &llm.Error{Code: llm.CodeInvalidRequest, Message: "bad base_url", Scope: llm.ScopeRequest}
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Authorization", "Bearer "+key)
	req, sent := sdk.TrackSend(req)
	resp, err := authClient.Do(req)
	if err != nil {
		if parent.Err() != nil {
			return nil, parent.Err()
		}
		e := &llm.Error{Code: llm.CodeUnavailable, Message: "could not reach " + who + ": " + err.Error(), Retryable: !sent(), Scope: llm.ScopeEndpoint}
		e = redact.Event(llm.Event{Type: llm.EventError, Error: e}).Error
		e.Message = sdk.UpstreamText(e.Message, key)
		return nil, e
	}
	defer resp.Body.Close()
	accept := func() (*protocol.Grant, error) {
		if chosen {
			sdk.BindKeyAddress(grant.Credential, base)
		}
		return grant, nil
	}
	if resp.StatusCode == http.StatusOK {
		raw, err := bounded.ReadAll(resp.Body, modelsMaxBody)
		var list struct {
			Data []json.RawMessage `json:"data"`
		}
		if err == nil && json.Unmarshal(raw, &list) == nil && list.Data != nil {
			return accept()
		}
		return nil, &llm.Error{Code: llm.CodeUpstream, Scope: llm.ScopeEndpoint, Status: resp.StatusCode,
			Message: who + " did not answer with a model list, so the key could not be checked"}
	}
	if resp.StatusCode >= 200 && resp.StatusCode <= 299 {
		return nil, &llm.Error{Code: llm.CodeUpstream, Scope: llm.ScopeEndpoint, Status: resp.StatusCode,
			Message: who + " did not answer with a model list, so the key could not be checked"}
	}
	e := replyError(resp, "", false)
	if keyRefusal(e) {
		return nil, sdk.LoginRefused(who + " refused the key")
	}
	if (resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusMethodNotAllowed) && chosen {
		return accept()
	}
	return nil, clean(e)
}

func browserLogin(ctx context.Context, set settings, s sdk.LoginPrompter, input map[string]string) (*protocol.Grant, error) {
	verifier := sdk.RandomString(64)
	sum := sha256.Sum256([]byte(verifier))
	state := sdk.RandomString(32)
	params, redirect, err := awaitRedirect(ctx, set, s, input, "127.0.0.1", state, "Open the link and sign in to ChatGPT.", func(redirect string) string {
		q := url.Values{
			"client_id":                  {clientID},
			"response_type":              {"code"},
			"redirect_uri":               {redirect},
			"scope":                      {loginScope},
			"state":                      {state},
			"code_challenge":             {base64.RawURLEncoding.EncodeToString(sum[:])},
			"code_challenge_method":      {"S256"},
			"prompt":                     {"login"},
			"id_token_add_organizations": {"true"},
			"codex_cli_simplified_flow":  {"true"},
		}
		return strings.TrimRight(set.authBase(), "/") + "/oauth/authorize?" + q.Encode()
	})
	if err != nil {
		return nil, err
	}
	tr, err := exchangeCode(ctx, set, params.Get("code"), verifier, redirect)
	if err != nil {
		return nil, err
	}
	return grantFrom(tr, nil)
}

func callbackPortsFor(input map[string]string) ([]int, error) {
	if raw := strings.TrimSpace(input[sdk.CallbackPortInput]); raw != "" && !slices.Contains(callbackPorts, raw) {
		return nil, &llm.Error{Code: llm.CodeInvalidRequest, Scope: llm.ScopeRequest,
			Message: "callback_port must be " + callbackPorts[0] + " or " + callbackPorts[1] + ": Codex's sign-in returns only to port " + callbackPorts[0] + " or " + callbackPorts[1]}
	}
	ports := make([]int, 0, len(callbackPorts))
	for _, p := range callbackPorts {
		n, _ := strconv.Atoi(p)
		ports = append(ports, n)
	}
	return sdk.CallbackPorts(input, ports...)
}

func awaitRedirect(ctx context.Context, set settings, s sdk.LoginPrompter, input map[string]string, host, state, message string, authURL func(redirect string) string) (url.Values, string, error) {
	ports, err := callbackPortsFor(input)
	if err != nil {
		return nil, "", err
	}
	cb, _ := sdk.ListenCallback(sdk.Callback{Host: host, Path: callbackPath, State: state, Ports: ports,
		NoListen: set.CallbackListen != nil && !*set.CallbackListen})
	defer cb.Close()
	res, err := cb.Await(ctx, s, authURL(cb.RedirectURI()), message)
	if err != nil {
		return nil, "", err
	}
	if res.Error != "" {
		return nil, "", callbackRefusal(res.Error)
	}
	return res.Params, cb.RedirectURI(), nil
}

func callbackRefusal(e string) error {
	return sdk.LoginRefused("sign-in was refused: " + sdk.LoginText(e))
}

func deviceLogin(ctx context.Context, set settings, s sdk.LoginPrompter) (*protocol.Grant, error) {
	base := strings.TrimRight(set.authBase(), "/")
	var uc struct {
		DeviceAuthID string          `json:"device_auth_id"`
		UserCode     string          `json:"user_code"`
		UserCodeAlt  string          `json:"usercode"`
		Interval     json.RawMessage `json:"interval"`
	}
	status, body, err := postJSON(ctx, base+"/api/accounts/deviceauth/usercode", map[string]string{"client_id": clientID})
	if err != nil {
		return nil, requestError(ctx, err)
	}
	if status == http.StatusNotFound {
		return nil, &llm.Error{Code: llm.CodeUnsupported, Message: "device code sign-in is not available for this account; sign in with the browser", Status: status, Scope: llm.ScopeRequest}
	}
	if status < 200 || status > 299 {
		return nil, loginFailure(status, body)
	}
	if json.Unmarshal(body, &uc) != nil {
		return nil, &llm.Error{Code: llm.CodeUpstream, Message: "the login server sent a malformed device code reply", Scope: llm.ScopeEndpoint}
	}
	if uc.UserCode == "" {
		uc.UserCode = uc.UserCodeAlt
	}
	if uc.DeviceAuthID == "" || uc.UserCode == "" {
		return nil, &llm.Error{Code: llm.CodeUpstream, Message: "the login server sent no device code", Scope: llm.ScopeEndpoint}
	}
	if err := s.Prompt(protocol.Prompt{Kind: protocol.LoginDevice, UserCode: uc.UserCode, VerificationURI: base + deviceVerifyPath, ExpiresIn: int64(deviceCodeLife / time.Second),
		Message: "Open the link, sign in to ChatGPT and enter the code."}); err != nil {
		return nil, err
	}
	poll, _ := json.Marshal(map[string]string{"device_auth_id": uc.DeviceAuthID, "user_code": uc.UserCode})
	return sdk.PollDevice(ctx, sdk.DevicePoll{
		Request: func(ctx context.Context) (*http.Request, error) {
			return jsonRequest(ctx, base+"/api/accounts/deviceauth/token", poll)
		},
		Grant: func(ctx context.Context, body []byte) (*protocol.Grant, error) {
			var tok struct {
				AuthorizationCode string `json:"authorization_code"`
				CodeVerifier      string `json:"code_verifier"`
			}
			if json.Unmarshal(body, &tok) != nil || tok.AuthorizationCode == "" || tok.CodeVerifier == "" {
				return nil, &llm.Error{Code: llm.CodeUpstream, Message: "the login server sent an incomplete device sign-in result", Scope: llm.ScopeEndpoint}
			}
			tr, err := exchangeCode(ctx, set, tok.AuthorizationCode, tok.CodeVerifier, base+"/deviceauth/callback")
			if err != nil {
				return nil, err
			}
			return grantFrom(tr, nil)
		},
		Client:          authClient,
		Interval:        pollInterval(uc.Interval),
		ExpiresIn:       deviceCodeLife,
		PollNow:         true,
		PendingStatuses: []int{http.StatusForbidden, http.StatusNotFound},
		Secrets:         []string{uc.DeviceAuthID},
		Service:         "the login server",
		Failure: func(status int, _ http.Header, body []byte) *llm.Error {
			e := loginFailure(status, body)
			if status >= 400 && status < 500 && e.Code != llm.CodeAuth {
				return sdk.LoginRefused(fmt.Sprintf("the device sign-in was refused or its code expired (%d)", status))
			}
			return e
		},
	})
}

func pollInterval(raw json.RawMessage) time.Duration {
	var n int64
	var s string
	switch {
	case json.Unmarshal(raw, &n) == nil:
	case json.Unmarshal(raw, &s) == nil:
		n, _ = strconv.ParseInt(strings.TrimSpace(s), 10, 64)
	}
	return sdk.BoundSeconds(n, sdk.MaxPollInterval)
}

type tokenResponse struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	IDToken      string `json:"id_token"`
	ExpiresIn    int64  `json:"expires_in"`
	Scope        string `json:"scope"`
}

func exchangeCode(ctx context.Context, set settings, code, verifier, redirect string) (*tokenResponse, error) {
	return tokenRequest(ctx, set, "/oauth/token", url.Values{
		"grant_type":    {"authorization_code"},
		"client_id":     {clientID},
		"code":          {code},
		"redirect_uri":  {redirect},
		"code_verifier": {verifier},
	})
}

func refresh(ctx context.Context, call sdk.RefreshCall) (*protocol.Credential, error) {
	set, err := readSettings(call.Account.Settings)
	if err != nil {
		return nil, err
	}
	c := call.Account.Credential
	if c == nil || c.Kind != protocol.CredentialOAuth || c.RefreshToken == "" {
		return nil, &llm.Error{Code: llm.CodeUnsupported, Message: "this credential cannot be renewed", Scope: llm.ScopeRequest}
	}
	var d credentialData
	if len(c.Data) > 0 {
		_ = json.Unmarshal(c.Data, &d)
	}
	if d.SIWC {
		return siwcRefresh(ctx, set, c, d)
	}
	parent := ctx
	ctx, cancel := context.WithTimeout(ctx, refreshTimeout)
	defer cancel()
	body := map[string]string{"client_id": clientID, "grant_type": "refresh_token", "refresh_token": c.RefreshToken}
	if reason := refreshReasons[call.Reason]; reason != "" {
		body["refresh_reason"] = reason
	}
	b, _ := json.Marshal(body)
	req, err := jsonRequest(ctx, strings.TrimRight(set.authBase(), "/")+"/oauth/token", b)
	if err != nil {
		return nil, &llm.Error{Code: llm.CodeInvalidRequest, Message: "bad auth_base_url: " + err.Error(), Scope: llm.ScopeCredential}
	}
	tr, err := tokenReply(ctx, req)
	if err != nil && parent.Err() == nil && errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return nil, &llm.Error{Code: llm.CodeUnavailable, Message: fmt.Sprintf("the login server did not answer within %s", llm.WholeSeconds(refreshTimeout)), Scope: llm.ScopeEndpoint}
	}
	if err != nil {
		return nil, err
	}
	g, err := grantFrom(tr, c)
	if err != nil {
		return nil, err
	}
	return g.Credential, nil
}

var refreshReasons = map[string]string{
	protocol.RefreshScheduled: "scheduled",
	protocol.RefreshExpiry:    "proactive_expiry",
	protocol.RefreshRejected:  "unauthorized_recovery",
	protocol.RefreshManual:    "forced",
}

func tokenRequest(ctx context.Context, set settings, path string, form url.Values) (*tokenResponse, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(set.authBase(), "/")+path, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, &llm.Error{Code: llm.CodeInvalidRequest, Message: "bad auth_base_url: " + err.Error(), Scope: llm.ScopeCredential}
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	return tokenReply(ctx, req)
}

func tokenReply(ctx context.Context, req *http.Request) (*tokenResponse, error) {
	status, body, err := do(req)
	if err != nil {
		return nil, requestError(ctx, err)
	}
	if status != http.StatusOK {
		return nil, loginFailure(status, body)
	}
	var tr tokenResponse
	if json.Unmarshal(body, &tr) != nil || tr.AccessToken == "" {
		return nil, &llm.Error{Code: llm.CodeUpstream, Message: "the token endpoint sent no access token", Scope: llm.ScopeEndpoint}
	}
	return &tr, nil
}

func grantFrom(tr *tokenResponse, old *protocol.Credential) (*protocol.Grant, error) {
	c := &protocol.Credential{Kind: protocol.CredentialOAuth, AccessToken: tr.AccessToken, RefreshToken: tr.RefreshToken}
	var d credentialData
	if old != nil {
		if c.RefreshToken == "" {
			c.RefreshToken = old.RefreshToken
		}
		if len(old.Data) > 0 {
			_ = json.Unmarshal(old.Data, &d)
		}
	}
	if tr.IDToken != "" {
		d.IDToken = tr.IDToken
	}
	claims, _ := parseIDToken(d.IDToken)
	if claims.accountID != "" {
		d.AccountID = claims.accountID
	}
	if d.AccountID == "" && old == nil {
		return nil, &llm.Error{Code: llm.CodeAuth, Message: "the sign-in result names no ChatGPT account", Scope: llm.ScopeCredential}
	}
	c.Data = raw(d)
	now := time.Now()
	if exp := jwtExpiry(c.AccessToken); exp > 0 {
		c.ExpiresAt = min(exp, now.Add(sdk.MaxTokenLife).Unix())
	} else {
		c.ExpiresAt = sdk.ExpiryUnix(now, tr.ExpiresIn)
	}
	if c.ExpiresAt > 0 {
		if at := time.Unix(c.ExpiresAt, 0).Add(-refreshLead); at.After(now) {
			c.RefreshAt = at.Unix()
		}
	}
	identity := map[string]string{}
	if claims.email != "" {
		identity["email"] = claims.email
	}
	if d.AccountID != "" {
		identity["account_id"] = d.AccountID
	}
	return &protocol.Grant{Credential: c, Label: claims.email, Identity: identity}, nil
}

type idClaims struct {
	email, accountID, planType string
}

func parseIDToken(tok string) (idClaims, bool) {
	var c struct {
		Email string `json:"email"`
		Auth  struct {
			AccountID string `json:"chatgpt_account_id"`
			PlanType  string `json:"chatgpt_plan_type"`
		} `json:"https://api.openai.com/auth"`
	}
	if !jwtClaims(tok, &c) {
		return idClaims{}, false
	}
	return idClaims{email: c.Email, accountID: c.Auth.AccountID, planType: c.Auth.PlanType}, true
}

func jwtExpiry(tok string) int64 {
	var c struct {
		Exp int64 `json:"exp"`
	}
	if !jwtClaims(tok, &c) {
		return 0
	}
	return c.Exp
}

func jwtClaims(tok string, v any) bool {
	parts := strings.Split(tok, ".")
	if len(parts) != 3 {
		return false
	}
	b, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(parts[1], "="))
	if err != nil {
		return false
	}
	return json.Unmarshal(b, v) == nil
}

func postJSON(ctx context.Context, endpoint string, v any) (int, []byte, error) {
	b, _ := json.Marshal(v)
	req, err := jsonRequest(ctx, endpoint, b)
	if err != nil {
		return 0, nil, err
	}
	return do(req)
}

func jsonRequest(ctx context.Context, endpoint string, body []byte) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	return req, nil
}

type sentError struct{ error }

func (e sentError) Unwrap() error { return e.error }

func do(req *http.Request) (int, []byte, error) {
	req, sent := sdk.TrackSend(req)
	resp, err := authClient.Do(req)
	if err != nil {
		if sent() {
			err = sentError{err}
		}
		return 0, nil, err
	}
	defer resp.Body.Close()
	body, err := bounded.ReadAll(resp.Body, 1<<20)
	if errors.Is(err, bounded.ErrTooLarge) && resp.StatusCode/100 != 2 {
		err = nil
	}
	if err != nil {
		return 0, nil, sentError{err}
	}
	return resp.StatusCode, body, nil
}

func requestError(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if errors.Is(err, bounded.ErrTooLarge) {
		return &llm.Error{Code: llm.CodeUpstream, Message: "the login server's reply is larger than 1 MiB", Scope: llm.ScopeEndpoint}
	}
	var sent sentError
	return &llm.Error{Code: llm.CodeUnavailable, Message: "could not reach the login server: " + err.Error(), Retryable: !errors.As(err, &sent), Scope: llm.ScopeEndpoint}
}

var grantRefusals = []string{"invalid_grant", "refresh_token_reused", "refresh_token_expired", "refresh_token_invalidated", "token_revoked", "invalid_client"}

func loginFailure(status int, body []byte) *llm.Error {
	var b struct {
		Error json.RawMessage `json:"error"`
	}
	_ = json.Unmarshal(body, &b)
	var code string
	if json.Unmarshal(b.Error, &code) != nil {
		var o struct {
			Code string `json:"code"`
			Type string `json:"type"`
		}
		_ = json.Unmarshal(b.Error, &o)
		code = o.Code
		if code == "" {
			code = o.Type
		}
	}
	code = sdk.LoginCode(code)
	for _, r := range grantRefusals {
		if code == r {
			return &llm.Error{Code: llm.CodeAuth, Message: "OpenAI refused the sign-in (" + code + "); sign in again", Status: status, ProviderCode: code, Scope: llm.ScopeCredential}
		}
	}
	switch {
	case status == http.StatusUnauthorized:
		return &llm.Error{Code: llm.CodeAuth, Message: "OpenAI refused the sign-in; sign in again", Status: status, ProviderCode: code, Scope: llm.ScopeCredential}
	case status == http.StatusTooManyRequests:
		return &llm.Error{Code: llm.CodeRateLimit, Message: "the login server is rate limiting", Status: status, ProviderCode: code, Retryable: true, Scope: llm.ScopeCredential}
	case status >= 500:
		return &llm.Error{Code: llm.CodeUnavailable, Message: fmt.Sprintf("the login server answered %d", status), Status: status, Scope: llm.ScopeEndpoint}
	}
	return &llm.Error{Code: llm.CodeUpstream, Message: fmt.Sprintf("the login server answered %d (%s)", status, code), Status: status, ProviderCode: code, Scope: llm.ScopeEndpoint}
}
