package main

import (
	"math/rand/v2"
	"net/http"
	"strconv"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/next/llm"
)

func TestRateLimitInvariants(t *testing.T) {
	rng := rand.New(rand.NewPCG(0x1337c0de, 0xfeedface))
	now := time.Unix(1793000000, 0).UTC()

	statuses := []string{"", "allowed", "allowed_warning", "rejected", "  REJECTED ", "unknown"}
	utils := []string{"", "0", "0.25", "0.99", "1", "1.5", "-0.1", "NaN", "Inf", "bad"}
	claims := []string{"", "five_hour", "seven_day", "seven_day_overage_included", "overage", "OVERAGE_CAP"}
	reasons := []string{"", "org_spend_cap_reached", "   "}
	bodies := []string{
		"",
		`not json`,
		`{"type":"error","error":{"type":"rate_limit_error","message":"slow down"}}`,
		`{"type":"error","error":{"type":"rate_limit_error","message":"This request would exceed the requests per minute rate limit. Please try again later."}}`,
		`{"type":"error","error":{"type":"rate_limit_error","message":"This request would exceed the input tokens per minute rate limit. Please try again later."}}`,
		`{"type":"error","error":{"type":"rate_limit_error","message":"This request would exceed the output tokens per minute rate limit. Please try again later."}}`,
	}

	randReset := func() string {
		switch rng.IntN(9) {
		case 0:
			return ""
		case 1:
			return strconv.FormatInt(now.Add(time.Duration(1+rng.IntN(3600))*time.Second).Unix(), 10)
		case 2:
			return strconv.FormatInt(now.Add(time.Duration(1+rng.IntN(7*24))*time.Hour).Unix(), 10)
		case 3:
			return strconv.FormatInt(now.Add(maxLimitWait+time.Duration(1+rng.IntN(48))*time.Hour).Unix(), 10)
		case 4:
			return strconv.FormatInt(now.Add(-time.Duration(1+rng.IntN(3600))*time.Second).Unix(), 10)
		case 5:
			return now.Add(time.Duration(1+rng.IntN(600)) * time.Second).Format(time.RFC3339)
		case 6:
			return now.Add(time.Duration(1+rng.IntN(600)) * time.Second).Format(http.TimeFormat)
		case 7:
			return "0"
		default:
			return "not-a-timestamp"
		}
	}

	randRetryAfter := func() string {
		switch rng.IntN(8) {
		case 0:
			return ""
		case 1:
			return strconv.Itoa(1 + rng.IntN(3600))
		case 2:
			return strconv.Itoa(-1 - rng.IntN(100))
		case 3:
			return strconv.Itoa(int(maxLimitWait.Seconds()) + 1000)
		case 4:
			return strconv.Itoa(int(maxLimitWait.Seconds()*3) + 100)
		case 5:
			return now.Add(time.Duration(1+rng.IntN(600)) * time.Second).Format(http.TimeFormat)
		case 6:
			return now.Add(-time.Minute).Format(time.RFC3339)
		default:
			return "bad"
		}
	}

	pick := func(xs []string) string { return xs[rng.IntN(len(xs))] }

	for iter := range 1000 {
		h := http.Header{}
		setIf := func(k, v string) {
			if v != "" {
				h.Set(k, v)
			}
		}
		setIf(hUnifiedStatus, pick(statuses))
		setIf(h5hStatus, pick(statuses))
		setIf(h7dStatus, pick(statuses))
		setIf(h7dOIStatus, pick(statuses))
		setIf(hOverageStatus, pick(statuses))
		setIf(h5hUtilization, pick(utils))
		setIf(h7dUtilization, pick(utils))
		setIf(hRepresentative, pick(claims))
		setIf(hOverageReason, pick(reasons))
		setIf(hUnifiedReset, randReset())
		setIf(h5hReset, randReset())
		setIf(h7dReset, randReset())
		setIf(h7dOIReset, randReset())
		setIf(hOverageReset, randReset())
		if ra := randRetryAfter(); ra != "" {
			h.Add("Retry-After", ra)
			if rng.IntN(10) == 0 {
				h.Add("Retry-After", randRetryAfter())
			}
		}
		body := []byte(pick(bodies))

		codeFalse, scopeFalse, waitFalse, winFalse := rateLimit(h, body, false, now)
		codeTrue, scopeTrue, waitTrue, winTrue := rateLimit(h, body, true, now)

		if codeFalse != codeTrue || waitFalse != waitTrue || winFalse != winTrue {
			t.Fatalf("iter %d: modelLevelCooling changed non-scope outputs: false=(%s,%v,%d) true=(%s,%v,%d)",
				iter, codeFalse, waitFalse, winFalse, codeTrue, waitTrue, winTrue)
		}

		for _, tc := range []struct {
			cooling bool
			code    string
			scope   string
			wait    time.Duration
			window  int64
		}{
			{false, codeFalse, scopeFalse, waitFalse, winFalse},
			{true, codeTrue, scopeTrue, waitTrue, winTrue},
		} {
			if tc.code != llm.CodeRateLimit && tc.code != llm.CodeQuota {
				t.Fatalf("iter %d: unexpected code %q", iter, tc.code)
			}
			if tc.scope != llm.ScopeModel && tc.scope != llm.ScopeCredential {
				t.Fatalf("iter %d: unexpected scope %q", iter, tc.scope)
			}
			if tc.wait < 0 || tc.wait > maxLimitWait {
				t.Fatalf("iter %d: wait %v out of [0, %v]", iter, tc.wait, maxLimitWait)
			}
			if tc.window != 0 && tc.window != 5*60 && tc.window != 7*24*60 {
				t.Fatalf("iter %d: unexpected window %d", iter, tc.window)
			}
			if tc.wait == 0 && tc.window != 0 {
				t.Fatalf("iter %d: wait=0 with non-zero window=%d", iter, tc.window)
			}
			if tc.cooling && tc.scope != llm.ScopeModel {
				t.Fatalf("iter %d: modelLevelCooling=true returned scope %q", iter, tc.scope)
			}
			if tc.code == llm.CodeRateLimit && tc.scope != llm.ScopeModel {
				t.Fatalf("iter %d: rate_limit returned scope %q", iter, tc.scope)
			}
			if tc.code == llm.CodeQuota {
				wantScope := llm.ScopeCredential
				if tc.cooling {
					wantScope = llm.ScopeModel
				}
				if tc.scope != wantScope {
					t.Fatalf("iter %d: quota with cooling=%v returned scope %q, want %q", iter, tc.cooling, tc.scope, wantScope)
				}
			}
		}

		s5h, s7d := limitStatus(h, h5hStatus), limitStatus(h, h7dStatus)
		if (s5h == "rejected" || s7d == "rejected") && codeFalse != llm.CodeQuota {
			t.Fatalf("iter %d: shared window rejected (5h=%q 7d=%q) but code=%q", iter, s5h, s7d, codeFalse)
		}

		unified, s7dOI := limitStatus(h, hUnifiedStatus), limitStatus(h, h7dOIStatus)
		if overageOrModelOnly(h, unified, s5h, s7d, s7dOI) {
			if codeFalse != llm.CodeRateLimit || scopeFalse != llm.ScopeModel || waitFalse != 0 || winFalse != 0 {
				t.Fatalf("iter %d: modelOnly=true but got (%s,%s,%v,%d)", iter, codeFalse, scopeFalse, waitFalse, winFalse)
			}
		}
	}
}
