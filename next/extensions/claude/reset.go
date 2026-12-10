package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/stdotwork/pluxy/next/bounded"
	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
	"github.com/stdotwork/pluxy/next/sdk"
)

const (
	resetProgram = "cedar_ember"
	resetTimeout = 25 * time.Second
)

var grantID = regexp.MustCompile(`^[a-z0-9_-]{1,40}$`)

var grantLabels = map[string]string{"session": "Five-hour reset", "weekly": "Weekly reset", "full": "Full reset"}

type resetGrant struct {
	ID                string   `json:"id"`
	Label             string   `json:"label"`
	Type              string   `json:"type"`
	ResetsLeft        number   `json:"resets_left"`
	StartsAt          string   `json:"starts_at"`
	EndsAt            string   `json:"ends_at"`
	Clears            []string `json:"clears"`
	Paused            bool     `json:"paused"`
	UsableNow         bool     `json:"usable_now"`
	UseRequiresLimit  bool     `json:"use_requires_limit"`
	UnavailableReason string   `json:"unavailable_reason"`
}

type resetProgramBlock struct {
	Eligible         bool              `json:"eligible"`
	IneligibleReason string            `json:"ineligible_reason"`
	AtLimit          *bool             `json:"at_limit"`
	CooldownUntil    string            `json:"cooldown_until"`
	Grants           []json.RawMessage `json:"grants"`
}

const setupTokenReason = "a setup token cannot use resets: sign in to the account instead"

func resetsFrom(raw json.RawMessage, now time.Time, setupToken bool) []protocol.QuotaReset {
	var b resetProgramBlock
	if json.Unmarshal(raw, &b) != nil {
		return nil
	}
	cooldown := parseTime(b.CooldownUntil)
	var out []protocol.QuotaReset
	for _, one := range b.Grants {
		if len(out) == protocol.MaxQuotaResets {
			break
		}
		var g resetGrant
		if json.Unmarshal(one, &g) != nil || !grantID.MatchString(g.ID) || !g.ResetsLeft.ok || g.ResetsLeft.v < 1 {
			continue
		}
		label := sdk.UpstreamText(g.Label)
		if label == "" {
			label = grantLabels[g.Type]
		}
		if label == "" {
			label = "Reset"
		}
		starts, ends := parseTime(g.StartsAt), parseTime(g.EndsAt)
		r := protocol.QuotaReset{ID: g.ID, Label: label, Left: int(g.ResetsLeft.v), ExpiresAt: ends, Clears: clearedLimits(g.Clears)}
		r.Reason = unusableReason(b, g, starts, ends, cooldown, now.Unix())
		if setupToken && r.Reason == "" {
			r.Reason = setupTokenReason
		}
		r.Usable = r.Reason == ""
		out = append(out, r)
	}
	return out
}

func unusableReason(b resetProgramBlock, g resetGrant, starts, ends, cooldown, now int64) string {
	waiting := func() string {
		if cooldown > now {
			return "cooling down until " + time.Unix(cooldown, 0).UTC().Format(time.RFC3339)
		}
		return "cooling down"
	}
	needsLimit := g.UseRequiresLimit && b.AtLimit != nil && !*b.AtLimit
	switch {
	case !b.Eligible:
		if why := sdk.UpstreamText(strings.ReplaceAll(b.IneligibleReason, "_", " ")); why != "" {
			return "not eligible: " + why
		}
		return "not eligible"
	case g.Paused:
		return "paused"
	case g.UnavailableReason == "cooldown":
		return waiting()
	case g.UnavailableReason == "needs_limit" || needsLimit:
		return "only once a limit is reached"
	case strings.HasPrefix(g.UnavailableReason, "blocked_"):
		return "blocked by another limit"
	case g.UnavailableReason != "" && g.UnavailableReason != "unavailable":
		return sdk.UpstreamText(strings.ReplaceAll(g.UnavailableReason, "_", " "))
	case starts > now:
		return "not started yet"
	case ends > 0 && ends <= now:
		return "expired"
	case cooldown > now:
		return waiting()
	case !g.UsableNow:
		return "not available now"
	}
	return ""
}

func clearedLimits(windows []string) []string {
	var out []string
	for _, w := range windows {
		id := w
		for _, known := range usageWindows {
			if known.key == w {
				id = known.id
			}
		}
		if id != "" {
			out = append(out, id)
		}
	}
	return out
}

var resetOutcomes = map[string]string{
	"reset":        protocol.ResetUsed,
	"already_used": protocol.ResetAlreadyUsed,
	"not_limited":  protocol.ResetNotNeeded,
	"cooldown":     protocol.ResetUnavailable,
	"ineligible":   protocol.ResetUnavailable,
	"unavailable":  protocol.ResetUnavailable,
}

func useReset(ctx context.Context, call sdk.UseResetCall) (protocol.ResetResult, error) {
	s, err := accountSettings(call.Account)
	if err != nil {
		return protocol.ResetResult{}, err
	}
	if !hasPlan(call.Account.Credential) {
		return protocol.ResetResult{}, &llm.Error{Code: llm.CodeUnsupported, Message: "an API key has no subscription plan to reset", Scope: llm.ScopeCredential}
	}
	if isSetupToken(call.Account.Credential) {
		return protocol.ResetResult{}, &llm.Error{Code: llm.CodeUnsupported, Message: setupTokenReason, Scope: llm.ScopeCredential}
	}
	ctx, cancel := context.WithTimeout(ctx, resetTimeout)
	defer cancel()
	profile, err := getJSON(ctx, call.Account.Credential, s.BaseURL+profilePath)
	if err != nil {
		return protocol.ResetResult{}, err
	}
	var p struct {
		Organization struct {
			UUID string `json:"uuid"`
		} `json:"organization"`
	}
	_ = json.Unmarshal(profile, &p)
	org := strings.TrimSpace(p.Organization.UUID)
	if org == "" {
		return protocol.ResetResult{}, &llm.Error{Code: llm.CodeUnsupported, Message: "the account's profile names no organization to reset", Scope: llm.ScopeCredential}
	}
	payload, _ := json.Marshal(map[string]string{"program": resetProgram, "grant_id": call.Reset.ID, "request_id": call.Reset.RequestID})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.BaseURL+"/api/organizations/"+url.PathEscape(org)+"/reset_rate_limits", bytes.NewReader(payload))
	if err != nil {
		return protocol.ResetResult{}, &llm.Error{Code: llm.CodeInvalidRequest, Message: "bad base_url: " + err.Error(), Scope: llm.ScopeCredential}
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Anthropic-Version", anthropicVersion)
	if req, err = authorize(req, call.Account.Credential); err != nil {
		return protocol.ResetResult{}, err
	}
	resp, err := client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return protocol.ResetResult{}, ctx.Err()
		}
		return protocol.ResetResult{}, &llm.Error{Code: llm.CodeUnavailable, Message: "upstream unreachable: " + err.Error(), Scope: llm.ScopeEndpoint}
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		e := upstreamError(resp, "", false)
		e.Retryable = false
		return protocol.ResetResult{}, e
	}
	body, err := bounded.ReadAll(resp.Body, maxQuotaBody)
	if errors.Is(err, bounded.ErrTooLarge) {
		return protocol.ResetResult{}, &llm.Error{Code: llm.CodeUpstream, Message: "the reset reply is too large", Scope: llm.ScopeEndpoint, Status: resp.StatusCode}
	}
	if err != nil {
		if ctx.Err() != nil {
			return protocol.ResetResult{}, ctx.Err()
		}
		return protocol.ResetResult{}, &llm.Error{Code: llm.CodeUnavailable, Message: "reading the reset reply: " + err.Error(), Scope: llm.ScopeEndpoint}
	}
	var reply struct {
		Result     string   `json:"result"`
		Reason     string   `json:"reason"`
		ResetsLeft number   `json:"resets_left"`
		Cleared    []string `json:"cleared"`
	}
	if json.Unmarshal(body, &reply) != nil {
		return protocol.ResetResult{}, &llm.Error{Code: llm.CodeUpstream, Message: "the reset reply is not valid JSON", Scope: llm.ScopeEndpoint, Status: resp.StatusCode}
	}
	outcome, known := resetOutcomes[reply.Result]
	if !known {
		return protocol.ResetResult{}, &llm.Error{Code: llm.CodeUpstream, Message: fmt.Sprintf("the reset reply has an unknown result %q", sdk.UpstreamText(reply.Result)), Scope: llm.ScopeEndpoint, Status: resp.StatusCode}
	}
	res := protocol.ResetResult{Outcome: outcome}
	switch {
	case outcome == protocol.ResetUnavailable:
		res.Message = sdk.UpstreamText(reply.Reason)
		if res.Message == "" {
			res.Message = strings.ReplaceAll(reply.Result, "_", " ")
		}
	case outcome == protocol.ResetUsed && reply.ResetsLeft.ok:
		res.Message = fmt.Sprintf("resets left: %d", int(reply.ResetsLeft.v))
	case outcome == protocol.ResetUsed && len(reply.Cleared) > 0:
		res.Message = "cleared " + sdk.UpstreamText(strings.Join(clearedLimits(reply.Cleared), ", "))
	}
	return res, nil
}
