package main

import (
	"bytes"
	"encoding/json"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/sdk"
)

func reportQuota(out *sdk.Stream, a account, h http.Header) {
	if a.subscription {
		out.Quota(headerQuota(h))
	}
}

func (p *repairs) followQuota(out *sdk.Stream, a account) {
	if a.subscription {
		p.quotaOut = out
	}
}

func (p *repairs) frameQuota(data []byte) {
	if p.quotaOut == nil || !bytes.Contains(data, []byte(`"codex.rate_limits"`)) && !bytes.Contains(data, []byte(`"headers"`)) {
		return
	}
	var f seenQuota
	_ = json.Unmarshal(data, &f)
	var seen *llm.Quota
	switch f.Type {
	case "codex.rate_limits":
		seen = f.quota()
	case "error":
		seen = headerQuota(frameHeaders(data))
	}
	p.quotaOut.Quota(seen)
}

type seenQuota struct {
	Type             string               `json:"type"`
	PlanType         string               `json:"plan_type"`
	MeteredLimitName string               `json:"metered_limit_name"`
	LimitName        string               `json:"limit_name"`
	RateLimits       *seenRate            `json:"rate_limits"`
	CodeReview       *seenRate            `json:"code_review_rate_limits"`
	Additional       map[string]*seenRate `json:"additional_rate_limits"`
	Credits          *creditBalance       `json:"credits"`
}

type seenRate struct {
	Primary   *seenWindow `json:"primary"`
	Secondary *seenWindow `json:"secondary"`
}

type seenWindow struct {
	UsedPercent       number `json:"used_percent"`
	WindowMinutes     number `json:"window_minutes"`
	ResetAt           number `json:"reset_at"`
	ResetAfterSeconds number `json:"reset_after_seconds"`
}

func (r *seenRate) rateLimit() *rateLimit {
	if r == nil {
		return nil
	}
	out := &rateLimit{PrimaryWindow: r.Primary.window(), SecondaryWindow: r.Secondary.window()}
	if out.PrimaryWindow == nil && out.SecondaryWindow == nil {
		return nil
	}
	return out
}

func (w *seenWindow) window() *usageWindow {
	if w == nil || !w.UsedPercent.ok || !w.WindowMinutes.ok || w.WindowMinutes.v <= 0 || w.ResetAt.v <= 0 && w.ResetAfterSeconds.v <= 0 {
		return nil
	}
	out := &usageWindow{UsedPercent: w.UsedPercent, ResetAt: w.ResetAt, ResetAfterSeconds: w.ResetAfterSeconds,
		LimitWindowSeconds: number{w.WindowMinutes.v * 60, true}}
	if out.ResetAt.v <= 0 {
		out.ResetAt = number{}
	}
	return out
}

func (s *seenQuota) quota() *llm.Quota {
	u := usagePayload{PlanType: s.PlanType, CodeReviewRateLimit: s.CodeReview.rateLimit(), Credits: s.Credits, fromReply: true}
	metered := s.MeteredLimitName
	if metered == "" {
		metered = s.LimitName
	}
	if metered = strings.ToLower(strings.TrimSpace(metered)); metered == "" || metered == sharedLimit {
		u.RateLimit = s.RateLimits.rateLimit()
	} else if r := s.RateLimits.rateLimit(); r != nil {
		u.Additional = append(u.Additional, extraRate{LimitName: strings.TrimSpace(s.LimitName), MeteredFeature: strings.TrimSpace(s.MeteredLimitName), RateLimit: r})
	}
	for _, name := range slices.Sorted(maps.Keys(s.Additional)) {
		if len(modelsNamed(name, true)) == 0 {
			continue
		}
		u.Additional = append(u.Additional, extraRate{LimitName: name, RateLimit: s.Additional[name].rateLimit()})
	}
	limits := u.limits(time.Now())
	if len(limits) == 0 {
		return nil
	}
	return &llm.Quota{Plan: u.PlanType, PlanTier: planTiers[strings.ToLower(strings.TrimSpace(u.PlanType))], Limits: limits}
}

func headerQuota(h http.Header) *llm.Quota {
	shared := "x-" + sharedLimit
	s := seenQuota{PlanType: strings.TrimSpace(h.Get("X-Codex-Plan-Type")), RateLimits: headerRate(h, shared),
		Additional: map[string]*seenRate{}}
	for header := range h {
		family, found := strings.CutSuffix(strings.ToLower(header), "-primary-used-percent")
		if !found {
			family, found = strings.CutSuffix(strings.ToLower(header), "-secondary-used-percent")
		}
		if !found || family == shared || !strings.HasPrefix(family, "x-") {
			continue
		}
		if name := strings.TrimSpace(h.Get(family + "-limit-name")); name != "" {
			s.Additional[name] = headerRate(h, family)
		}
	}
	s.Credits = &creditBalance{Unlimited: headerFlag(h, "X-Codex-Credits-Unlimited") == "true",
		Balance: headerNumber(h, "X-Codex-Credits-Balance")}
	if has := headerFlag(h, "X-Codex-Credits-Has-Credits"); has != "" {
		s.Credits.HasCredits = new(has == "true")
	}
	return s.quota()
}

func headerRate(h http.Header, family string) *seenRate {
	window := func(slot string) *seenWindow {
		prefix := family + "-" + slot + "-"
		return &seenWindow{
			UsedPercent:       headerNumber(h, prefix+"used-percent"),
			WindowMinutes:     headerNumber(h, prefix+"window-minutes"),
			ResetAt:           headerNumber(h, prefix+"reset-at"),
			ResetAfterSeconds: headerNumber(h, prefix+"reset-after-seconds"),
		}
	}
	return &seenRate{Primary: window("primary"), Secondary: window("secondary")}
}

func headerNumber(h http.Header, name string) number {
	var n number
	if v := strings.TrimSpace(h.Get(name)); v != "" {
		_ = n.UnmarshalJSON([]byte(strconv.Quote(v)))
	}
	return n
}

func headerFlag(h http.Header, name string) string {
	switch v := strings.ToLower(strings.TrimSpace(h.Get(name))); v {
	case "true", "1":
		return "true"
	case "false", "0":
		return "false"
	}
	return ""
}
