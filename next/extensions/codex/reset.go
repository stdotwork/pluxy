package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/stdotwork/pluxy/next/bounded"
	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
	"github.com/stdotwork/pluxy/next/sdk"
)

const (
	resetCreditsPath = "/wham/rate-limit-reset-credits"
	consumePath      = resetCreditsPath + "/consume"
	fullResetLabel   = "Full reset"
	beingUsedReason  = "being used"
)

type resetCredit struct {
	ID        string  `json:"id"`
	Status    string  `json:"status"`
	ExpiresAt *string `json:"expires_at"`
	Title     *string `json:"title"`
}

func resetsFrom(body []byte) []protocol.QuotaReset {
	var list struct {
		Credits []resetCredit `json:"credits"`
	}
	if json.Unmarshal(body, &list) != nil {
		return nil
	}
	var out []protocol.QuotaReset
	for _, c := range list.Credits {
		if len(out) == protocol.MaxQuotaResets {
			break
		}
		if c.ID == "" || c.Status != "available" && c.Status != "redeeming" {
			continue
		}
		r := protocol.QuotaReset{ID: c.ID, Label: fullResetLabel, Usable: c.Status == "available"}
		if c.Title != nil && strings.TrimSpace(*c.Title) != "" {
			r.Label = strings.TrimSpace(*c.Title)
		}
		if c.ExpiresAt != nil {
			if at, err := time.Parse(time.RFC3339, *c.ExpiresAt); err == nil && at.Unix() > 0 {
				r.ExpiresAt = at.Unix()
			}
		}
		if !r.Usable {
			r.Reason = beingUsedReason
		}
		out = append(out, r)
	}
	return out
}

var resetOutcomes = map[string]string{
	"reset":            protocol.ResetUsed,
	"already_redeemed": protocol.ResetAlreadyUsed,
	"nothing_to_reset": protocol.ResetNotNeeded,
	"no_credit":        protocol.ResetUnavailable,
}

func useReset(ctx context.Context, call sdk.UseResetCall) (protocol.ResetResult, error) {
	ctx, s, a, err := accountFor(ctx, call.Account)
	if err != nil {
		return protocol.ResetResult{}, err
	}
	switch {
	case a.siwc:
		return protocol.ResetResult{}, &llm.Error{Code: llm.CodeUnsupported, Message: "a Sign in with ChatGPT (SIWC) account has no banked resets", Scope: llm.ScopeCredential}
	case !a.subscription:
		return protocol.ResetResult{}, &llm.Error{Code: llm.CodeUnsupported, Message: "an API key has no ChatGPT plan to reset", Scope: llm.ScopeCredential}
	}
	base := s.BaseURL
	if base == "" {
		base = defaultSubscriptionBaseURL
	}
	base = strings.TrimSuffix(strings.TrimRight(base, "/"), "/codex")
	payload, _ := json.Marshal(map[string]string{"redeem_request_id": call.Reset.RequestID, "credit_id": call.Reset.ID})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+consumePath, bytes.NewReader(payload))
	if err != nil {
		return protocol.ResetResult{}, &llm.Error{Code: llm.CodeInvalidRequest, Message: "bad base_url: " + err.Error(), Scope: llm.ScopeCredential}
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+a.token)
	setIdentity(req.Header, nil, s, a)
	resp, err := client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return protocol.ResetResult{}, ctx.Err()
		}
		return protocol.ResetResult{}, &llm.Error{Code: llm.CodeUnavailable, Message: "upstream unreachable: " + err.Error(), Scope: llm.ScopeEndpoint}
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		e := statusError(resp, "", false)
		e.Retryable = false
		return protocol.ResetResult{}, e
	}
	body, err := bounded.ReadAll(resp.Body, maxUsageBody)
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
		Code         string `json:"code"`
		WindowsReset number `json:"windows_reset"`
	}
	if json.Unmarshal(body, &reply) != nil {
		return protocol.ResetResult{}, &llm.Error{Code: llm.CodeUpstream, Message: "the reset reply is not valid JSON", Scope: llm.ScopeEndpoint, Status: resp.StatusCode}
	}
	outcome, known := resetOutcomes[reply.Code]
	if !known {
		return protocol.ResetResult{}, &llm.Error{Code: llm.CodeUpstream, Message: fmt.Sprintf("the reset reply has an unknown code %q", sdk.UpstreamText(reply.Code)), Scope: llm.ScopeEndpoint, Status: resp.StatusCode}
	}
	res := protocol.ResetResult{Outcome: outcome}
	if n := int(reply.WindowsReset.v); reply.WindowsReset.ok && n > 0 {
		res.Message = fmt.Sprintf("limits reset: %d", n)
	}
	return res, nil
}
