package main

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
	"github.com/stdotwork/pluxy/next/quotereader"
	"github.com/stdotwork/pluxy/next/sdk"
)

const (
	id         = "pluxy/ollama-quota"
	version    = "0.1.0"
	ollamaHost = "https://ollama.com"
)

var ollama = quotereader.Service{
	Name:     "Ollama Cloud",
	KeyLabel: "Ollama Cloud API key",
	Base:     ollamaBase,
	Request:  ollamaRequest,
	Refine:   ollamaRefine,
	Quota:    ollamaQuota,
}

func main() { quotereader.Serve(id, version, ollama) }

func ollamaBase(raw string) (string, error) {
	if host := sdk.TestLoginHost(raw); host != "" {
		return strings.TrimRight(host, "/"), nil
	}
	return ollamaHost, nil
}

func ollamaRequest(ctx context.Context, base, key string) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/api/balance", nil)
	if err != nil {
		return nil, &llm.Error{Code: llm.CodeInvalidRequest, Message: "bad base_url", Scope: llm.ScopeCredential}
	}
	req.Header.Set("Authorization", "Bearer "+key)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "pluxy-ollama-quota/"+version)
	return req, nil
}

func ollamaRefine(e *llm.Error, _ sdk.StatusBody) {
	if e.Status == http.StatusForbidden {
		e.Code = llm.CodeAccountClosed
	}
}

type ollamaBalance struct {
	Included struct {
		BalanceUSD   *float64 `json:"balance_usd"`
		AllowanceUSD *float64 `json:"allowance_usd"`
		Period       *struct {
			From  string `json:"from"`
			Until string `json:"until"`
		} `json:"period"`
		Session *ollamaShare `json:"session"`
		Weekly  *ollamaShare `json:"weekly"`
	} `json:"included"`
	Purchased struct {
		BalanceUSD *float64 `json:"balance_usd"`
	} `json:"purchased"`
}

type ollamaShare struct {
	RemainingPercent *float64 `json:"remaining_percent"`
	ResetsAt         string   `json:"resets_at"`
}

func ollamaQuota(body []byte, _ time.Time) (*protocol.Quota, error) {
	var b ollamaBalance
	if err := json.Unmarshal(body, &b); err != nil {
		return nil, &llm.Error{Code: llm.CodeUpstream, Message: "Ollama Cloud's balance reply is not the documented JSON", Scope: llm.ScopeEndpoint}
	}
	var limits []protocol.QuotaLimit
	if in := b.Included; in.BalanceUSD != nil {
		l := protocol.QuotaLimit{ID: "included_credit", Label: "Included credit", Unit: "usd", Remaining: in.BalanceUSD}
		if in.AllowanceUSD != nil {
			l.Limit = in.AllowanceUSD
			if *in.AllowanceUSD > 0 {
				used := max(0, *in.AllowanceUSD-*in.BalanceUSD)
				l.Used = &used
				l.UsedPercent = quotereader.Clamp(used * 100 / *in.AllowanceUSD)
			}
		}
		if in.Period != nil {
			l.ResetsAt = unixOf(in.Period.Until)
			if from := unixOf(in.Period.From); from > 0 && l.ResetsAt > from {
				l.WindowSeconds = l.ResetsAt - from
			}
		}
		limits = append(limits, l)
	}
	for _, s := range []struct {
		id, label string
		share     *ollamaShare
	}{{"session", "Session limit", b.Included.Session}, {"weekly", "Weekly limit", b.Included.Weekly}} {
		if s.share == nil || s.share.RemainingPercent == nil {
			continue
		}
		limits = append(limits, protocol.QuotaLimit{ID: s.id, Label: s.label, UsedPercent: quotereader.PercentUsed(*s.share.RemainingPercent), ResetsAt: unixOf(s.share.ResetsAt)})
	}
	if b.Purchased.BalanceUSD != nil {
		limits = append(limits, protocol.QuotaLimit{ID: "purchased_credit", Label: "Purchased credit", Unit: "usd", Remaining: b.Purchased.BalanceUSD})
	}
	if len(limits) == 0 {
		return nil, &llm.Error{Code: llm.CodeUpstream, Message: "Ollama Cloud's balance reply holds no balance", Scope: llm.ScopeEndpoint}
	}
	raw, _ := json.Marshal(map[string]json.RawMessage{"balance": body})
	return &protocol.Quota{Limits: limits, Raw: raw}, nil
}

func unixOf(s string) int64 {
	t, err := time.Parse(time.RFC3339, strings.TrimSpace(s))
	if err != nil {
		return 0
	}
	return t.Unix()
}
