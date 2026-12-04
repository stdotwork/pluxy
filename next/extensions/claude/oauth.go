package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
	"github.com/stdotwork/pluxy/next/sdk"
)

const (
	defaultAuthorizeURL = "https://claude.ai/oauth/authorize"
	defaultTokenURL     = "https://platform.claude.com/v1/oauth/token"
	defaultClientID     = "9d1c250a-e61b-44d9-88ed-5944d1962f5e"
)

const (
	defaultCallbackPort = "54545"
	callbackPath        = "/callback"
	loginExpiry         = 15 * time.Minute
)

func callbackAddr(set settings) string { return "127.0.0.1:" + set.CallbackPort }

func redirectURI(set settings) string { return "http://localhost:" + set.CallbackPort + callbackPath }

const scopes = "user:profile user:inference user:sessions:claude_code user:mcp_servers user:file_upload"

const renewAhead = time.Hour

var loginMethods = []protocol.LoginMethod{
	{Method: "subscription", Kind: protocol.LoginBrowser, Label: "Claude subscription"},
	{Method: "api_key", Kind: protocol.LoginAPIKey, Label: "API key", Inputs: []protocol.LoginInput{
		{Name: "api_key", Label: "Anthropic API key", Secret: true},
	}},
	{Method: "setup_token", Kind: protocol.LoginAPIKey, Label: "Setup token", Inputs: []protocol.LoginInput{
		{Name: "setup_token", Label: "Token from claude setup-token", Secret: true},
	}},
}

func login(ctx context.Context, call sdk.LoginCall, s *sdk.LoginSession) (*protocol.Grant, error) {
	set, err := readSettings(call.Account.Settings)
	if err != nil {
		return nil, err
	}
	switch call.Method {
	case "subscription":
		return subscriptionLogin(ctx, set, s)
	case "api_key":
		return apiKeyLogin(ctx, set, call.Input["api_key"])
	case "setup_token":
		return setupTokenLogin(call.Input["setup_token"])
	}
	return nil, &llm.Error{Code: llm.CodeUnsupported, Message: fmt.Sprintf("unknown login method %q", call.Method), Scope: llm.ScopeRequest}
}

func subscriptionLogin(ctx context.Context, set settings, s *sdk.LoginSession) (*protocol.Grant, error) {
	verifier := randomString(32)
	sum := sha256.Sum256([]byte(verifier))
	state := randomString(32)
	authURL := set.AuthorizeURL + "?" + url.Values{
		"code":                  {"true"},
		"client_id":             {set.ClientID},
		"response_type":         {"code"},
		"redirect_uri":          {redirectURI(set)},
		"scope":                 {scopes},
		"code_challenge":        {base64.RawURLEncoding.EncodeToString(sum[:])},
		"code_challenge_method": {"S256"},
		"state":                 {state},
	}.Encode()
	code, err := awaitCode(ctx, set, s, authURL, state)
	if err != nil {
		return nil, err
	}
	var tr tokenResponse
	if f := tokenPost(ctx, set.TokenURL, map[string]string{
		"grant_type":    "authorization_code",
		"code":          code,
		"redirect_uri":  redirectURI(set),
		"client_id":     set.ClientID,
		"code_verifier": verifier,
		"state":         state,
	}, &tr); f != nil {
		return nil, requestError(ctx, f)
	}
	if tr.AccessToken == "" {
		return nil, &llm.Error{Code: llm.CodeUpstream, Message: "the token endpoint sent no access token", Scope: llm.ScopeEndpoint}
	}
	return &protocol.Grant{Credential: tr.credential(time.Now()), Label: tr.Account.EmailAddress, Identity: tr.identity()}, nil
}

type signIn struct{ code, state, failure string }

func awaitCode(ctx context.Context, set settings, s *sdk.LoginSession, authURL, state string) (string, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	pasteAddress := "Open the URL and sign in to Claude. Then paste the address the browser was sent to (it starts with " + redirectURI(set) + "), or the code the page shows."
	prompt := protocol.Prompt{
		Kind:      protocol.PromptBrowser,
		Message:   pasteAddress,
		URL:       authURL,
		ExpiresIn: int64(loginExpiry / time.Second),
		Inputs:    []protocol.LoginInput{{Name: "redirect_url", Label: "Redirect address or code"}},
	}
	redirects := make(chan signIn, 1)
	if set.CallbackListen == nil || *set.CallbackListen {
		stop, err := listenCallback(callbackAddr(set), callbackHandler(state, redirects))
		if err != nil {
			prompt.Message = "pluxy could not listen on " + callbackAddr(set) + " (another sign-in or program may be using it), so it cannot catch the redirect. " + pasteAddress
		} else {
			defer stop()
			prompt.Message = "Open the URL and sign in to Claude. If the page you end on does not load, paste its address here, or the code the page shows."
		}
	}
	if err := s.Prompt(prompt); err != nil {
		return "", err
	}
	pastes := forwardInputs(ctx, s.Input)
	for {
		var got signIn
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case got = <-redirects:
		case in := <-pastes:
			got.code, got.state, got.failure = readCallback(in["redirect_url"])
			if got.failure == "" && (got.code == "" || got.state != state) {
				prompt.Message = "That is not the result of this sign-in; open the URL, sign in, and paste the whole address the browser was sent to, or the code the page shows."
				if err := s.Prompt(prompt); err != nil {
					return "", err
				}
				continue
			}
		}
		switch {
		case got.failure != "":
			return "", callbackRefusal(got.failure)
		case got.code == "":
			return "", refused("the sign-in result has no authorization code")
		}
		return got.code, nil
	}
}

func forwardInputs(ctx context.Context, input func(context.Context) (map[string]string, error)) <-chan map[string]string {
	inputs := make(chan map[string]string)
	go func() {
		for {
			in, err := input(ctx)
			if err != nil {
				return
			}
			select {
			case inputs <- in:
			case <-ctx.Done():
				return
			}
		}
	}()
	return inputs
}

func callbackHandler(state string, redirects chan<- signIn) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		code, got := codeAndState(q)
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		if got != state {
			w.WriteHeader(http.StatusBadRequest)
			fmt.Fprintln(w, "This sign-in result is not for the login pluxy is waiting for.")
			return
		}
		select {
		case redirects <- signIn{code: code, state: got, failure: q.Get("error")}:
		default:
		}
		if q.Get("error") != "" {
			fmt.Fprintln(w, "Sign-in was refused. You can close this window and go back to pluxy.")
			return
		}
		fmt.Fprintln(w, "Signed in. You can close this window and go back to pluxy.")
	}
}

func listenCallback(addr string, h http.HandlerFunc) (stop func(), err error) {
	l, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, err
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET "+callbackPath, h)
	srv := &http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	go func() { _ = srv.Serve(l) }()
	return func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		if srv.Shutdown(ctx) != nil {
			_ = srv.Close()
		}
	}, nil
}

func readCallback(pasted string) (code, state, failure string) {
	pasted = strings.TrimSpace(pasted)
	if u, err := url.Parse(pasted); err == nil && u.Scheme != "" && u.Host != "" {
		q := u.Query()
		if e := q.Get("error"); e != "" {
			return "", "", e
		}
		code, state = codeAndState(q)
		return code, state, ""
	}
	code, state, _ = strings.Cut(pasted, "#")
	return code, state, ""
}

func codeAndState(q url.Values) (code, state string) {
	code, state = q.Get("code"), q.Get("state")
	if c, s, ok := strings.Cut(code, "#"); ok && state == "" {
		return c, s
	}
	return code, state
}

func setupTokenLogin(token string) (*protocol.Grant, error) {
	token = strings.TrimSpace(token)
	switch {
	case token == "":
		return nil, &llm.Error{Code: llm.CodeInvalidRequest, Message: "enter the token claude setup-token printed", Scope: llm.ScopeRequest}
	case !isOAuthToken(token):
		return nil, refused("this is not a setup token (a setup token contains sk-ant-oat); add an API key with the api_key method")
	}
	return &protocol.Grant{Credential: &protocol.Credential{Kind: protocol.CredentialOAuth, AccessToken: token}}, nil
}

func apiKeyLogin(ctx context.Context, set settings, key string) (*protocol.Grant, error) {
	key = strings.TrimSpace(key)
	if key == "" {
		return nil, &llm.Error{Code: llm.CodeInvalidRequest, Message: "enter an API key", Scope: llm.ScopeRequest}
	}
	if isOAuthToken(key) {
		return setupTokenLogin(key)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, set.BaseURL+"/v1/models?limit=1", nil)
	if err != nil {
		return nil, &llm.Error{Code: llm.CodeInvalidRequest, Message: "bad base_url: " + err.Error(), Scope: llm.ScopeCredential}
	}
	req.Header.Set("X-Api-Key", key)
	req.Header.Set("Anthropic-Version", anthropicVersion)
	req, sent := sdk.TrackSend(req)
	resp, err := client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, &llm.Error{Code: llm.CodeUnavailable, Message: "could not reach Anthropic: " + err.Error(), Retryable: !sent(), Scope: llm.ScopeEndpoint}
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusOK:
		return &protocol.Grant{Credential: &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: key}}, nil
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
		return nil, refused("Anthropic refused the key")
	default:
		e := upstreamError(resp, "", false)
		if e.Code == llm.CodeAccountClosed {
			return nil, refused("Anthropic refused the key")
		}
		if e.Status >= 500 {
			e.Retryable = false
		}
		r := protocol.NewRedactor(&protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: key})
		return nil, r.Event(llm.Event{Type: llm.EventError, Error: e}).Error
	}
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
	var tr tokenResponse
	if f := tokenPost(ctx, set.TokenURL, map[string]string{
		"grant_type":    "refresh_token",
		"refresh_token": c.RefreshToken,
		"client_id":     set.ClientID,
	}, &tr); f != nil {
		return nil, requestError(ctx, f)
	}
	if tr.AccessToken == "" {
		return nil, &llm.Error{Code: llm.CodeUpstream, Message: "the token endpoint sent no access token", Scope: llm.ScopeEndpoint}
	}
	out := tr.credential(time.Now())
	if out.RefreshToken == "" {
		out.RefreshToken = c.RefreshToken
	}
	return out, nil
}

type tokenResponse struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	ExpiresIn    int64  `json:"expires_in"`
	Account      struct {
		UUID         string `json:"uuid"`
		EmailAddress string `json:"email_address"`
	} `json:"account"`
	Organization struct {
		UUID string `json:"uuid"`
	} `json:"organization"`
}

func (tr *tokenResponse) identity() map[string]string {
	id := map[string]string{}
	for k, v := range map[string]string{"email": tr.Account.EmailAddress, "account_id": tr.Account.UUID, "organization_id": tr.Organization.UUID} {
		if v != "" {
			id[k] = v
		}
	}
	return id
}

func (tr *tokenResponse) credential(now time.Time) *protocol.Credential {
	c := &protocol.Credential{Kind: protocol.CredentialOAuth, AccessToken: tr.AccessToken, RefreshToken: tr.RefreshToken}
	if exp := sdk.ExpiryUnix(now, tr.ExpiresIn); exp > 0 {
		c.ExpiresAt = exp
		ahead := min(int64(renewAhead/time.Second), (exp-now.Unix())/2)
		c.RefreshAt = c.ExpiresAt - ahead
	}
	return c
}

type tokenFailure struct {
	status       int
	code         string
	retryAfterMS int64
	err          error
	sent         bool
}

func tokenPost(ctx context.Context, endpoint string, fields map[string]string, out any) *tokenFailure {
	body, _ := json.Marshal(fields)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return &tokenFailure{err: err}
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req, sent := sdk.TrackSend(req)
	resp, err := client.Do(req)
	if err != nil {
		return &tokenFailure{err: err, sent: sent()}
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		var e struct {
			Error any `json:"error"`
		}
		_ = json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&e)
		f := &tokenFailure{status: resp.StatusCode, retryAfterMS: sdk.RetryAfter(resp.Header.Get("Retry-After"), time.Now()), sent: true}
		switch v := e.Error.(type) {
		case string:
			f.code = v
		case map[string]any:
			f.code, _ = v["type"].(string)
		}
		f.code = sdk.LoginCode(f.code)
		return f
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(out); err != nil {
		return &tokenFailure{status: resp.StatusCode, err: fmt.Errorf("the reply is not valid JSON: %w", err), sent: true}
	}
	return nil
}

func requestError(ctx context.Context, f *tokenFailure) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return tokenError(f)
}

var terminalCodes = map[string]bool{
	"invalid_grant":             true,
	"invalid_client":            true,
	"unauthorized_client":       true,
	"refresh_token_reused":      true,
	"refresh_token_expired":     true,
	"refresh_token_invalidated": true,
	"token_revoked":             true,
}

func tokenError(f *tokenFailure) error {
	switch {
	case f.status == 0:
		return &llm.Error{Code: llm.CodeUnavailable, Message: fmt.Sprintf("could not reach the token endpoint: %v", f.err), Retryable: !f.sent, Scope: llm.ScopeEndpoint}
	case f.err != nil:
		return &llm.Error{Code: llm.CodeUpstream, Message: f.err.Error(), Status: f.status, Scope: llm.ScopeEndpoint}
	case terminalCodes[f.code] || f.status == http.StatusUnauthorized:
		return &llm.Error{Code: llm.CodeAuth, Message: "Claude refused the grant; log in again", Status: f.status, ProviderCode: f.code, Scope: llm.ScopeCredential}
	case f.status == http.StatusTooManyRequests:
		return &llm.Error{Code: llm.CodeRateLimit, Message: "the token endpoint is rate limiting", Status: f.status, ProviderCode: f.code, Retryable: true, Scope: llm.ScopeEndpoint, RetryAfterMS: f.retryAfterMS}
	case f.status >= 500:
		return &llm.Error{Code: llm.CodeUnavailable, Message: fmt.Sprintf("the token endpoint answered %d", f.status), Status: f.status, Scope: llm.ScopeEndpoint, RetryAfterMS: f.retryAfterMS}
	default:
		return &llm.Error{Code: llm.CodeUpstream, Message: fmt.Sprintf("the token endpoint answered %d (%s)", f.status, f.code), Status: f.status, ProviderCode: f.code, Scope: llm.ScopeEndpoint}
	}
}

func callbackRefusal(failure string) error {
	return refused("Claude refused the sign-in: " + sdk.LoginText(failure))
}

func refused(msg string) error {
	return &llm.Error{Code: llm.CodeAuth, Message: msg, Scope: llm.ScopeCredential}
}

func randomString(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}
