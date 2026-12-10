package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
	"github.com/stdotwork/pluxy/next/quotereader"
	"github.com/stdotwork/pluxy/next/sdk"
)

const (
	id      = "pluxy/zai-quota"
	version = "0.1.0"
	zaiHost = "https://api.z.ai"
)

var zaiHosts = []string{"api.z.ai", "open.bigmodel.cn", "dev.bigmodel.cn"}

const (
	fiveHours = 5 * 60 * 60
	month     = 30 * 24 * 60 * 60
)

var zai = quotereader.Service{
	Name:     "Z.ai",
	KeyLabel: "Z.ai GLM Coding Plan API key",
	Base:     zaiBase,
	Request:  zaiRequest,
	Quota:    zaiQuota,
}

func main() { quotereader.Serve(id, version, zai) }

func zaiBase(raw string) (string, error) {
	if host := sdk.TestLoginHost(raw); host != "" {
		return strings.TrimRight(host, "/"), nil
	}
	if strings.TrimSpace(raw) == "" {
		return zaiHost, nil
	}
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Scheme != "https" || !slices.Contains(zaiHosts, strings.ToLower(u.Hostname())) {
		return "", &llm.Error{Code: llm.CodeInvalidRequest, Message: fmt.Sprintf("base_url must be an https address on one of %s", strings.Join(zaiHosts, ", ")), Scope: llm.ScopeCredential}
	}
	return "https://" + strings.ToLower(u.Hostname()), nil
}

func zaiRequest(ctx context.Context, base, key string) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/api/monitor/usage/quota/limit", nil)
	if err != nil {
		return nil, &llm.Error{Code: llm.CodeInvalidRequest, Message: "bad base_url", Scope: llm.ScopeCredential}
	}
	req.Header.Set("Authorization", key)
	req.Header.Set("Accept-Language", "en-US,en")
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "pluxy-zai-quota/"+version)
	return req, nil
}

type zaiUsage struct {
	Data *struct {
		Limits []struct {
			Type         string   `json:"type"`
			Percentage   *float64 `json:"percentage"`
			CurrentValue *float64 `json:"currentValue"`
			Usage        *float64 `json:"usage"`
		} `json:"limits"`
	} `json:"data"`
}

func zaiQuota(body []byte, _ time.Time) (*protocol.Quota, error) {
	var u zaiUsage
	if err := json.Unmarshal(body, &u); err != nil || u.Data == nil {
		return nil, &llm.Error{Code: llm.CodeUpstream, Message: "Z.ai's usage reply lists no limits", Scope: llm.ScopeEndpoint}
	}
	var limits []protocol.QuotaLimit
	taken := map[string]bool{}
	add := func(l protocol.QuotaLimit) {
		base := l.ID
		for n := 2; taken[l.ID]; n++ {
			l.ID = fmt.Sprintf("%s_%d", base, n)
		}
		taken[l.ID] = true
		limits = append(limits, l)
	}
	for _, in := range u.Data.Limits {
		var l protocol.QuotaLimit
		switch in.Type {
		case "TOKENS_LIMIT":
			l = protocol.QuotaLimit{ID: "five_hour", Label: "5-hour token limit", WindowSeconds: fiveHours}
		case "TIME_LIMIT":
			l = protocol.QuotaLimit{ID: "monthly_mcp", Label: "Monthly MCP usage limit", WindowSeconds: month, Used: in.CurrentValue, Limit: in.Usage, Feature: true}
			if in.CurrentValue != nil && in.Usage != nil {
				remaining := max(0, *in.Usage-*in.CurrentValue)
				l.Remaining = &remaining
			}
		default:
			continue
		}
		if in.Percentage != nil {
			l.UsedPercent = quotereader.Clamp(*in.Percentage)
		}
		add(l)
	}
	if len(limits) == 0 {
		return nil, &llm.Error{Code: llm.CodeUpstream, Message: "Z.ai's usage reply lists no token or MCP limit", Scope: llm.ScopeEndpoint}
	}
	raw, _ := json.Marshal(map[string]json.RawMessage{"quota_limit": body})
	return &protocol.Quota{Limits: limits, Raw: raw}, nil
}
