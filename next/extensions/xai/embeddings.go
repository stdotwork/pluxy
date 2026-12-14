package main

import (
	"context"
	"encoding/json"

	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/sdk"
)

func embeddings(ctx context.Context, call sdk.Call, out *sdk.Stream) error {
	var body map[string]json.RawMessage
	if json.Unmarshal(call.Request.Native.Body, &body) != nil || body == nil {
		return badRequest("the embeddings request is not a JSON object")
	}
	model, err := json.Marshal(call.Request.Model)
	if err != nil {
		return err
	}
	body["model"] = model
	raw, err := json.Marshal(body)
	if err != nil {
		return err
	}
	hreq, err := officialRequest(ctx, call, "/embeddings", raw, "application/json", "application/json")
	if err != nil {
		return err
	}
	resp, err := sendEndpointRequest(ctx, hreq, call.Request.Model)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	reply, err := sdk.ReadReply(ctx, resp)
	if err != nil {
		return err
	}
	var parsed struct {
		Usage *struct {
			PromptTokens *int64 `json:"prompt_tokens"`
		} `json:"usage"`
	}
	if json.Unmarshal(reply, &parsed) != nil {
		return &llm.Error{Code: llm.CodeUpstream, Scope: llm.ScopeEndpoint, Message: "the upstream's embeddings reply is not JSON"}
	}
	if err := out.StartBody(llm.FormatOpenAIEmbeddings, "application/json"); err != nil {
		return err
	}
	if err := out.Body(string(reply)); err != nil {
		return err
	}
	var usage *llm.Usage
	if parsed.Usage != nil && parsed.Usage.PromptTokens != nil {
		usage = &llm.Usage{InputTokens: parsed.Usage.PromptTokens}
	}
	return out.Finish(llm.Finish{Reason: llm.FinishStop}, usage)
}
