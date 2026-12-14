package main

import (
	"github.com/stdotwork/pluxy/next/internal/jsonscan"
	"net/http"
	"strings"

	"github.com/stdotwork/pluxy/next/llm"
)

// fastBeta is the beta Anthropic requires with "speed": "fast" (fast mode); without it Anthropic
// refuses the speed field.
const fastBeta = "fast-mode-2026-02-01"

func isFast(body []byte, betas string) bool {
	for _, b := range strings.Split(betas, ",") {
		if strings.TrimSpace(b) == fastBeta {
			return true
		}
	}
	var r struct {
		Speed any `json:"speed"`
	}
	if jsonscan.Unmarshal(body, &r) != nil {
		return false
	}
	s, ok := r.Speed.(string)
	return ok && strings.EqualFold(strings.TrimSpace(s), "fast")
}

func fastCredits(body []byte) bool {
	var e struct {
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	_ = jsonscan.Unmarshal(body, &e)
	m := e.Error.Message
	if m == "" {
		m = string(body)
	}
	m = strings.ToLower(m)
	return strings.Contains(m, "fast request rejected") ||
		(strings.Contains(m, "fast") && (strings.Contains(m, "usage credits") || strings.Contains(m, "credits are required")))
}

func fastRefusal(e *llm.Error) bool {
	if e.Code != llm.CodePermission || e.Status != http.StatusPaymentRequired && e.Status != http.StatusForbidden {
		return false
	}
	m := strings.ToLower(e.Message)
	return fastCredits(e.Raw) || strings.Contains(m, "fast mode") || strings.Contains(m, "fast-mode") || strings.Contains(m, fastBeta)
}
