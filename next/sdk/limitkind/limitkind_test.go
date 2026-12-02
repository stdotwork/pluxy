package limitkind

import (
	"testing"

	"github.com/stdotwork/pluxy/next/llm"
)

func TestOf(t *testing.T) {
	for _, tc := range []struct {
		name  string
		parts []string
		want  string
	}{
		{"OpenAI tokens per minute", []string{"Rate limit reached for gpt-4o in organization org-1 on tokens per min (TPM): Limit 30000"}, llm.CodeRateLimit},
		{"OpenAI tokens per day", []string{"rate_limit_exceeded", "Rate limit reached for gpt-4o in organization org-1 on tokens per day (TPD): Limit 1000000, Used 1000000"}, llm.CodeQuota},
		{"requests per day beside a minute limit", []string{"Rate limit reached: 10 requests per minute and 1000 requests per day"}, llm.CodeRateLimit},
		{"a plan field naming a period", []string{"Too many requests", `{"error":{"message":"Too many requests","billing_period":"monthly"}}`}, llm.CodeRateLimit},
		{"too many requests", []string{"Too Many Requests"}, llm.CodeRateLimit},
		{"concurrent requests", []string{"Too many concurrent requests for this model"}, llm.CodeRateLimit},
		{"capacity", []string{"The model has reached its capacity"}, llm.CodeRateLimit},
		{"overloaded", []string{"The engine is currently overloaded"}, llm.CodeRateLimit},
		{"slow down", []string{"Slow down"}, llm.CodeRateLimit},
		{"code with rate_limit", []string{"rate_limit_exceeded"}, llm.CodeRateLimit},
		{"OpenAI quota", []string{"You exceeded your current quota, please check your plan and billing details."}, llm.CodeQuota},
		{"insufficient_quota code", []string{"insufficient_quota"}, llm.CodeQuota},
		{"credit balance", []string{"Your credit balance is too low to access the API"}, llm.CodeQuota},
		{"insufficient balance", []string{"Insufficient balance"}, llm.CodeQuota},
		{"out of credits", []string{"You are out of credits"}, llm.CodeQuota},
		{"daily limit", []string{"Daily limit reached"}, llm.CodeQuota},
		{"weekly limit", []string{"weekly limit reached"}, llm.CodeQuota},
		{"monthly limit", []string{"monthly limit reached"}, llm.CodeQuota},
		{"spending limit", []string{"You have reached your spending limit"}, llm.CodeQuota},
		{"usage limit", []string{"The usage limit has been reached"}, llm.CodeQuota},
		{"Gemini per minute quotaId beats the billing sentence", []string{"RESOURCE_EXHAUSTED", "You exceeded your current quota, please check your plan and billing details.", `{"quotaId":"GenerateRequestsPerMinutePerProjectPerModel-FreeTier"}`}, llm.CodeRateLimit},
		{"Gemini per day quotaId", []string{"RESOURCE_EXHAUSTED", "Quota exceeded", `{"quotaId":"GenerateRequestsPerDayPerProjectPerModel-FreeTier"}`}, llm.CodeQuota},
		{"parts are joined", []string{"billing", "per minute"}, llm.CodeRateLimit},
		{"unknown", []string{"Resource has been exhausted (e.g. check quota).", "RESOURCE_EXHAUSTED"}, ""},
		{"nothing", nil, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := Of(tc.parts...); got != tc.want {
				t.Errorf("Of(%q) = %q, want %q", tc.parts, got, tc.want)
			}
		})
	}
}
