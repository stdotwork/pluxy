package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/stdotwork/pluxy/sdk"
	"github.com/stdotwork/pluxy/sdk/llm"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

type settings struct {
	Gate             string   `json:"gate"`
	FiveHourResetsAt int64    `json:"five_hour_resets_at"`
	WeeklyResetsAt   int64    `json:"weekly_resets_at"`
	ExhaustedUntil   int64    `json:"exhausted_until"`
	ExhaustedFile    string   `json:"exhausted_file"`
	GenerateLog      string   `json:"generate_log"`
	TimeoutsLog      string   `json:"timeouts_log"`
	ReportUsage      bool     `json:"report_usage"`
	FiveHourPercent  *float64 `json:"five_hour_percent"`
	WeeklyPercent    *float64 `json:"weekly_percent"`
	PaidBalance      *float64 `json:"paid_balance"`
	NoLimits         bool     `json:"no_limits"`
	NoQuota          bool     `json:"no_quota"`
	ModelGroups      []struct {
		Name     string   `json:"name"`
		Models   []string `json:"models"`
		FiveHour float64  `json:"five_hour"`
		Weekly   float64  `json:"weekly"`
	} `json:"model_groups"`
	HoldPrompt       string `json:"hold_prompt"`
	WindowStarts     bool   `json:"window_starts"`
	Plan             string `json:"plan"`
	ReplyQuota       bool   `json:"reply_quota"`
	QuotaLog         string `json:"quota_log"`
	AuthRefusedModel string `json:"auth_refused_model"`
	DownFile         string `json:"down_file"`
	ModelWindow      *struct {
		Models   []string `json:"models"`
		ResetsAt int64    `json:"resets_at"`
		Percent  float64  `json:"percent"`
	} `json:"model_window"`
}

const (
	modelAccountClosed = "account-closed"
	modelRateLimited   = "rate-limited"
	modelServerError   = "server-error"
	modelCooling       = "cooling"
)

const (
	rateLimitRetryAfter = 5 * time.Minute
	coolingRetryAfter   = 20 * time.Second
)

const (
	methodBrowser  = "browser"
	methodDevice   = "device"
	methodAPIKey   = "api_key"
	methodSettings = "settings"
)

const (
	userCode            = "TEST-1234"
	deviceDelay         = 3 * time.Second
	refusedReason       = "the test provider refused this sign-in"
	refusedKey          = "bad"
	sameUserKeyPrefix   = "same-user-"
	revokedRefreshToken = "demo-rt-9a41c07e"
)

var loginMethods = []protocol.LoginMethod{
	{Method: methodBrowser, Kind: protocol.LoginBrowser, Label: "Test browser"},
	{Method: methodDevice, Kind: protocol.LoginDevice, Label: "Test device"},
	{Method: methodSettings, Kind: protocol.LoginAPIKey, Label: "Test settings",
		Inputs: []protocol.LoginInput{{Name: "settings", Label: "Settings", Optional: true}}},
	{Method: methodAPIKey, Kind: protocol.LoginAPIKey, Label: "Test API key",
		Inputs: []protocol.LoginInput{{Name: "api_key", Label: "API key", Secret: true}, {Name: "label", Label: "Label", Optional: true}}},
}

const (
	quotaPlan         = "Test plan"
	fiveHourResetsAt  = 2_000_000_000
	weeklyResetsAt    = 2_000_086_400
	fiveHourPercent   = 42
	weeklyPercent     = 7
	fiveHourWindowSec = 5 * 3600
	weeklyWindowSec   = 7 * 24 * 3600
)

const loginMarker = `{"login":1}`

func main() {
	if _, err := os.Stat("slow-start"); err == nil {
		if err := os.WriteFile("slow-started", nil, 0o644); err != nil {
			fmt.Fprintln(os.Stderr, "testext:", err)
			os.Exit(5)
		}
		for {
			if _, err := os.Stat("release-start"); err == nil {
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	if _, err := os.Stat("crash-on-start"); err == nil {
		fmt.Fprintln(os.Stderr, "testext: crash-on-start is set")
		os.Exit(3)
	}
	var m struct {
		Version string `json:"version"`
	}
	if b, err := os.ReadFile("pluxy-extension.json"); err == nil {
		_ = json.Unmarshal(b, &m)
	}
	f, err := os.OpenFile("starts", os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err == nil {
		fmt.Fprintln(f, os.Getpid())
		f.Close()
	}
	reply := fmt.Sprintf("v=%s pid=%d", m.Version, os.Getpid())
	_ = sdk.Upstream(&http.Transport{})
	var configure func(context.Context, json.RawMessage) error
	if _, err := os.Stat("serve-attach"); err == nil {
		configured.version = m.Version
		configure = configured.take
	}
	gen := func(ctx context.Context, call sdk.Call, out *sdk.Stream) error {
		if _, err := os.Stat("crash-on-call"); err == nil {
			fmt.Fprintln(os.Stderr, "testext: crash-on-call is set")
			os.Exit(4)
		}
		return generate(ctx, call, out, reply)
	}
	if _, err := os.Stat("quota-reader"); err == nil {
		gen = nil
	}
	methods, loginFile := loginFileFor(os.Getenv(protocol.EnvExtensionID))
	err = sdk.Serve(sdk.Extension{
		ID:           os.Getenv(protocol.EnvExtensionID),
		Version:      m.Version,
		Generate:     gen,
		Configure:    configure,
		Pieces:       piecesFor(os.Getenv(protocol.EnvExtensionID)),
		LoginMethods: methods,
		Login:        login,
		LoginFile:    loginFile,
		Refresh:      refresh,
		Lease:        lease,
		Models:       models,
		Check:        check,
		Quota:        quota,
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, "testext:", err)
		os.Exit(1)
	}
}

type packageSettings struct {
	mu      sync.Mutex
	last    string
	version string
	patched bool
}

func patchSettings(url, key, greeting string) error {
	if configured.patched {
		return nil
	}
	configured.patched = true
	body, _ := json.Marshal(map[string]any{"values": map[string]any{"greeting": greeting, "patch_url": nil}})
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPatch, url, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+key)
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return fmt.Errorf("changing the settings through core: %w", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("changing the settings through core: status %d", resp.StatusCode)
	}
	return nil
}

var configured packageSettings

func (p *packageSettings) take(_ context.Context, settings json.RawMessage) error {
	p.mu.Lock()
	p.last = string(settings)
	p.mu.Unlock()
	fmt.Fprintf(os.Stderr, "testext: configured %s\n", settings)
	var s struct {
		CloseAttach   string `json:"close_attach"`
		PatchURL      string `json:"patch_url"`
		PatchKey      string `json:"patch_key"`
		PatchVersion  string `json:"patch_version"`
		PatchGreeting string `json:"patch_greeting"`
	}
	_ = json.Unmarshal(settings, &s)
	if s.PatchURL != "" && s.PatchVersion == p.version {
		if err := patchSettings(s.PatchURL, s.PatchKey, s.PatchGreeting); err != nil {
			return err
		}
	}
	if s.CloseAttach == "" {
		return nil
	}
	if done, _ := os.ReadFile("attach-closed"); string(done) == s.CloseAttach {
		return nil
	}
	if err := os.WriteFile("attach-closed", []byte(s.CloseAttach), 0o644); err != nil {
		return err
	}
	return fmt.Errorf("closing the attach connection for %s", s.CloseAttach)
}

func (p *packageSettings) echo() string {
	p.mu.Lock()
	last := p.last
	p.mu.Unlock()
	var m map[string]json.RawMessage
	if json.Unmarshal([]byte(last), &m) != nil {
		return last
	}
	for k, v := range m {
		var text string
		if json.Unmarshal(v, &text) == nil && strings.HasPrefix(text, "sk-") {
			sum := sha256.Sum256([]byte(text))
			m[k], _ = json.Marshal("sha256:" + hex.EncodeToString(sum[:]))
		}
	}
	b, _ := json.Marshal(m)
	return string(b)
}

func generate(ctx context.Context, call sdk.Call, out *sdk.Stream, reply string) error {
	if call.Request.Model == "account-settings" {
		reply = string(call.Account.Settings)
	}
	if call.Request.Model == "settings-echo" {
		reply = configured.echo()
	}
	if call.Request.Model == "native-echo" {
		b, _ := json.Marshal(struct {
			Native *llm.Native `json:"native"`
			Items  []llm.Item  `json:"items"`
		}{call.Request.Native, call.Request.Items})
		reply = string(b)
	}
	if call.Request.Model == "request-echo" {
		var body []byte
		if call.Request.Native != nil {
			body = call.Request.Native.Body
		}
		b, _ := json.Marshal(struct {
			Model  string          `json:"model"`
			Suffix string          `json:"thinking_suffix"`
			Effort string          `json:"reasoning_effort"`
			Body   json.RawMessage `json:"body"`
		}{call.Request.Model, call.Request.Options.ThinkingSuffix, call.Request.Options.ReasoningEffort, body})
		reply = string(b)
	}
	if call.Request.Model == "account-proxy" {
		reply = "none"
		if call.Account.ProxyURL != "" {
			sum := sha256.Sum256([]byte(call.Account.ProxyURL))
			reply = hex.EncodeToString(sum[:])
		}
	}
	if call.Request.Model == "account-headers" {
		var lines []string
		for _, name := range slices.Sorted(maps.Keys(call.Account.Headers)) {
			sum := sha256.Sum256([]byte(call.Account.Headers[name]))
			lines = append(lines, name+"="+hex.EncodeToString(sum[:]))
		}
		reply = "none"
		if len(lines) > 0 {
			reply = strings.Join(lines, ",")
		}
	}
	if call.Request.Model == modelCooling {
		return &llm.Error{Code: llm.CodeQuota, Message: "the test provider's usage window is used up", Status: http.StatusTooManyRequests,
			Retryable: true, Scope: llm.ScopeCredential, RetryAfterMS: coolingRetryAfter.Milliseconds()}
	}
	s := readSettings(call.Account.Settings)
	if s.GenerateLog != "" {
		f, err := os.OpenFile(s.GenerateLog, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
		if err != nil {
			return err
		}
		fmt.Fprintln(f, call.Account.ID)
		f.Close()
	}
	if s.TimeoutsLog != "" {
		f, err := os.OpenFile(s.TimeoutsLog, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
		if err != nil {
			return err
		}
		header := "none"
		if t := call.Account.Timeouts; t != nil && t.HeaderMS != nil {
			header = strconv.FormatInt(*t.HeaderMS, 10)
		}
		fmt.Fprintf(f, "%s:%s\n", call.Account.ID, header)
		f.Close()
	}
	if s.ReplyQuota {
		out.Quota(replyQuota(call.Account.ID, s))
	}
	if left := time.Until(time.Unix(s.ExhaustedUntil, 0)); left > 0 {
		return &llm.Error{Code: llm.CodeQuota, Message: "the test provider's usage window is used up", Status: http.StatusTooManyRequests,
			Retryable: true, Scope: llm.ScopeCredential, RetryAfterMS: left.Milliseconds()}
	}
	if _, err := os.Stat(s.DownFile); s.DownFile != "" && err == nil {
		return &llm.Error{Code: llm.CodeUpstream, Message: "the test provider is down", Status: http.StatusServiceUnavailable,
			Retryable: true, Scope: llm.ScopeEndpoint}
	}
	if s.AuthRefusedModel != "" && call.Request.Model == s.AuthRefusedModel {
		return &llm.Error{Code: llm.CodeAuth, Message: "the test provider refused this key", Status: http.StatusUnauthorized,
			Retryable: true, Scope: llm.ScopeCredential}
	}
	switch call.Request.Model {
	case modelAccountClosed:
		return &llm.Error{Code: llm.CodeAccountClosed, Message: "the test provider closed this account", Status: http.StatusForbidden,
			Retryable: true, Scope: llm.ScopeCredential}
	case modelRateLimited:
		return &llm.Error{Code: llm.CodeRateLimit, Message: "the test provider rate limited this model", Status: http.StatusTooManyRequests,
			Retryable: true, Scope: llm.ScopeModel, RetryAfterMS: rateLimitRetryAfter.Milliseconds()}
	case modelServerError:
		return &llm.Error{Code: llm.CodeUpstream, Message: "the test provider failed this request", Status: http.StatusInternalServerError,
			Scope: llm.ScopeRequest}
	case "silent":
		<-ctx.Done()
		return ctx.Err()
	case "gated-start":
		if err := waitGate(ctx, s.Gate); err != nil {
			return err
		}
	}
	if err := out.Start(llm.ResponseInfo{ID: "testext-" + strconv.Itoa(os.Getpid()), Model: call.Request.Model}); err != nil {
		return err
	}
	item, err := out.StartItem(llm.ItemStart{Kind: llm.ItemMessage})
	if err != nil {
		return err
	}
	if err := out.Text(item, reply); err != nil {
		return err
	}
	switch call.Request.Model {
	case "crash":
		os.Exit(2)
	case "oversize":
		_, err := out.StartItem(llm.ItemStart{Kind: llm.ItemToolCall, CallID: "c", Name: strings.Repeat("a", protocol.MaxFrame)})
		return err
	case "bigtext":
		if err := out.Text(item, strings.Repeat("a", protocol.MaxFrame)); err != nil {
			return err
		}
	case "stall":
		<-ctx.Done()
		return ctx.Err()
	case "gated":
		if err := waitGate(ctx, s.Gate); err != nil {
			return err
		}
	}
	if s.HoldPrompt != "" && call.Request.Stream && requestHasPrefix(call.Request, s.HoldPrompt) {
		ticker := time.NewTicker(time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-ticker.C:
				if err := out.Text(item, " ."); err != nil {
					return err
				}
			}
		}
	}
	if err := out.Text(item, " done"); err != nil {
		return err
	}
	if err := out.EndItem(item); err != nil {
		return err
	}
	var usage *llm.Usage
	if s.ReportUsage {
		usage = reportedUsage(call.Request)
	}
	return out.Finish(llm.Finish{Reason: llm.FinishStop, RawReason: "stop"}, usage)
}

func requestHasPrefix(req llm.Request, prefix string) bool {
	for _, it := range req.Items {
		for _, p := range it.Content {
			if p.Type == llm.PartText {
				return strings.HasPrefix(p.Text, prefix)
			}
		}
	}
	return false
}

func reportedUsage(req llm.Request) *llm.Usage {
	body, _ := json.Marshal(req.Items)
	in, out := int64(len(body)/4+1), int64(16)
	if m := req.Options.MaxOutputTokens; m != nil && *m > 0 {
		out = int64(*m)
	}
	u := &llm.Usage{InputTokens: &in, OutputTokens: &out}
	if (in+out)%3 == 0 {
		cached := in / 3
		u.CachedInputTokens = &cached
	}
	for _, big := range []string{"large", "pro", "sonnet"} {
		if strings.Contains(req.Model, big) {
			reasoning := out / 5
			u.ReasoningTokens = &reasoning
			break
		}
	}
	return u
}

func login(ctx context.Context, call sdk.LoginCall, s *sdk.LoginSession) (*protocol.Grant, error) {
	switch call.Method {
	case methodBrowser:
		for prompt := "Open the link, sign in and paste the address the browser ends on."; ; {
			if err := s.Prompt(protocol.Prompt{Kind: protocol.PromptBrowser, URL: "https://login.example.test/authorize", ExpiresIn: 900,
				Message: prompt, Inputs: []protocol.LoginInput{{Name: "redirect_url", Label: "Address the browser ended on"}}}); err != nil {
				return nil, err
			}
			in, err := s.Input(ctx)
			if err != nil {
				return nil, err
			}
			var code string
			if u, err := url.Parse(strings.TrimSpace(in["redirect_url"])); err == nil {
				code = u.Query().Get("code")
			}
			switch code {
			case "ok":
				return grant(call.Account.ID, oauthCredential("fake-refresh-token")), nil
			case "revoked":
				c := oauthCredential(revokedRefreshToken)
				c.ExpiresAt = time.Now().Add(-time.Minute).Unix()
				return grant(call.Account.ID, c), nil
			case "bad":
				return nil, &llm.Error{Code: llm.CodeAuth, Message: refusedReason}
			}
			prompt = "That address holds no sign-in code; sign in and paste the whole address the browser ended on."
		}
	case methodDevice:
		if err := s.Prompt(protocol.Prompt{Kind: protocol.PromptDevice, UserCode: userCode, VerificationURI: "https://login.example.test/device",
			ExpiresIn: 900, Message: "Open the link and enter the code."}); err != nil {
			return nil, err
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(deviceDelay):
		}
		return grant(call.Account.ID, oauthCredential("fake-refresh-token")), nil
	case methodSettings:
		var g protocol.Grant
		fields := map[string]any{"credential": map[string]string{"kind": "api_key", "api_key": "testext-made-up-key"}}
		if settings := call.Input["settings"]; settings != "" {
			fields["settings"] = json.RawMessage(settings)
		}
		raw, _ := json.Marshal(fields)
		err := json.Unmarshal(raw, &g)
		return &g, err
	case methodAPIKey:
		key := call.Input["api_key"]
		if key == refusedKey {
			return nil, &llm.Error{Code: llm.CodeAuth, Message: "the test provider refused this key", Status: http.StatusUnauthorized, Scope: llm.ScopeCredential}
		}
		g := grant(call.Account.ID, &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: key, Data: json.RawMessage(loginMarker)})
		if strings.HasPrefix(key, sameUserKeyPrefix) {
			g.Identity = map[string]string{"subject": sameUserKeyPrefix + "user"}
		}
		if label := call.Input["label"]; label != "" {
			g.Label = label
		}
		return g, nil
	}
	return nil, &llm.Error{Code: llm.CodeUnsupported, Message: "unknown login method " + call.Method, Scope: llm.ScopeRequest}
}

func grant(account string, cred *protocol.Credential) *protocol.Grant {
	return &protocol.Grant{Credential: cred, Label: "Test account", Identity: map[string]string{"subject": account}}
}

func oauthCredential(refreshToken string) *protocol.Credential {
	return &protocol.Credential{Kind: protocol.CredentialOAuth, AccessToken: "fake-access-token", RefreshToken: refreshToken,
		ExpiresAt: time.Now().Add(time.Hour).Unix(), Data: json.RawMessage(loginMarker)}
}

func refresh(_ context.Context, call sdk.RefreshCall) (*protocol.Credential, error) {
	c := call.Account.Credential
	if c == nil || c.Kind != protocol.CredentialOAuth {
		return nil, &llm.Error{Code: llm.CodeUnsupported, Message: "only a signed-in account's credential is renewed", Scope: llm.ScopeCredential}
	}
	if c.RefreshToken == revokedRefreshToken {
		return nil, &llm.Error{Code: llm.CodeAuth, Message: "the test provider revoked this sign-in", Status: http.StatusUnauthorized, Scope: llm.ScopeCredential}
	}
	return oauthCredential(c.RefreshToken), nil
}

func lease(ctx context.Context, call sdk.LeaseCall) (*protocol.Credential, error) {
	if _, err := os.Stat("lease-fail"); err == nil {
		return nil, &llm.Error{Code: llm.CodeUnavailable, Message: "the test provider cannot make a lease now", Scope: llm.ScopeCredential}
	}
	if _, err := os.Stat("lease-hold"); err == nil {
		if err := os.WriteFile("lease-held", nil, 0o644); err != nil {
			return nil, err
		}
		for {
			if _, err := os.Stat("release-lease"); err == nil {
				break
			}
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(10 * time.Millisecond):
			}
		}
	}
	return sdk.CallOnly(call.Account.Credential, json.RawMessage(loginMarker))
}

func models(_ context.Context, call sdk.ModelsCall) (*protocol.ModelList, error) {
	if !fromLogin(call.Account.Credential) {
		return &protocol.ModelList{}, nil
	}
	return &protocol.ModelList{OwnedBy: "test", Models: []protocol.Model{{ID: "fake-model"}, {ID: modelAccountClosed}, {ID: modelRateLimited}, {ID: modelServerError}}}, nil
}

func fromLogin(c *protocol.Credential) bool {
	var d struct {
		Login int `json:"login"`
	}
	return c != nil && json.Unmarshal(c.Data, &d) == nil && d.Login == 1
}

func check(context.Context, sdk.CheckCall) (*protocol.CheckResult, error) {
	return &protocol.CheckResult{Detail: "the test provider answered"}, nil
}

func waitGate(ctx context.Context, gate string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, gate, nil)
	if err != nil {
		return err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return &llm.Error{Code: llm.CodeUpstream, Message: "gate: " + err.Error()}
	}
	resp.Body.Close()
	return nil
}

func readSettings(raw json.RawMessage) settings {
	var s settings
	_ = json.Unmarshal(raw, &s)
	if s.ExhaustedFile != "" {
		if b, err := os.ReadFile(s.ExhaustedFile); err == nil {
			s.ExhaustedUntil, _ = strconv.ParseInt(strings.TrimSpace(string(b)), 10, 64)
		}
	}
	return s
}

var replies = struct {
	sync.Mutex
	n map[string]int
}{n: map[string]int{}}

func replyQuota(account string, s settings) *protocol.Quota {
	replies.Lock()
	replies.n[account]++
	n := replies.n[account]
	replies.Unlock()
	used := float64(fiveHourPercent)
	if s.FiveHourPercent != nil {
		used = *s.FiveHourPercent
	}
	reset := int64(fiveHourResetsAt)
	if s.FiveHourResetsAt != 0 {
		reset = s.FiveHourResetsAt
	}
	used = min(100, used+float64(n))
	if s.ExhaustedUntil > time.Now().Unix() {
		used, reset = 100, s.ExhaustedUntil
	}
	return &protocol.Quota{Limits: []protocol.QuotaLimit{
		{ID: "five_hour", Label: "5-hour limit", UsedPercent: &used, ResetsAt: reset, WindowSeconds: fiveHourWindowSec},
	}}
}

func modelGroupQuota(s settings) *protocol.Quota {
	fiveHourReset, weeklyReset := int64(fiveHourResetsAt), int64(weeklyResetsAt)
	if s.FiveHourResetsAt != 0 {
		fiveHourReset = s.FiveHourResetsAt
	}
	if s.WeeklyResetsAt != 0 {
		weeklyReset = s.WeeklyResetsAt
	}
	plan := quotaPlan
	if s.Plan != "" {
		plan = s.Plan
	}
	var limits []protocol.QuotaLimit
	for _, g := range s.ModelGroups {
		id := strings.ReplaceAll(strings.ToLower(g.Name), " ", "_")
		five, weekly := g.FiveHour, g.Weekly
		limits = append(limits,
			protocol.QuotaLimit{ID: id + "_five_hour", Label: g.Name + " 5-hour limit", UsedPercent: &five, ResetsAt: fiveHourReset, WindowSeconds: fiveHourWindowSec, Models: g.Models},
			protocol.QuotaLimit{ID: id + "_weekly", Label: g.Name + " weekly limit", UsedPercent: &weekly, ResetsAt: weeklyReset, WindowSeconds: weeklyWindowSec, Models: g.Models})
	}
	return &protocol.Quota{Plan: plan, Limits: limits}
}

func quota(_ context.Context, call sdk.QuotaCall) (*protocol.Quota, error) {
	s := readSettings(call.Account.Settings)
	if s.QuotaLog != "" {
		f, err := os.OpenFile(s.QuotaLog, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
		if err != nil {
			return nil, err
		}
		fmt.Fprintln(f, call.Account.ID, time.Now().UTC().Format(time.RFC3339))
		f.Close()
	}
	if s.NoQuota {
		return nil, &llm.Error{Code: llm.CodeUnsupported, Message: "the test provider has no quota to read for this account", Scope: llm.ScopeCredential}
	}
	if len(s.ModelGroups) > 0 {
		return modelGroupQuota(s), nil
	}
	fiveHourReset := int64(fiveHourResetsAt)
	if s.FiveHourResetsAt != 0 {
		fiveHourReset = s.FiveHourResetsAt
	}
	weeklyReset := int64(weeklyResetsAt)
	if s.WeeklyResetsAt != 0 {
		weeklyReset = s.WeeklyResetsAt
	}
	pct := func(v float64) *float64 { return &v }
	plan := quotaPlan
	if s.Plan != "" {
		plan = s.Plan
	}
	if s.NoLimits {
		return &protocol.Quota{Plan: plan, Limits: []protocol.QuotaLimit{}}, nil
	}
	fiveHourUsed, weeklyUsed := float64(fiveHourPercent), float64(weeklyPercent)
	if s.FiveHourPercent != nil {
		fiveHourUsed = *s.FiveHourPercent
	}
	if s.WeeklyPercent != nil {
		weeklyUsed = *s.WeeklyPercent
	}
	if s.ExhaustedUntil > time.Now().Unix() {
		fiveHourUsed, fiveHourReset = 100, s.ExhaustedUntil
	}
	if s.WindowStarts && fiveHourReset <= time.Now().Unix() {
		fiveHourUsed, fiveHourReset = 0, 0
		if fi, err := os.Stat(s.GenerateLog); err == nil && fi.ModTime().Unix() >= s.FiveHourResetsAt {
			fiveHourUsed, fiveHourReset = 1, fi.ModTime().Unix()+fiveHourWindowSec
		}
	}
	limits := []protocol.QuotaLimit{
		{ID: "five_hour", Label: "5-hour limit", UsedPercent: pct(fiveHourUsed), ResetsAt: fiveHourReset, WindowSeconds: fiveHourWindowSec},
		{ID: "weekly", Label: "Weekly limit", UsedPercent: pct(weeklyUsed), ResetsAt: weeklyReset, WindowSeconds: weeklyWindowSec},
	}
	if w := s.ModelWindow; w != nil {
		limits = append(limits, protocol.QuotaLimit{ID: "model_weekly", Label: "Model weekly limit", UsedPercent: pct(w.Percent), ResetsAt: w.ResetsAt,
			WindowSeconds: weeklyWindowSec, Models: w.Models})
	}
	if s.PaidBalance != nil {
		limits = append(limits, protocol.QuotaLimit{ID: "credits", Label: "Credit balance", Remaining: s.PaidBalance, Unit: "credits", Paid: true})
	}
	return &protocol.Quota{Plan: plan, PlanEndsAt: 1924992000, Limits: limits}, nil
}
