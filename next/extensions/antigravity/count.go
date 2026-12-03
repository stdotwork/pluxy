package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"

	"github.com/stdotwork/pluxy/next/bounded"
	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
	"github.com/stdotwork/pluxy/next/sdk"
)

type countSink interface {
	Start(llm.ResponseInfo) error
	Finish(llm.Finish, *llm.Usage) error
}

func countTokens(ctx context.Context, call sdk.Call, out *sdk.Stream) error {
	return countTokensTo(ctx, call, out)
}

func countTokensTo(ctx context.Context, call sdk.Call, out countSink) error {
	s, c, data, err := signedInAccount(ctx, call)
	if err != nil {
		return err
	}
	built, err := buildBody(call.Request, metaFor(call.Account.ID, data.ProjectID, s.BaseURL, call.Request.Model))
	if err != nil {
		return err
	}
	inner := built.inner
	if wrapped, ok := inner["generateContentRequest"]; ok {
		var unwrapped map[string]json.RawMessage
		if json.Unmarshal(wrapped, &unwrapped) == nil && unwrapped != nil {
			inner = unwrapped
		}
	}
	for _, k := range []string{"safetySettings", "toolConfig", "labels", "sessionId", "model"} {
		delete(inner, k)
	}
	body, err := json.Marshal(map[string]any{"request": inner})
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(sdk.WithPayloadRoot(ctx, "request"), http.MethodPost, s.BaseURL+"/v1internal:countTokens", bytes.NewReader(body))
	if err != nil {
		return &llm.Error{Code: llm.CodeInvalidRequest, Message: "bad base_url: " + err.Error(), Scope: llm.ScopeCredential}
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+c.AccessToken)
	req.Header.Set("User-Agent", s.UserAgent)
	resp, err := client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return &llm.Error{Code: llm.CodeUnavailable, Message: "upstream unreachable: " + err.Error(), Scope: llm.ScopeEndpoint, Retryable: sdk.Retryable(err)}
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return upstreamError(resp, call.Request.Model)
	}
	raw, err := bounded.ReadAll(resp.Body, protocol.MaxFrame)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return &llm.Error{Code: llm.CodeUpstream, Message: "reading upstream response: " + err.Error(), Scope: llm.ScopeEndpoint}
	}
	var reply struct {
		TotalTokens *int64 `json:"totalTokens"`
	}
	if json.Unmarshal(raw, &reply) != nil || reply.TotalTokens == nil {
		return &llm.Error{Code: llm.CodeUpstream, Scope: llm.ScopeEndpoint, Message: "the upstream's countTokens reply has no totalTokens", Raw: llm.RawJSON(raw)}
	}
	if err := out.Start(llm.ResponseInfo{Model: call.Request.Model, Format: llm.FormatGeminiGenerate}); err != nil {
		return err
	}
	return out.Finish(llm.Finish{Reason: llm.FinishStop}, &llm.Usage{InputTokens: reply.TotalTokens, Raw: llm.RawJSON(raw)})
}
