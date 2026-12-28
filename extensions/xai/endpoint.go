package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"strings"

	"github.com/stdotwork/pluxy/sdk"
	"github.com/stdotwork/pluxy/sdk/llm"
)

func officialBaseURL(base string) string {
	if strings.TrimRight(base, "/") == cliChatBaseURL {
		return defaultBaseURL
	}
	return base
}

func endpoint(ctx context.Context, call sdk.Call, out *sdk.Stream) error {
	if call.Request.Native != nil {
		if isVideoFormat(call.Request.Native.Format) {
			return videos(ctx, call, out)
		}
		switch call.Request.Native.Format {
		case llm.FormatOpenAIREST:
			return openAIRESTVideos(ctx, call, out)
		case llm.FormatOpenAIResponsesCompact:
			return compact(ctx, call, out)
		case llm.FormatOpenAIImagesGenerations, llm.FormatOpenAIImagesEdits:
			return images(ctx, call, out)
		case llm.FormatOpenAIAudioSpeech:
			return speech(ctx, call, out)
		case llm.FormatOpenAIAudioTranscriptions:
			return transcription(ctx, call, out)
		case llm.FormatOpenAIEmbeddings:
			return embeddings(ctx, call, out)
		}
	}
	return &llm.Error{Code: llm.CodeUnsupported, Scope: llm.ScopeCredential, Retryable: true, Message: "the xAI extension does not serve this endpoint call"}
}

func badRequest(message string) *llm.Error {
	return &llm.Error{Code: llm.CodeInvalidRequest, Status: http.StatusBadRequest, Scope: llm.ScopeRequest, Message: "Invalid request: " + message}
}

func unsupportedEndpoint(message string) *llm.Error {
	return &llm.Error{Code: llm.CodeUnsupported, Status: http.StatusBadRequest, Scope: llm.ScopeCredential, Retryable: true, Message: message}
}

func officialRequest(ctx context.Context, call sdk.Call, path string, body []byte, contentType, accept string) (*http.Request, error) {
	s, err := readSettings(call.Account.Settings)
	if err != nil {
		return nil, err
	}
	tg, err := accountTarget(s, call.Account.Credential)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, officialBaseURL(tg.base)+path, bytes.NewReader(body))
	if err != nil {
		return nil, &llm.Error{Code: llm.CodeInvalidRequest, Scope: llm.ScopeCredential, Message: "bad base_url: " + err.Error()}
	}
	req.Header.Set("Authorization", "Bearer "+tg.token)
	req.Header.Set("Content-Type", contentType)
	req.Header.Set("Accept", accept)
	req.Header.Set("User-Agent", "pluxy-xai/"+version)
	return req, nil
}

func sendEndpointRequest(ctx context.Context, req *http.Request, model string) (*http.Response, error) {
	resp, err := client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, &llm.Error{Code: llm.CodeUnavailable, Scope: llm.ScopeEndpoint, Retryable: sdk.Retryable(err), Message: "upstream unreachable: " + err.Error()}
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		defer resp.Body.Close()
		e := replyError(resp, model)
		if e.Code == llm.CodeNotFound && !e.Retryable {
			e.Scope = llm.ScopeRequest
		}
		return nil, e
	}
	return resp, nil
}

func usageFrom(raw json.RawMessage) *llm.Usage {
	if len(raw) == 0 || string(raw) == "null" {
		return nil
	}
	var u struct {
		Input        *int64 `json:"input_tokens"`
		Output       *int64 `json:"output_tokens"`
		InputDetails struct {
			Cached *int64 `json:"cached_tokens"`
		} `json:"input_tokens_details"`
		OutputDetails struct {
			Reasoning *int64 `json:"reasoning_tokens"`
		} `json:"output_tokens_details"`
	}
	if json.Unmarshal(raw, &u) != nil {
		return nil
	}
	return &llm.Usage{InputTokens: u.Input, OutputTokens: u.Output, CachedInputTokens: u.InputDetails.Cached, ReasoningTokens: u.OutputDetails.Reasoning, Raw: raw}
}

func compactionTurn(ctx context.Context, call sdk.Call, reply *sdk.CompactionReply) error {
	var body map[string]json.RawMessage
	if json.Unmarshal(call.Request.Native.Body, &body) != nil || body == nil {
		return &llm.Error{Code: llm.CodeInvalidRequest, Scope: llm.ScopeRequest, Message: "request body is not a JSON object"}
	}
	delete(body, "stream")
	native := *call.Request.Native
	native.Body, _ = json.Marshal(body)
	call.Request.Native = &native
	return compact(ctx, call, reply)
}

type compactionOut interface {
	sdk.EventSender
	Body(chunk string) error
	Finish(f llm.Finish, usage *llm.Usage) error
}

func compact(ctx context.Context, call sdk.Call, out compactionOut) error {
	req := call.Request
	if req.Stream {
		return &llm.Error{Code: llm.CodeInvalidRequest, Scope: llm.ScopeRequest, Message: "compaction does not support streaming"}
	}
	var inputObject map[string]json.RawMessage
	if json.Unmarshal(req.Native.Body, &inputObject) != nil || inputObject == nil {
		return &llm.Error{Code: llm.CodeInvalidRequest, Scope: llm.ScopeRequest, Message: "request body is not a JSON object"}
	}
	if string(inputObject["stream"]) == "true" {
		return &llm.Error{Code: llm.CodeInvalidRequest, Scope: llm.ScopeRequest, Message: "compaction does not support streaming"}
	}
	s, err := readSettings(call.Account.Settings)
	if err != nil {
		return err
	}
	tg, err := accountTarget(s, call.Account.Credential)
	if err != nil {
		return err
	}
	native := *req.Native
	native.Format = llm.FormatOpenAIResponses
	req.Native = &native
	req.DropPolicy = llm.DropReport
	body, tr, err := buildBody(req)
	if err != nil {
		return err
	}
	body, losses, err := fitEffort(body, call.Account.ID, req)
	if err != nil {
		return err
	}
	m, err := decodeObject(body)
	if err != nil {
		return err
	}
	for _, loss := range losses {
		tr.Losses = llm.AddLoss(tr.Losses, loss)
	}
	delete(m, "stream")
	for _, k := range []string{"tools", "tool_choice", "max_output_tokens", "temperature", "top_p", "top_k"} {
		v := m[k]
		delete(m, k)
		raw := inputObject[k]
		if v == nil || len(raw) == 0 || bytes.Equal(raw, []byte("null")) {
			continue
		}
		if raw[0] == '[' && len(bytes.TrimSpace(raw[1:len(raw)-1])) == 0 {
			continue
		}
		tr.Losses = llm.AddLoss(tr.Losses, llm.Loss{Kind: llm.LossDropped, Path: k, Detail: "not sent to xAI for compaction"})
	}
	if call.Request.DropPolicy == llm.DropReject && tr.Dropped() {
		return droppedError(tr)
	}
	var original struct {
		Previous string          `json:"previous_response_id"`
		Store    json.RawMessage `json:"store"`
		Include  json.RawMessage `json:"include"`
	}
	_ = json.Unmarshal(native.Body, &original)
	if len(original.Store) == 0 {
		delete(m, "store")
	}
	if len(original.Include) == 0 {
		delete(m, "include")
	} else {
		var include any
		_ = json.Unmarshal(original.Include, &include)
		m["include"] = include
	}
	if previous := strings.TrimSpace(original.Previous); previous != "" {
		m["previous_response_id"] = previous
	}
	if input, ok := m["input"].([]any); ok {
		kept := input[:0]
		for _, v := range input {
			item, _ := v.(map[string]any)
			if item["type"] != "compaction_trigger" {
				kept = append(kept, v)
			}
		}
		m["input"] = kept
	}
	body, err = marshal(m)
	if err != nil {
		return err
	}
	hreq, err := http.NewRequestWithContext(ctx, http.MethodPost, officialBaseURL(s.BaseURL)+"/responses/compact", bytes.NewReader(body))
	if err != nil {
		return &llm.Error{Code: llm.CodeInvalidRequest, Scope: llm.ScopeCredential, Message: "bad base_url: " + err.Error()}
	}
	hreq.Header.Set("Authorization", "Bearer "+tg.token)
	hreq.Header.Set("Content-Type", "application/json")
	hreq.Header.Set("Accept", "application/json")
	hreq.Header.Set("User-Agent", "pluxy-xai/"+version)
	if conv := promptCacheKey(body); conv != "" {
		hreq.Header.Set("x-grok-conv-id", conv)
	}
	resp, err := sendEndpointRequest(ctx, hreq, req.Model)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	reply, err := sdk.ReadReply(ctx, resp)
	if err != nil {
		return err
	}
	var r struct {
		Usage json.RawMessage `json:"usage"`
	}
	if json.Unmarshal(reply, &r) != nil || !bytes.HasPrefix(bytes.TrimSpace(reply), []byte("{")) {
		return &llm.Error{Code: llm.CodeUpstream, Scope: llm.ScopeEndpoint, Message: "the upstream compaction reply is not a JSON object"}
	}
	usage := usageFrom(r.Usage)
	tr.From, tr.To = llm.FormatOpenAIResponsesCompact, llm.FormatOpenAIResponsesCompact
	raw, _ := json.Marshal(llm.EndpointReply{ContentType: "application/json"})
	info := &llm.ResponseInfo{Format: llm.FormatOpenAIResponsesCompact, Raw: raw, Translation: tr}
	if err := out.Send(llm.Event{Type: llm.EventResponseStart, Response: info}); err != nil {
		return err
	}
	if err := out.Body(string(reply)); err != nil {
		return err
	}
	return out.Finish(llm.Finish{Reason: llm.FinishStop}, usage)
}
