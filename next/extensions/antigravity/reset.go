package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/stdotwork/pluxy/next/protocol"
	"github.com/stdotwork/pluxy/next/sdk"
)

const (
	otherHostReason    = "listed by a fallback server; try again once the main one answers"
	defaultResetLabel  = "Quota reset"
	notAvailableReason = "not available now"
)

var ineligiblePrefixes = []string{"BANKED_QUOTA_RESET_INELIGIBLE_REASON_", "QUOTA_SUMMARY_BANKED_RESET_INELIGIBLE_REASON_"}

type bankedReset struct {
	ResetID           string       `json:"resetId"`
	ResetID2          string       `json:"reset_id"`
	DisplayLabel      string       `json:"displayLabel"`
	DisplayLabel2     string       `json:"display_label"`
	ExpireTime        string       `json:"expireTime"`
	ExpireTime2       string       `json:"expire_time"`
	Claimable         *bool        `json:"claimable"`
	IneligibleReason  string       `json:"ineligibleReason"`
	IneligibleReason2 string       `json:"ineligible_reason"`
	RemainingCount    *json.Number `json:"remainingCount"`
	RemainingCount2   *json.Number `json:"remaining_count"`
	BucketIDs         []string     `json:"bucketIds"`
	BucketIDs2        []string     `json:"bucket_ids"`
}

func (qs *quotaSummary) resets(buckets map[string][]string, now time.Time) []protocol.QuotaReset {
	raw := qs.BankedResets
	if len(raw) == 0 {
		raw = qs.BankedResets2
	}
	var items []json.RawMessage
	if json.Unmarshal(raw, &items) != nil {
		return nil
	}
	var out []protocol.QuotaReset
	seen := map[string]bool{}
	for _, item := range items {
		if len(out) == protocol.MaxQuotaResets {
			break
		}
		var b bankedReset
		if json.Unmarshal(item, &b) != nil {
			continue
		}
		r, ok := b.reset(buckets, now)
		if !ok || seen[r.ID] {
			continue
		}
		seen[r.ID] = true
		out = append(out, r)
	}
	return out
}

func (b bankedReset) reset(buckets map[string][]string, now time.Time) (protocol.QuotaReset, bool) {
	id := sdk.FirstNonBlank(b.ResetID, b.ResetID2)
	if id == "" || len(id) > protocol.MaxResetIDBytes {
		return protocol.QuotaReset{}, false
	}
	r := protocol.QuotaReset{ID: id, Label: sdk.UpstreamText(sdk.FirstNonBlank(b.DisplayLabel, b.DisplayLabel2))}
	if r.Label == "" {
		r.Label = defaultResetLabel
	}
	count := b.RemainingCount
	if count == nil {
		count = b.RemainingCount2
	}
	if count != nil {
		n, err := count.Float64()
		if err != nil || n < 1 {
			return protocol.QuotaReset{}, false
		}
		r.Left = int(min(n, 1<<30))
	}
	if t, err := time.Parse(time.RFC3339Nano, sdk.FirstNonBlank(b.ExpireTime, b.ExpireTime2)); err == nil {
		if !t.After(now) {
			return protocol.QuotaReset{}, false
		}
		if t.Unix() > 0 {
			r.ExpiresAt = t.Unix()
		}
	}
	r.Usable = b.Claimable != nil && *b.Claimable
	if !r.Usable {
		r.Reason = ineligibleReason(sdk.FirstNonBlank(b.IneligibleReason, b.IneligibleReason2))
	}
	ids := b.BucketIDs
	if len(ids) == 0 {
		ids = b.BucketIDs2
	}
	for _, bucket := range ids {
		bucket = strings.TrimSpace(bucket)
		if bucket == "" {
			continue
		}
		for _, l := range buckets[bucket] {
			if !slices.Contains(r.Clears, l) {
				r.Clears = append(r.Clears, l)
			}
		}
	}
	return r, true
}

func ineligibleReason(enum string) string {
	word := strings.ToUpper(enum)
	for _, p := range ineligiblePrefixes {
		word = strings.TrimPrefix(word, p)
	}
	switch word {
	case "", "UNSPECIFIED":
		return notAvailableReason
	case "USAGE_BELOW_THRESHOLD":
		return "only once more of the limit is used"
	case "PLAN_MANAGER_ONLY":
		return "only the plan's manager can use it"
	}
	return sdk.UpstreamText(strings.ToLower(strings.ReplaceAll(word, "_", " ")))
}

func useReset(ctx context.Context, call sdk.UseResetCall) (protocol.ResetResult, error) {
	s, c, project, err := cloudAccount(call.Account, "only an Antigravity login has banked resets")
	if err != nil {
		return protocol.ResetResult{}, err
	}
	host := s.quotaHosts()[0]
	body := map[string]string{"project": project, "resetId": call.Reset.ID, "requestId": call.Reset.RequestID}
	status, reply, err := cloudCode(ctx, host+"/v1internal:claimBankedQuotaReset", c.AccessToken, http.Header{"User-Agent": {s.UserAgent}}, body)
	if err != nil {
		return protocol.ResetResult{}, neverRetried(err)
	}
	g, inBand := inBandError(reply)
	if status >= 200 && status <= 299 && !inBand && hasQuotaSummary(reply) {
		return protocol.ResetResult{Outcome: protocol.ResetUsed}, nil
	}
	if unavailableReset(&g) {
		return protocol.ResetResult{Outcome: protocol.ResetUnavailable, Message: sdk.UpstreamText(g.Error.Message, c.AccessToken)}, nil
	}
	if status >= 200 && status <= 299 {
		status = http.StatusBadGateway
		if g.Error.Code >= 400 && g.Error.Code <= 599 {
			status = g.Error.Code
		}
	}
	return protocol.ResetResult{}, neverRetried(quotaFailure(status, reply))
}

func hasQuotaSummary(body []byte) bool {
	var r map[string]json.RawMessage
	if json.Unmarshal(body, &r) != nil {
		return false
	}
	summary := r["quotaSummary"]
	if isEmptyJSON(summary) {
		summary = r["quota_summary"]
	}
	return !isEmptyJSON(summary) && strings.HasPrefix(strings.TrimSpace(string(summary)), "{")
}

func inBandError(body []byte) (googleError, bool) {
	if trimmed := bytes.TrimSpace(body); len(trimmed) > 0 && trimmed[0] == '[' {
		var list []json.RawMessage
		if json.Unmarshal(trimmed, &list) == nil {
			for _, one := range list {
				if g, ok := inBandError(one); ok {
					return g, true
				}
			}
		}
		return googleError{}, false
	}
	var r struct {
		Error    json.RawMessage `json:"error"`
		Response *struct {
			Error json.RawMessage `json:"error"`
		} `json:"response"`
	}
	if json.Unmarshal(body, &r) != nil {
		return googleError{}, false
	}
	raw := r.Error
	if isEmptyJSON(raw) && r.Response != nil {
		raw = r.Response.Error
	}
	if isEmptyJSON(raw) {
		return googleError{}, false
	}
	var g googleError
	_ = json.Unmarshal([]byte(`{"error":`+string(raw)+`}`), &g)
	e := g.Error
	if e.Code == 0 && e.Message == "" && (e.Status == "" || strings.EqualFold(e.Status, "OK")) && raw[0] == '{' {
		return googleError{}, false
	}
	return g, true
}

func isEmptyJSON(raw json.RawMessage) bool {
	s := strings.TrimSpace(string(raw))
	return s == "" || s == "null" || s == "{}"
}

func unavailableReset(g *googleError) bool {
	switch strings.ToUpper(strings.TrimSpace(g.Error.Status)) {
	case "FAILED_PRECONDITION", "NOT_FOUND":
		return true
	case "":
		switch g.Error.Code {
		case http.StatusNotFound, 5, 9:
			return true
		}
	}
	return false
}

func neverRetried(err error) error {
	if e := asLLMError(err); e != nil {
		c := *e
		c.Retryable = false
		return &c
	}
	return err
}
