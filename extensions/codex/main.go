package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path"
	"regexp"
	"strings"

	"github.com/stdotwork/pluxy/sdk"
	"github.com/stdotwork/pluxy/sdk/llm"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

const (
	id      = "pluxy/codex"
	version = "0.1.0"
)

func main() {
	err := sdk.Serve(sdk.Extension{
		ID:                 id,
		Version:            version,
		Generate:           generate,
		LoginMethods:       loginMethods,
		Login:              login,
		LoginFile:          loginFile,
		Refresh:            refresh,
		Lease:              lease,
		Session:            openSession,
		Models:             listModels,
		Quota:              quota,
		Check:              check,
		UseReset:           useReset,
		Endpoint:           endpoint,
		StoredResponses:    apiKeyAccount,
		EndpointFormats:    []string{"codex.models", llm.FormatCodexAlphaSearch, llm.FormatOpenAIImagesGenerations, llm.FormatOpenAIImagesEdits, llm.FormatOpenAIResponsesCompact, llm.FormatOpenAIResponsesInputTokens, llm.FormatOpenAIEmbeddings, llm.FormatOpenAIAudioSpeech, llm.FormatOpenAIAudioTranscriptions, llm.FormatOpenAIAudioTranslations, llm.FormatOpenAIREST},
		KeyEndpointFormats: openAIAPIFormats,
		ModelLists:         []string{"codex.models"},
		KeepsLiteOutput:    true,
		Catalogue:          &protocol.Catalogue{Providers: []string{"openai"}},
		Credential:         &protocol.CredentialShape{Public: []string{"account_id", "plan_type", "siwc", "client_id", "device_id", "scope", "base_url"}, KeyPrefixes: []string{"sk-svcacct-", "sk-admin-", "sk-proj-", "sk-"}},
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, "codex:", err)
		os.Exit(1)
	}
}

const (
	defaultAPIBaseURL          = "https://api.openai.com/v1"
	defaultSubscriptionBaseURL = "https://chatgpt.com/backend-api/codex"
	defaultAuthBaseURL         = "https://auth.openai.com"
)

type settings struct {
	BaseURL                         string   `json:"base_url"`
	CodexIdentity                   *bool    `json:"codex_identity"`
	ImageGenerationTool             *bool    `json:"image_generation_tool"`
	AuthBaseURL                     string   `json:"auth_base_url"`
	CallbackListen                  *bool    `json:"callback_listen"`
	Websockets                      *bool    `json:"websockets"`
	SendOnlyNewInput                bool     `json:"send_only_new_input"`
	AlphaSearch                     bool     `json:"alpha_search"`
	Images                          *bool    `json:"images"`
	SIWCIdentifier                  string   `json:"signin_with_chatgpt_identifier"`
	CodexClientVersion              string   `json:"codex_client_version"`
	ImageGenerationOffModels        []string `json:"image_generation_off_models"`
	PromptCacheRetentionPassthrough bool     `json:"prompt_cache_retention_passthrough"`
	ModelLevelCooling               bool     `json:"model_level_cooling"`
}

func (s settings) identity() bool  { return s.CodexIdentity == nil || *s.CodexIdentity }
func (s settings) imageTool() bool { return s.ImageGenerationTool == nil || *s.ImageGenerationTool }
func (s settings) imagesAPI() bool { return s.Images == nil || *s.Images }

func (s settings) imageOff(model string) bool {
	model = strings.ToLower(model)
	for _, p := range s.ImageGenerationOffModels {
		if ok, _ := path.Match(strings.ToLower(p), model); ok {
			return true
		}
	}
	return false
}

var codexVersionPattern = regexp.MustCompile(`^[0-9A-Za-z][0-9A-Za-z._+-]*$`)

func (s settings) authBase() string {
	if v := sdk.TestLoginHost(s.AuthBaseURL); v != "" {
		return v
	}
	return defaultAuthBaseURL
}

func readSettings(raw json.RawMessage) (settings, error) {
	var s settings
	if err := sdk.DecodeSettings(raw, &s); err != nil {
		return s, err
	}
	s.BaseURL = sdk.BaseURL(s.BaseURL)
	if strings.ContainsFunc(s.SIWCIdentifier, func(r rune) bool { return r < 0x20 || r == 0x7f }) {
		return s, &llm.Error{Code: llm.CodeInvalidRequest, Message: "account settings are not valid: signin_with_chatgpt_identifier holds a control character", Scope: llm.ScopeCredential}
	}
	if v := s.CodexClientVersion; v != "" && !codexVersionPattern.MatchString(v) {
		return s, &llm.Error{Code: llm.CodeInvalidRequest, Message: "account settings are not valid: codex_client_version must be a version such as 0.159.0", Scope: llm.ScopeCredential}
	}
	for _, p := range s.ImageGenerationOffModels {
		if _, err := path.Match(p, ""); err != nil {
			return s, &llm.Error{Code: llm.CodeInvalidRequest, Message: "account settings are not valid: image_generation_off_models has a malformed pattern " + fmt.Sprintf("%q", p), Scope: llm.ScopeCredential}
		}
	}
	return s, nil
}

type account struct {
	token        string
	keyAddress   string
	subscription bool
	accountID    string
	planType     string
	siwc         bool
}

func (a account) byKey() bool { return !a.subscription && !a.siwc }

type credentialData struct {
	IDToken   string  `json:"id_token,omitempty"`
	PlanType  *string `json:"plan_type,omitempty"`
	AccountID string  `json:"account_id,omitempty"`
	SIWC      bool    `json:"siwc,omitempty"`
	ClientID  string  `json:"client_id,omitempty"`
	DeviceID  string  `json:"device_id,omitempty"`
	Scope     string  `json:"scope,omitempty"`
}

func (d credentialData) plan() (plan string, signedIn bool) {
	if d.IDToken != "" {
		claims, _ := parseIDToken(d.IDToken)
		return claims.planType, true
	}
	if d.PlanType != nil {
		return *d.PlanType, true
	}
	return "", false
}

func (d credentialData) accountID() string {
	if d.AccountID != "" {
		return d.AccountID
	}
	claims, _ := parseIDToken(d.IDToken)
	return claims.accountID
}

func accountOf(c *protocol.Credential) (account, error) {
	if c != nil {
		switch {
		case c.Kind == protocol.CredentialAPIKey && c.APIKey != "":
			return account{token: c.APIKey}, nil
		case c.Kind == protocol.CredentialOAuth && c.AccessToken != "":
			var d credentialData
			if len(c.Data) > 0 {
				_ = json.Unmarshal(c.Data, &d)
			}
			plan, signedIn := d.plan()
			if d.SIWC {
				return account{token: c.AccessToken, siwc: true, planType: plan}, nil
			}
			a := account{token: c.AccessToken, subscription: true, accountID: d.accountID(), planType: strings.TrimSpace(plan)}
			if signedIn && a.planType == "" {
				a.planType = "free"
			}
			return a, nil
		}
	}
	return account{}, &llm.Error{Code: llm.CodeAuth, Message: "the account has no API key or access token; sign in again", Scope: llm.ScopeCredential}
}

func accountFor(ctx context.Context, acct protocol.Account) (context.Context, settings, account, error) {
	s, err := readSettings(acct.Settings)
	if err != nil {
		return ctx, s, account{}, err
	}
	a, err := accountOf(acct.Credential)
	if err != nil {
		return ctx, s, a, err
	}
	if acct.Credential.Kind == protocol.CredentialAPIKey {
		if a.keyAddress, err = sdk.BoundKey(acct.Credential); err != nil {
			return ctx, s, account{}, err
		}
	}
	if err := a.keyAt(baseURL(s, a)); err != nil {
		return ctx, s, account{}, err
	}
	return sdk.WithKeyAddress(ctx, a.keyAddress), s, a, nil
}

func (a account) keyAt(base string) error {
	if a.keyAddress == "" {
		return nil
	}
	u, err := url.Parse(base)
	if err != nil {
		return &llm.Error{Code: llm.CodeInvalidRequest, Message: "bad base_url: " + err.Error(), Scope: llm.ScopeCredential}
	}
	return sdk.KeyAt(u, a.keyAddress)
}

func apiKeyAccount(a protocol.Account) bool {
	return a.Credential != nil && a.Credential.Kind == protocol.CredentialAPIKey
}
