package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/stdotwork/pluxy/next/bounded"
	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
	"github.com/stdotwork/pluxy/next/sdk"
)

const (
	usagePath    = "/wham/usage"
	maxUsageBody = 1 << 20
)

func quota(ctx context.Context, call sdk.QuotaCall) (*protocol.Quota, error) {
	ctx, s, a, err := accountFor(ctx, call.Account)
	if err != nil {
		return nil, err
	}
	switch {
	case a.siwc:
		return nil, &llm.Error{Code: llm.CodeUnsupported, Message: "a Sign in with ChatGPT (SIWC) account has no usage windows to report", Scope: llm.ScopeCredential}
	case !a.subscription:
		return nil, &llm.Error{Code: llm.CodeUnsupported, Message: "an API key has no ChatGPT plan to report", Scope: llm.ScopeCredential}
	}
	base := usageBase(s)
	body, u, err := readUsage(ctx, base, s, a)
	if err != nil {
		return nil, err
	}
	q := &protocol.Quota{Plan: u.PlanType, Limits: u.limits(time.Now())}
	if q.Plan == "" {
		q.Plan = a.planType
	}
	raw := map[string]json.RawMessage{"usage": body}
	if a.accountID != "" {
		if b := optionalQuotaJSON(ctx, base+"/subscriptions?account_id="+url.QueryEscape(a.accountID), s, a); b != nil {
			raw["subscriptions"] = b
			var sub struct {
				ActiveUntil json.RawMessage `json:"active_until"`
			}
			if json.Unmarshal(b, &sub) == nil {
				var n number
				_ = json.Unmarshal(sub.ActiveUntil, &n)
				if n.ok {
					q.PlanEndsAt = unixSeconds(n.v)
				} else {
					var value string
					if json.Unmarshal(sub.ActiveUntil, &value) == nil {
						if end, err := time.Parse(time.RFC3339, value); err == nil && end.Unix() > 0 {
							q.PlanEndsAt = end.Unix()
						}
					}
				}
			}
		}
	}
	if b := optionalQuotaJSON(ctx, base+resetCreditsPath, s, a); b != nil {
		raw["reset_credits"] = b
		q.Resets = resetsFrom(b)
	}
	q.PlanTier = planTiers[strings.ToLower(strings.TrimSpace(q.Plan))]
	q.Raw, _ = json.Marshal(raw)
	return q, nil
}

func usageBase(s settings) string {
	base := s.BaseURL
	if base == "" {
		base = defaultSubscriptionBaseURL
	}
	return strings.TrimSuffix(strings.TrimRight(base, "/"), "/codex")
}

func readUsage(ctx context.Context, base string, s settings, a account) ([]byte, usagePayload, error) {
	var u usagePayload
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+usagePath, nil)
	if err != nil {
		return nil, u, &llm.Error{Code: llm.CodeInvalidRequest, Message: "bad base_url: " + err.Error(), Scope: llm.ScopeCredential}
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Authorization", "Bearer "+a.token)
	setIdentity(req.Header, nil, s, a)
	resp, err := client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, u, ctx.Err()
		}
		return nil, u, &llm.Error{Code: llm.CodeUnavailable, Message: "upstream unreachable: " + err.Error(), Scope: llm.ScopeEndpoint, Retryable: true}
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		e := replyError(resp, "", false)
		if e.Code == llm.CodeNotFound {
			e.Scope = llm.ScopeEndpoint
		}
		return nil, u, e
	}
	body, err := bounded.ReadAll(resp.Body, maxUsageBody)
	if errors.Is(err, bounded.ErrTooLarge) {
		return nil, u, &llm.Error{Code: llm.CodeUpstream, Message: fmt.Sprintf("the usage reply is larger than %d MiB", maxUsageBody>>20), Scope: llm.ScopeEndpoint, Status: resp.StatusCode}
	}
	if err != nil {
		if ctx.Err() != nil {
			return nil, u, ctx.Err()
		}
		return nil, u, &llm.Error{Code: llm.CodeUnavailable, Message: "reading the usage reply: " + err.Error(), Scope: llm.ScopeEndpoint, Retryable: true}
	}
	if err := json.Unmarshal(body, &u); err != nil {
		return nil, u, &llm.Error{Code: llm.CodeUpstream, Message: "the usage reply is not valid JSON", Scope: llm.ScopeEndpoint, Status: resp.StatusCode}
	}
	return body, u, nil
}

func optionalQuotaJSON(ctx context.Context, endpoint string, s settings, a account) json.RawMessage {
	if ctx.Err() != nil {
		return nil
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Authorization", "Bearer "+a.token)
	setIdentity(req.Header, nil, s, a)
	resp, err := client.Do(req)
	if err != nil {
		return nil
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return nil
	}
	body, err := bounded.ReadAll(resp.Body, maxUsageBody)
	if err != nil {
		return nil
	}
	var object map[string]json.RawMessage
	if json.Unmarshal(body, &object) != nil || object == nil {
		return nil
	}
	return body
}

var planTiers = map[string]string{
	"free": "free", "guest": "free", "free_workspace": "free",
	"go": "8", "plus": "20", "prolite": "100", "pro": "200", "promax": "500",
	"team": "30", "business": "30",
}

type usagePayload struct {
	PlanType            string         `json:"plan_type"`
	RateLimit           *rateLimit     `json:"rate_limit"`
	CodeReviewRateLimit *rateLimit     `json:"code_review_rate_limit"`
	Additional          []extraRate    `json:"additional_rate_limits"`
	Credits             *creditBalance `json:"credits"`
	SpendControl        *struct {
		Reached         bool        `json:"reached"`
		IndividualLimit *spendLimit `json:"individual_limit"`
	} `json:"spend_control"`
	fromReply bool
}

type creditBalance struct {
	Balance             number `json:"balance"`
	Unlimited           bool   `json:"unlimited"`
	HasCredits          *bool  `json:"has_credits"`
	OverageLimitReached bool   `json:"overage_limit_reached"`
}

type spendLimit struct {
	Unit              *string `json:"unit"`
	Limit             number  `json:"limit"`
	Used              number  `json:"used"`
	Remaining         number  `json:"remaining"`
	UsedPercent       number  `json:"used_percent"`
	ResetAt           number  `json:"reset_at"`
	ResetAfterSeconds number  `json:"reset_after_seconds"`
}

type extraRate struct {
	LimitName      string     `json:"limit_name"`
	MeteredFeature string     `json:"metered_feature"`
	RateLimit      *rateLimit `json:"rate_limit"`
	NormalModel    string     `json:"normal_model_slug"`
}

type rateLimit struct {
	Allowed         *bool        `json:"allowed"`
	LimitReached    bool         `json:"limit_reached"`
	PrimaryWindow   *usageWindow `json:"primary_window"`
	SecondaryWindow *usageWindow `json:"secondary_window"`
}

type usageWindow struct {
	UsedPercent        number `json:"used_percent"`
	ResetAt            number `json:"reset_at"`
	ResetAfterSeconds  number `json:"reset_after_seconds"`
	LimitWindowSeconds number `json:"limit_window_seconds"`
}

// number is a JSON number or a string holding one, as the usage endpoint gives its amounts; ok is
// false for anything else.
type number struct {
	v  float64
	ok bool
}

func (n *number) UnmarshalJSON(b []byte) error {
	*n = number{}
	var s string
	if len(b) > 0 && b[0] == '"' {
		if json.Unmarshal(b, &s) != nil {
			return nil
		}
	} else {
		s = string(b)
	}
	v, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
	if err == nil && !math.IsNaN(v) && !math.IsInf(v, 0) {
		*n = number{v, true}
	}
	return nil
}

const (
	fiveHourSeconds = 5 * 60 * 60
	weekSeconds     = 7 * 24 * 60 * 60
	minMonthSeconds = 28 * 24 * 60 * 60
	maxMonthSeconds = 31 * 24 * 60 * 60
)

func (w *usageWindow) seconds() (int64, bool) {
	if w == nil || !w.LimitWindowSeconds.ok {
		return 0, false
	}
	return int64(w.LimitWindowSeconds.v), true
}

func (w *usageWindow) monthly() bool {
	s, ok := w.seconds()
	return ok && s >= minMonthSeconds && s <= maxMonthSeconds
}

func (r *rateLimit) classify() (five, long *usageWindow) {
	for _, w := range []*usageWindow{r.PrimaryWindow, r.SecondaryWindow} {
		s, _ := w.seconds()
		switch {
		case w == nil:
		case s == fiveHourSeconds && five == nil:
			five = w
		case (s == weekSeconds || w.monthly()) && long == nil:
			long = w
		}
	}
	if five == nil && r.PrimaryWindow != nil && r.PrimaryWindow != long {
		five = r.PrimaryWindow
	}
	if long == nil && r.SecondaryWindow != nil && r.SecondaryWindow != five {
		long = r.SecondaryWindow
	}
	return five, long
}

var notID = regexp.MustCompile(`[^a-z0-9]+`)

func (u *usagePayload) limits(now time.Time) []protocol.QuotaLimit {
	out := []protocol.QuotaLimit{}
	seen := map[string]bool{}
	group := func(r *rateLimit, prefix string, labels [3]string, feature bool, models []string) {
		if r == nil {
			return
		}
		reached := r.LimitReached || (r.Allowed != nil && !*r.Allowed)
		five, long := r.classify()
		longID, longLabel := "weekly", labels[1]
		if long.monthly() {
			longID, longLabel = "monthly", labels[2]
		}
		for _, c := range []struct {
			id, label string
			w         *usageWindow
		}{{"five_hour", labels[0], five}, {longID, longLabel, long}} {
			if c.w == nil {
				continue
			}
			id := prefix + c.id
			for n := 2; seen[id]; n++ {
				id = prefix + c.id + "_" + strconv.Itoa(n)
			}
			seen[id] = true
			l := c.w.limit(id, c.label, reached, now)
			l.Feature, l.Models = feature, models
			out = append(out, l)
		}
	}
	group(u.RateLimit, "", [3]string{"5-hour limit", "Weekly limit", "Monthly limit"}, false, nil)
	group(u.CodeReviewRateLimit, "code_review_", [3]string{"Code review 5-hour limit", "Code review weekly limit", "Code review monthly limit"}, true, nil)
	for i, x := range u.Additional {
		name := strings.TrimSpace(x.LimitName)
		if name == "" {
			name = strings.TrimSpace(x.MeteredFeature)
		}
		prefix := strings.Trim(notID.ReplaceAllString(strings.ToLower(name), "_"), "_")
		if prefix == "" {
			prefix = "additional_" + strconv.Itoa(i+1)
		}
		if name == "" {
			name = "Additional"
		}
		var models []string
		if slug := strings.TrimSpace(x.NormalModel); slug != "" {
			models = []string{slug}
		} else {
			models = modelsNamed(name, strings.TrimSpace(x.LimitName) != "")
		}
		group(x.RateLimit, prefix+"_", [3]string{name + " 5-hour limit", name + " weekly limit", name + " monthly limit"}, len(models) == 0, models)
	}
	if l, ok := u.Credits.limit(u.fromReply); ok {
		out = append(out, l)
	}
	if c := u.SpendControl; c != nil && c.IndividualLimit != nil {
		if l, ok := c.IndividualLimit.limit(now); ok {
			if c.Reached {
				full := 100.0
				l.UsedPercent, l.Note = &full, "The spend limit is reached."
			}
			out = append(out, l)
		}
	}
	return out
}

func (c *creditBalance) limit(fromReply bool) (protocol.QuotaLimit, bool) {
	l := protocol.QuotaLimit{ID: "credits", Label: "Credit balance", Unit: "credits", Paid: true}
	switch {
	case c == nil:
		return l, false
	case c.OverageLimitReached:
		full := 100.0
		l.UsedPercent, l.Note = &full, "The credit overage limit is reached."
		if c.Balance.ok && c.Balance.v >= 0 {
			l.Remaining = &c.Balance.v
		}
	case c.HasCredits != nil && !*c.HasCredits:
		if !fromReply {
			return l, false
		}
		none := 0.0
		l.Remaining = &none
	case c.Unlimited:
		l.Unlimited = true
	case c.Balance.ok && c.Balance.v >= 0:
		l.Remaining = &c.Balance.v
	case c.HasCredits != nil:
		l.Unlimited, l.Note = true, "Credits are available; Codex did not give the balance."
	default:
		return l, false
	}
	return l, true
}

func (s *spendLimit) limit(now time.Time) (protocol.QuotaLimit, bool) {
	l := protocol.QuotaLimit{ID: "spend_limit", Label: "Spend limit", Unit: "credits", Paid: true}
	if s.Unit != nil {
		switch *s.Unit {
		case "credit":
		case "usd":
			l.Unit = "usd"
		default:
			return l, false
		}
	}
	amount := func(n number) *float64 {
		if !n.ok || n.v < 0 {
			return nil
		}
		return &n.v
	}
	l.Used, l.Limit, l.Remaining = amount(s.Used), amount(s.Limit), amount(s.Remaining)
	if s.UsedPercent.ok {
		p := sdk.ClampPercent(s.UsedPercent.v)
		l.UsedPercent = &p
	}
	l.ResetsAt = resetTime(s.ResetAt, s.ResetAfterSeconds, now)
	return l, true
}

func resetTime(at, after number, now time.Time) int64 {
	switch {
	case at.ok:
		return unixSeconds(at.v)
	case after.ok && after.v > 0:
		return now.Unix() + int64(after.v)
	}
	return 0
}

func (w *usageWindow) limit(id, label string, reached bool, now time.Time) protocol.QuotaLimit {
	l := protocol.QuotaLimit{ID: id, Label: label}
	l.ResetsAt = resetTime(w.ResetAt, w.ResetAfterSeconds, now)
	if s, ok := w.seconds(); ok && s > 0 {
		l.WindowSeconds = s
	}
	switch {
	case w.UsedPercent.ok:
		p := sdk.ClampPercent(w.UsedPercent.v)
		l.UsedPercent = &p
	case reached && l.ResetsAt > 0:
		p := 100.0
		l.UsedPercent = &p
	}
	return l
}

func unixSeconds(v float64) int64 {
	if v <= 0 {
		return 0
	}
	if v >= 1e11 {
		v /= 1000
	}
	return int64(v)
}

func modelsNamed(name string, isLimitName bool) []string {
	var out []string
	for _, list := range planModels {
		for _, m := range list {
			if (strings.EqualFold(m.ID, name) || strings.EqualFold(m.DisplayName, name)) && !slices.Contains(out, m.ID) {
				out = append(out, m.ID)
			}
		}
	}
	if len(out) == 0 && isLimitName && !strings.ContainsFunc(name, unicode.IsSpace) {
		return []string{strings.ToLower(name)}
	}
	slices.Sort(out)
	return out
}
