package main

import (
	"encoding/json"
	"reflect"
	"strconv"

	"github.com/stdotwork/pluxy/next/format/anthropicmessages"
	"github.com/stdotwork/pluxy/next/llm"
)

func clampMaxTokens(body []byte, model string, listed map[string]int) ([]byte, []llm.Loss, error) {
	limit, ok := maxOutputTokens(model, listed)
	if !ok {
		return body, nil, nil
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(body, &m); err != nil {
		return nil, nil, err
	}
	var asked int
	if json.Unmarshal(m["max_tokens"], &asked) != nil || asked <= limit {
		return body, nil, nil
	}
	m["max_tokens"], _ = json.Marshal(limit)
	losses := []llm.Loss{{Kind: llm.LossApproximated, Path: "max_tokens",
		Detail: "this model writes at most " + strconv.Itoa(limit) + " output tokens and refuses a higher max_tokens; sent as " + strconv.Itoa(limit)}}
	thinking := jsonObject(m["thinking"])
	var budget int
	if json.Unmarshal(thinking["budget_tokens"], &budget) == nil && budget >= limit {
		thinking["budget_tokens"], _ = json.Marshal(limit - 1)
		m["thinking"], _ = json.Marshal(thinking)
		losses = append(losses, llm.Loss{Kind: llm.LossApproximated, Path: "thinking.budget_tokens",
			Detail: "the thinking budget must be below max_tokens; sent as " + strconv.Itoa(limit-1)})
	}
	out, err := json.Marshal(m)
	return out, losses, err
}

func fitPassthrough(sent, body []byte, model string, listed map[string]int) ([]byte, []llm.Loss, error) {
	body, losses, err := anthropicmessages.FitToolSchemas(body)
	if err != nil {
		return nil, nil, err
	}
	body, clamped, err := clampMaxTokens(body, model, listed)
	if err != nil {
		return nil, nil, err
	}
	losses = append(losses, clamped...)
	if sameConversation(sent, body) {
		return body, losses, nil
	}
	body, bound, err := anthropicmessages.DropUnboundThinking(body, model)
	if err != nil {
		return nil, nil, err
	}
	if bound {
		losses = append(losses, llm.Loss{Kind: llm.LossApproximated, Path: "thinking.block_binding",
			Detail: "pluxy changed the system prompt, tools or messages a replayed thinking block was signed with; sent with prefix_mismatch_behavior drop_block, so Anthropic drops the thinking blocks the change invalidates instead of refusing the request"})
	}
	return body, losses, nil
}

func fitTranslated(body []byte, model string) ([]byte, []llm.Loss, error) {
	body, losses, err := anthropicmessages.FitToolSchemas(body)
	if err != nil {
		return nil, nil, err
	}
	body, _, err = anthropicmessages.DropUnboundThinking(body, model)
	return body, losses, err
}

func sameConversation(a, b []byte) bool {
	parts := func(body []byte) []any {
		m := jsonObject(body)
		out := make([]any, 0, 3)
		for _, key := range []string{"system", "tools", "messages"} {
			var v any
			_ = json.Unmarshal(m[key], &v)
			out = append(out, withoutCacheControl(v))
		}
		return out
	}
	return reflect.DeepEqual(parts(a), parts(b))
}

func withoutCacheControl(v any) any {
	switch v := v.(type) {
	case map[string]any:
		delete(v, "cache_control")
		for k, item := range v {
			v[k] = withoutCacheControl(item)
		}
	case []any:
		for i, item := range v {
			v[i] = withoutCacheControl(item)
		}
	}
	return v
}
