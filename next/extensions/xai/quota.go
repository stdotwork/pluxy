package main

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/stdotwork/pluxy/next/bounded"
	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
	"github.com/stdotwork/pluxy/next/sdk"
)

const quotaBodyLimit = 1 << 20

const (
	limitWeekly   = "weekly"
	limitMonthly  = "monthly_credits"
	limitOnDemand = "pay_as_you_go"
	limitPrepaid  = "prepaid"

	limitAPICredits = "api_credits"
	limitProduct    = "product_"
)

const planOfficialAPI = "xAI API"

const (
	superGrokLimitCents      = 15_000
	superGrokHeavyLimitCents = 150_000
)

func quota(ctx context.Context, call sdk.QuotaCall) (*protocol.Quota, error) {
	s, err := readSettings(call.Account.Settings)
	if err != nil {
		return nil, err
	}
	tg, err := accountTarget(s, call.Account.Credential)
	if err != nil {
		return nil, err
	}
	if !tg.login {
		return nil, &llm.Error{Code: llm.CodeUnsupported, Message: "an xAI API key has no plan to report; only a Grok login has", Scope: llm.ScopeCredential}
	}
	proxy := tg
	proxy.base, proxy.cli = proxyBase(s), true

	sent := floors.cachedClientVersion(proxy.base, s)
	credits, creditsErr := proxyGet(ctx, proxy, s, "/billing?format=credits")
	monthly, monthlyErr := proxyGet(ctx, proxy, s, "/billing")
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if versionRefused(creditsErr) || versionRefused(monthlyErr) {
		if floor := floors.reread(ctx, proxy, s); compareVersions(floor, sent) > 0 {
			if versionRefused(creditsErr) {
				credits, creditsErr = proxyGet(ctx, proxy, s, "/billing?format=credits")
			}
			if versionRefused(monthlyErr) {
				monthly, monthlyErr = proxyGet(ctx, proxy, s, "/billing")
			}
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
		}
	}
	if creditsErr != nil && monthlyErr != nil && s.OfficialAPI {
		return officialQuota(ctx, tg)
	}
	for _, e := range []*llm.Error{creditsErr, monthlyErr} {
		if e != nil && e.Code == llm.CodeAuth {
			return nil, e
		}
	}
	if creditsErr != nil && monthlyErr != nil {
		return nil, creditsErr
	}

	var primary, fallback *billing
	if creditsErr == nil {
		primary = parseBilling(credits)
	}
	if monthlyErr == nil {
		fallback = parseBilling(monthly)
	}
	q := buildQuota(primary, fallback)
	if q == nil && s.OfficialAPI {
		return officialQuota(ctx, tg)
	}
	if q == nil {
		return nil, &llm.Error{Code: llm.CodeUnsupported, Message: "xAI reports no usage for this account", Scope: llm.ScopeCredential}
	}

	raw := map[string]json.RawMessage{}
	keep := func(name string, body []byte, e *llm.Error) {
		if e == nil && json.Valid(body) {
			raw[name] = body
		}
	}
	keep("credits", credits, creditsErr)
	keep("billing", monthly, monthlyErr)

	key := call.Account.ID + "\x00" + proxy.base
	user, settingsBody, cached := plans.get(key, time.Now())
	var userErr, settingsErr *llm.Error
	if !cached {
		user, userErr = proxyGet(ctx, proxy, s, "/user?include=subscription")
		settingsBody, settingsErr = proxyGet(ctx, proxy, s, "/settings")
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if settingsErr == nil {
			floors.learn(proxy.base, settingsBody)
		}
		if userErr == nil && settingsErr == nil && call.Account.ID != "" {
			plans.put(key, user, settingsBody, time.Now())
		}
	}
	keep("user", user, userErr)
	keep("settings", settingsBody, settingsErr)
	q.Plan = planName(user, userErr, settingsBody, settingsErr)
	if q.Plan == "" {
		q.Plan = planFromAllowance(primary, fallback)
	}
	q.PlanTier = planTiers[strings.ToLower(strings.TrimSpace(q.Plan))]
	q.Raw, _ = json.Marshal(raw)
	return q, nil
}

const planReadEvery = 30 * time.Minute

type planRead struct {
	at             time.Time
	user, settings []byte
}

type planReads struct {
	mu   sync.Mutex
	read map[string]planRead
}

var plans = &planReads{read: map[string]planRead{}}

func (p *planReads) get(key string, now time.Time) (user, settings []byte, ok bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	r, ok := p.read[key]
	if !ok || now.Sub(r.at) >= planReadEvery {
		return nil, nil, false
	}
	return r.user, r.settings, true
}

func (p *planReads) put(key string, user, settings []byte, now time.Time) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for k, r := range p.read {
		if now.Sub(r.at) >= planReadEvery {
			delete(p.read, k)
		}
	}
	p.read[key] = planRead{at: now, user: user, settings: settings}
}

var planTiers = map[string]string{
	"free":      "free",
	"supergrok": "30",
	"api key":   "api",
	"xai api":   "api",
}

func proxyGet(ctx context.Context, tg target, s settings, path string) ([]byte, *llm.Error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, tg.base+path, nil)
	if err != nil {
		return nil, &llm.Error{Code: llm.CodeInvalidRequest, Message: "bad base_url: " + err.Error(), Scope: llm.ScopeCredential}
	}
	req.Header.Set("Authorization", "Bearer "+tg.token)
	req.Header.Set("Accept", "application/json")
	setCLIIdentity(req, floors.cachedClientVersion(tg.base, s))
	if tg.user != "" {
		req.Header.Set("x-userid", tg.user)
	}
	return readQuotaReply(ctx, req)
}

func versionRefused(e *llm.Error) bool {
	return e != nil && e.Code == llm.CodeUnsupported
}

func readQuotaReply(ctx context.Context, req *http.Request) ([]byte, *llm.Error) {
	resp, err := client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, &llm.Error{Code: llm.CodeUnavailable, Message: ctx.Err().Error(), Scope: llm.ScopeEndpoint}
		}
		return nil, &llm.Error{Code: llm.CodeUnavailable, Message: "upstream unreachable: " + err.Error(), Scope: llm.ScopeEndpoint, Retryable: true}
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return nil, replyError(resp, "")
	}
	body, err := bounded.ReadAll(resp.Body, quotaBodyLimit)
	if errors.Is(err, bounded.ErrTooLarge) {
		return nil, &llm.Error{Code: llm.CodeUpstream, Message: fmt.Sprintf("the quota reply is larger than %d MiB", quotaBodyLimit>>20), Scope: llm.ScopeEndpoint, Status: resp.StatusCode}
	}
	if err != nil {
		return nil, &llm.Error{Code: llm.CodeUnavailable, Message: "reading upstream response: " + err.Error(), Scope: llm.ScopeEndpoint, Retryable: true}
	}
	return body, nil
}

func officialQuota(ctx context.Context, tg target) (*protocol.Quota, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, tg.base+"/me", nil)
	if err != nil {
		return nil, &llm.Error{Code: llm.CodeInvalidRequest, Message: "bad base_url: " + err.Error(), Scope: llm.ScopeCredential}
	}
	req.Header.Set("Authorization", "Bearer "+tg.token)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "pluxy-xai/"+version)
	q := &protocol.Quota{Plan: planOfficialAPI, PlanTier: planTiers[strings.ToLower(planOfficialAPI)], Limits: []protocol.QuotaLimit{}}
	body, e := readQuotaReply(ctx, req)
	var me struct {
		TeamBlocked *bool `json:"team_blocked"`
	}
	switch {
	case e != nil && e.Code == llm.CodeQuota && outOfCredits(e):
		blocked := true
		me.TeamBlocked = &blocked
	case e != nil:
		return nil, e
	case json.Unmarshal(body, &me) != nil || me.TeamBlocked == nil:
		return nil, &llm.Error{Code: llm.CodeUnsupported, Message: "xAI reports neither usage nor whether this account has credits", Scope: llm.ScopeCredential}
	default:
		q.Raw, _ = json.Marshal(map[string]json.RawMessage{"me": body})
	}
	if *me.TeamBlocked {
		used := 100.0
		q.Limits = append(q.Limits, protocol.QuotaLimit{ID: limitAPICredits, Label: "API credits (used up)", UsedPercent: &used})
	}
	return q, nil
}

// number is a JSON number that xAI may send as a string, or inside {"val": ...} (an amount in cents).
type number struct{ v *float64 }

func (n *number) UnmarshalJSON(b []byte) error {
	b = bytes.TrimSpace(b)
	if len(b) > 0 && b[0] == '{' {
		var o struct {
			Val json.RawMessage `json:"val"`
		}
		if json.Unmarshal(b, &o) != nil {
			return nil
		}
		b = bytes.TrimSpace(o.Val)
	}
	n.v = parseNumber(b)
	return nil
}

func parseNumber(b []byte) *float64 {
	var s string
	if len(b) > 0 && b[0] == '"' {
		if json.Unmarshal(b, &s) != nil {
			return nil
		}
	} else {
		s = string(b)
	}
	f, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
	if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
		return nil
	}
	return &f
}

// instant is a time xAI sends as an RFC 3339 string or as Unix seconds or milliseconds; 0 if neither.
type instant int64

func (t *instant) UnmarshalJSON(b []byte) error {
	b = bytes.TrimSpace(b)
	if len(b) > 0 && b[0] == '"' {
		var s string
		if json.Unmarshal(b, &s) != nil {
			return nil
		}
		s = strings.TrimSpace(s)
		if at, err := time.Parse(time.RFC3339, s); err == nil {
			*t = instant(at.Unix())
			return nil
		}
		b = []byte(s)
	}
	if f := parseNumber(b); f != nil && *f > 0 {
		if *f >= 1e11 {
			*f /= 1000
		}
		*t = instant(int64(*f))
	}
	return nil
}

type billingPeriod struct {
	Type  string  `json:"type"`
	Start instant `json:"start"`
	End   instant `json:"end"`
}

type billingConfig struct {
	CurrentPeriod       *billingPeriod  `json:"currentPeriod"`
	CurrentPeriodS      *billingPeriod  `json:"current_period"`
	CreditUsagePercent  number          `json:"creditUsagePercent"`
	CreditUsagePercentS number          `json:"credit_usage_percent"`
	ProductUsage        json.RawMessage `json:"productUsage"`
	ProductUsageS       json.RawMessage `json:"product_usage"`
	MonthlyLimit        number          `json:"monthlyLimit"`
	MonthlyLimitS       number          `json:"monthly_limit"`
	Used                number          `json:"used"`
	OnDemandCap         number          `json:"onDemandCap"`
	OnDemandCapS        number          `json:"on_demand_cap"`
	OnDemandUsed        number          `json:"onDemandUsed"`
	OnDemandUsedS       number          `json:"on_demand_used"`
	PrepaidBalance      number          `json:"prepaidBalance"`
	PrepaidBalanceS     number          `json:"prepaid_balance"`
	BillingStart        instant         `json:"billingPeriodStart"`
	BillingStartS       instant         `json:"billing_period_start"`
	BillingEnd          instant         `json:"billingPeriodEnd"`
	BillingEndS         instant         `json:"billing_period_end"`
}

type billing struct {
	kind                      string
	usagePercent              *float64
	periodStart, periodEnd    int64
	hasProducts               bool
	products                  []productShare
	monthlyLimit, used        *float64
	onDemandCap, onDemandUsed *float64
	prepaid                   *float64
	billingStart, billingEnd  int64
	hasWeekly, hasMonthly     bool
}

func firstNumber(a, b number) *float64 {
	if a.v != nil {
		return a.v
	}
	return b.v
}

func firstInstant(a, b instant) int64 {
	if a != 0 {
		return int64(a)
	}
	return int64(b)
}

func parseBilling(body []byte) *billing {
	var doc struct {
		Config *billingConfig `json:"config"`
	}
	if json.Unmarshal(body, &doc) != nil || doc.Config == nil {
		return nil
	}
	c := doc.Config
	b := &billing{}
	period := c.CurrentPeriod
	if period == nil {
		period = c.CurrentPeriodS
	}
	periodType := ""
	if period != nil {
		t := strings.ToLower(period.Type)
		switch {
		case strings.Contains(t, "weekly"):
			periodType = "weekly"
		case strings.Contains(t, "monthly"):
			periodType = "monthly"
		}
	}
	b.usagePercent = firstNumber(c.CreditUsagePercent, c.CreditUsagePercentS)
	b.billingStart = firstInstant(c.BillingStart, c.BillingStartS)
	b.billingEnd = firstInstant(c.BillingEnd, c.BillingEndS)
	b.periodStart, b.periodEnd = b.billingStart, b.billingEnd
	if period != nil {
		if period.Start != 0 {
			b.periodStart = int64(period.Start)
		}
		if period.End != 0 {
			b.periodEnd = int64(period.End)
		}
	}
	for _, raw := range []json.RawMessage{c.ProductUsage, c.ProductUsageS} {
		var items []json.RawMessage
		if json.Unmarshal(raw, &items) == nil && len(items) > 0 {
			b.hasProducts = true
			b.products = append(b.products, parseProducts(items)...)
		}
	}
	b.monthlyLimit = firstNumber(c.MonthlyLimit, c.MonthlyLimitS)
	b.used = c.Used.v
	b.onDemandCap = firstNumber(c.OnDemandCap, c.OnDemandCapS)
	b.onDemandUsed = firstNumber(c.OnDemandUsed, c.OnDemandUsedS)
	if b.onDemandUsed == nil && b.used != nil && b.monthlyLimit != nil {
		over := math.Max(0, *b.used-*b.monthlyLimit)
		b.onDemandUsed = &over
	}
	b.prepaid = firstNumber(c.PrepaidBalance, c.PrepaidBalanceS)

	b.hasWeekly = b.usagePercent != nil || periodType == "weekly" || b.hasProducts
	b.hasMonthly = b.monthlyLimit != nil || b.used != nil || (!b.hasWeekly && (b.onDemandCap != nil || b.billingEnd != 0))
	if !b.hasWeekly && !b.hasMonthly {
		return nil
	}
	switch {
	case !b.hasWeekly:
		b.kind = "monthly"
	case periodType == "":
		b.kind = "weekly"
	default:
		b.kind = periodType
	}
	if !b.hasMonthly {
		b.billingStart, b.billingEnd = 0, 0
	}
	return b
}

func pick(a, b *billing, f func(*billing) *float64) *float64 {
	for _, x := range []*billing{a, b} {
		if x != nil {
			if v := f(x); v != nil {
				return v
			}
		}
	}
	return nil
}

func pickInstant(a, b *billing, f func(*billing) int64) int64 {
	for _, x := range []*billing{a, b} {
		if x != nil {
			if v := f(x); v != 0 {
				return v
			}
		}
	}
	return 0
}

func usd(cents float64) *float64 {
	v := cents / 100
	return &v
}

func buildQuota(primary, fallback *billing) *protocol.Quota {
	if primary == nil && fallback == nil {
		return nil
	}
	q := &protocol.Quota{Limits: []protocol.QuotaLimit{}}

	source := primary
	if source == nil {
		source = fallback
	}
	weekly := source.kind == "weekly" && (source.usagePercent != nil || source.periodEnd != 0 || source.hasProducts)
	if weekly {
		l := protocol.QuotaLimit{ID: limitWeekly, Label: "Weekly limit", ResetsAt: source.periodEnd}
		if source.usagePercent != nil {
			p := sdk.ClampPercent(*source.usagePercent)
			l.UsedPercent = &p
		}
		if source.periodStart > 0 && source.periodEnd > source.periodStart {
			l.WindowSeconds = source.periodEnd - source.periodStart
		}
		q.Limits = append(q.Limits, l)
		q.Limits = append(q.Limits, productLimits(source.products, l)...)
	}

	monthlyLimit := pick(primary, fallback, func(b *billing) *float64 { return b.monthlyLimit })
	used := pick(primary, fallback, func(b *billing) *float64 { return b.used })
	billingStart := pickInstant(primary, fallback, func(b *billing) int64 { return b.billingStart })
	billingEnd := pickInstant(primary, fallback, func(b *billing) int64 { return b.billingEnd })
	emptyMonth := monthlyLimit != nil && *monthlyLimit == 0 && used != nil && *used == 0
	if (monthlyLimit != nil || used != nil || billingEnd != 0) && !(weekly && emptyMonth) {
		l := protocol.QuotaLimit{ID: limitMonthly, Label: "Monthly credits", Unit: "usd", ResetsAt: billingEnd}
		if billingStart > 0 && billingEnd > billingStart {
			l.WindowSeconds = billingEnd - billingStart
		}
		if used != nil {
			included := *used
			if monthlyLimit != nil && *monthlyLimit > 0 {
				included = math.Min(included, *monthlyLimit)
			}
			l.Used = usd(included)
			if monthlyLimit != nil && *monthlyLimit > 0 {
				p := sdk.ClampPercent(included / *monthlyLimit * 100)
				l.UsedPercent = &p
				l.Remaining = usd(*monthlyLimit - included)
			}
		}
		if monthlyLimit != nil {
			l.Limit = usd(*monthlyLimit)
		}
		q.Limits = append(q.Limits, l)
	}

	if cap := pick(primary, fallback, func(b *billing) *float64 { return b.onDemandCap }); cap != nil && *cap > 0 {
		l := protocol.QuotaLimit{ID: limitOnDemand, Label: "Pay as you go", Unit: "usd", Limit: usd(*cap), Paid: true}
		od := 0.0
		if v := pick(primary, fallback, func(b *billing) *float64 { return b.onDemandUsed }); v != nil {
			od = *v
		}
		l.Used = usd(od)
		l.Remaining = usd(math.Max(0, *cap-od))
		p := sdk.ClampPercent(od / *cap * 100)
		l.UsedPercent = &p
		q.Limits = append(q.Limits, l)
	}

	if bal := pick(primary, fallback, func(b *billing) *float64 { return b.prepaid }); bal != nil && *bal > 0 {
		q.Limits = append(q.Limits, protocol.QuotaLimit{ID: limitPrepaid, Label: "Prepaid", Unit: "usd", Remaining: usd(*bal), Paid: true})
	}
	return q
}

type productShare struct {
	name    string
	percent *float64
}

const maxProducts = 50

var productIDInvalid = regexp.MustCompile(`[^a-z0-9]+`)

func parseProducts(items []json.RawMessage) []productShare {
	var out []productShare
	for _, raw := range items {
		var p struct {
			Product  string `json:"product"`
			Percent  number `json:"usagePercent"`
			PercentS number `json:"usage_percent"`
		}
		if json.Unmarshal(raw, &p) != nil || strings.TrimSpace(p.Product) == "" {
			continue
		}
		out = append(out, productShare{name: strings.TrimSpace(p.Product), percent: firstNumber(p.Percent, p.PercentS)})
	}
	return out
}

func productLimits(products []productShare, weekly protocol.QuotaLimit) []protocol.QuotaLimit {
	var out []protocol.QuotaLimit
	seen := map[string]bool{}
	for _, p := range products {
		id := limitProduct + strings.Trim(productIDInvalid.ReplaceAllString(strings.ToLower(p.name), "_"), "_")
		if id == limitProduct || p.percent == nil || seen[id] || len(out) >= maxProducts {
			continue
		}
		seen[id] = true
		v := sdk.ClampPercent(*p.percent)
		out = append(out, protocol.QuotaLimit{ID: id, Label: p.name + " (share of the weekly limit)", UsedPercent: &v, ResetsAt: weekly.ResetsAt, WindowSeconds: weekly.WindowSeconds, Feature: true})
	}
	return out
}

func planName(user []byte, userErr *llm.Error, settings []byte, settingsErr *llm.Error) string {
	field := func(body []byte, err *llm.Error, keys ...string) string {
		if err != nil {
			return ""
		}
		var m map[string]json.RawMessage
		if json.Unmarshal(body, &m) != nil {
			return ""
		}
		for _, k := range keys {
			var s string
			if json.Unmarshal(m[k], &s) == nil && strings.TrimSpace(s) != "" {
				return strings.TrimSpace(s)
			}
		}
		return ""
	}
	if d := field(settings, settingsErr, "subscription_tier_display", "subscriptionTierDisplay"); d != "" {
		return d
	}
	tier := field(user, userErr, "subscriptionTier", "subscription_tier")
	return cmp.Or(userTierNames[tier], tier)
}

var userTierNames = map[string]string{
	"Free":         "Free",
	"GrokPro":      "SuperGrok",
	"SuperGrokPro": "SuperGrok Heavy",
	"XBasic":       "X Basic",
}

func planFromAllowance(primary, fallback *billing) string {
	limit := pick(primary, fallback, func(b *billing) *float64 { return b.monthlyLimit })
	switch {
	case limit == nil:
	case *limit == superGrokLimitCents:
		return "SuperGrok"
	case *limit == superGrokHeavyLimitCents:
		return "SuperGrok Heavy"
	}
	return ""
}
