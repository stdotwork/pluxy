package main

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/stdotwork/pluxy/internal/thismachine"
	"github.com/stdotwork/pluxy/sdk"
	"github.com/stdotwork/pluxy/sdk/llm"
	"github.com/stdotwork/pluxy/sdk/protocol"
	"github.com/stdotwork/pluxy/sdk/wirecase"
)

var loginMethods = []protocol.LoginMethod{
	{Method: "api_key", Kind: protocol.LoginAPIKey, Label: "OpenAI-compatible API key", Inputs: []protocol.LoginInput{
		{Name: "base_url", Label: "Service address, such as https://openrouter.ai/api/v1 or http://localhost:11434"},
		{Name: "api_key", Label: "API key. Leave blank for a local server that needs no key (Ollama, LM Studio, vLLM, llama.cpp).", Secret: true, Optional: true},
		{Name: "wire_api", Label: "How pluxy talks to it. Leave blank for most services (uses chat). Other values: responses, messages, gemini.", Optional: true},
		{Name: "quota", Label: "How pluxy checks your remaining balance. Leave blank for most services (detected from the address). Values: openrouter, deepseek, moonshot, siliconflow, none.", Optional: true},
	}},
}

func login(ctx context.Context, call sdk.LoginCall, _ *sdk.LoginSession) (*protocol.Grant, error) {
	if call.Method != "api_key" {
		return nil, &llm.Error{Code: llm.CodeUnsupported, Message: fmt.Sprintf("unknown login method %q", call.Method), Scope: llm.ScopeRequest}
	}
	var set settings
	if err := sdk.DecodeSettings(call.Account.Settings, &set); err != nil {
		return nil, err
	}
	var explicit map[string]json.RawMessage
	_ = json.Unmarshal(call.Account.Settings, &explicit)
	for _, name := range []string{"base_url", "wire_api", "quota"} {
		if raw, ok := explicit[name]; ok && bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
			return nil, &llm.Error{Code: llm.CodeInvalidRequest, Message: name + " must be a string, not null", Scope: llm.ScopeRequest}
		}
	}
	if set.BaseURL == "" {
		set.BaseURL = call.Input["base_url"]
	}
	if set.WireAPI == "" {
		set.WireAPI = call.Input["wire_api"]
	}
	if set.Quota == "" {
		set.Quota = call.Input["quota"]
	}
	set.BaseURL = sdk.BaseURL(set.BaseURL)
	set.WireAPI = strings.TrimSpace(set.WireAPI)
	set.Quota = strings.TrimSpace(set.Quota)
	if set.WireAPI == "" {
		set.WireAPI = wireChat
	}
	bad := func(message string) error {
		return &llm.Error{Code: llm.CodeInvalidRequest, Message: message, Scope: llm.ScopeRequest}
	}
	if set.BaseURL == "" {
		return nil, bad("enter a base_url including its API path")
	}
	u, err := url.Parse(set.BaseURL)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return nil, bad("base_url must be an HTTP or HTTPS URL without user information, a query or a fragment")
	}
	wire, ok := wires[set.WireAPI]
	if !ok {
		return nil, bad("wire_api must be chat, responses, messages or gemini")
	}
	switch set.Quota {
	case "", quotaOpenRouter, quotaDeepSeek, quotaMoonshot, quotaSiliconFlow, quotaNone:
	default:
		return nil, bad("quota must be openrouter, deepseek, moonshot, siliconflow or none")
	}
	key := strings.TrimSpace(call.Input["api_key"])
	credential := &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: key}
	if key == "" {
		credential = &protocol.Credential{Kind: credentialNone}
	}
	redact := protocol.NewRedactor(credential)
	clean := func(e *llm.Error) error {
		e = redact.Event(llm.Event{Type: llm.EventError, Error: e}).Error
		e.Message = sdk.LoginText(e.Message)
		e.ProviderCode = sdk.LoginCode(e.ProviderCode)
		e.Raw = nil
		return e
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	list := func(base string) (*http.Response, func() bool, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/models", nil)
		if err != nil {
			return nil, func() bool { return false }, err
		}
		setKey(req, wire, key, nil)
		req.Header.Set("Accept", "application/json")
		req, sent := sdk.TrackSend(req)
		resp, err := client.Do(req)
		return resp, sent, err
	}
	resp, sent, err := list(set.BaseURL)
	if err == nil && u.Path == "" && !listsModels(resp) {
		versioned := set.BaseURL + "/" + defaultVersion(set.WireAPI)
		if other, _, err := list(versioned); err == nil {
			if listsModels(other) {
				resp.Body.Close()
				resp, set.BaseURL = other, versioned
			} else {
				other.Body.Close()
			}
		}
	}
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, clean(&llm.Error{Code: llm.CodeUnavailable, Message: unreachable(set.BaseURL, err), Retryable: !sent(), Scope: llm.ScopeEndpoint})
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound && resp.StatusCode != http.StatusMethodNotAllowed && resp.StatusCode != http.StatusNotImplemented &&
		(resp.StatusCode < 200 || resp.StatusCode > 299) {
		e := replyError(resp, "", "")
		if key == "" && (e.Status == http.StatusUnauthorized || e.Status == http.StatusForbidden) {
			e.Message = "this service needs an API key: it refused the request without one"
		}
		if e.Status >= 500 || e.Code == llm.CodeAuth || e.Code == llm.CodePermission || e.Code == llm.CodeAccountClosed {
			e.Retryable = false
		}
		return nil, clean(e)
	}
	if !listsModels(resp) {
		for _, suffix := range []string{"/chat/completions", "/messages", "/responses", "/models"} {
			if strings.HasSuffix(u.EscapedPath(), "/v1"+suffix) {
				return nil, bad("The service address looks like a request URL. Remove " + suffix + " from the end, keep /v1 and try again.")
			}
		}
	}
	grantSettings := map[string]string{"base_url": set.BaseURL, "wire_api": set.WireAPI}
	if set.Quota != "" {
		grantSettings["quota"] = set.Quota
	}
	defaults, _ := json.Marshal(grantSettings)
	return &protocol.Grant{Credential: credential, Settings: defaults, Label: serviceName(u)}, nil
}

func defaultVersion(wire string) string {
	if wire == wireGemini {
		return "v1beta"
	}
	return "v1"
}

func listsModels(resp *http.Response) bool {
	switch resp.StatusCode {
	case http.StatusNotFound, http.StatusMethodNotAllowed, http.StatusNotImplemented:
		return false
	}
	return !wirecase.IsMediaType(resp.Header.Get("Content-Type"), "text/html")
}

var serviceNames = map[string]string{
	"api.deepseek.com":                  "DeepSeek",
	"api.groq.com":                      "Groq",
	"api.mistral.ai":                    "Mistral",
	"api.moonshot.ai":                   "Moonshot",
	"api.moonshot.cn":                   "Moonshot",
	"api.openai.com":                    "OpenAI",
	"api.siliconflow.cn":                "SiliconFlow",
	"api.siliconflow.com":               "SiliconFlow",
	"api.together.xyz":                  "Together AI",
	"generativelanguage.googleapis.com": "Gemini API",
	"openrouter.ai":                     "OpenRouter",
}

func serviceName(u *url.URL) string {
	if name := serviceNames[strings.ToLower(u.Hostname())]; name != "" {
		return name
	}
	if thismachine.IsLoopback(u.Hostname()) {
		switch u.Port() {
		case "11434":
			return "Ollama"
		case "1234":
			return "LM Studio"
		}
	}
	return u.Host
}

func lease(_ context.Context, call sdk.LeaseCall) (*protocol.Credential, error) {
	if c := call.Account.Credential; c == nil || c.Kind != protocol.CredentialAPIKey {
		return nil, &llm.Error{Code: llm.CodeUnsupported, Scope: llm.ScopeCredential,
			Message: "this account has no API key to lend: add the server on the device itself"}
	}
	return sdk.LeaseKey(call.Account.Credential)
}

func unreachable(address string, err error) string {
	return fmt.Sprintf("pluxy could not reach %s: %s. Check the service address, and that the service is running", address, unreachableWhy(err))
}

func unreachableWhy(err error) string {
	var dns *net.DNSError
	var cert *tls.CertificateVerificationError
	var timeout interface{ Timeout() bool }
	var op *net.OpError
	switch {
	case errors.As(err, &dns) && dns.IsNotFound:
		return "there is no computer with that name"
	case errors.As(err, &dns):
		return "its name could not be looked up"
	case errors.Is(err, context.DeadlineExceeded), errors.As(err, &timeout) && timeout.Timeout():
		return "it did not answer in time"
	case errors.As(err, &cert):
		return "its certificate is not one pluxy can trust"
	case errors.As(err, &op) && op.Op == "dial":
		return "nothing answers at that address"
	}
	return "the connection failed"
}
