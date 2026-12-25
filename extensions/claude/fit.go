package main

import (
	"bytes"
	"encoding/json"
	"reflect"
	"strconv"

	"github.com/stdotwork/pluxy/internal/jsonscan"
	"github.com/stdotwork/pluxy/sdk/format/anthropicmessages"
	"github.com/stdotwork/pluxy/sdk/llm"
)

func clampMaxTokens(body []byte, model string, listed map[string]int) ([]byte, []llm.Loss, error) {
	limit, ok := maxOutputTokens(model, listed)
	if !ok || !mayExceed(body, limit) {
		return body, nil, nil
	}
	return clampTo(body, limit)
}

func clampTo(body []byte, limit int) ([]byte, []llm.Loss, error) {
	var m map[string]json.RawMessage
	if err := jsonscan.UnmarshalValid(body, &m); err != nil {
		return nil, nil, err
	}
	var asked int
	if jsonscan.UnmarshalValid(m["max_tokens"], &asked) != nil || asked <= limit {
		return body, nil, nil
	}
	m["max_tokens"], _ = jsonscan.Marshal(limit)
	losses := []llm.Loss{{Kind: llm.LossApproximated, Path: "max_tokens",
		Detail: "this model writes at most " + strconv.Itoa(limit) + " output tokens and refuses a higher max_tokens; sent as " + strconv.Itoa(limit)}}
	thinking := jsonObject(m["thinking"])
	var budget int
	if jsonscan.UnmarshalValid(thinking["budget_tokens"], &budget) == nil && budget >= limit {
		thinking["budget_tokens"], _ = jsonscan.Marshal(limit - 1)
		m["thinking"], _ = jsonscan.Marshal(thinking)
		losses = append(losses, llm.Loss{Kind: llm.LossApproximated, Path: "thinking.budget_tokens",
			Detail: "the thinking budget must be below max_tokens; sent as " + strconv.Itoa(limit-1)})
	}
	out, err := jsonscan.Marshal(m)
	return out, losses, err
}

func mayExceed(body []byte, limit int) bool {
	var space [16]jsonscan.Member
	members := jsonscan.AppendMembers(space[:0], body)
	if len(members) == 0 {
		return true
	}
	var asked []byte
	for _, m := range members {
		switch {
		case bytes.IndexByte(m.Key, '\\') >= 0:
			return true
		case string(m.Key) == `"max_tokens"`:
			asked = m.Value
		}
	}
	var n int
	return jsonscan.UnmarshalValid(asked, &n) == nil && n > limit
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
	if bytes.Equal(sent, body) {
		return body, losses, nil
	}
	unbound, bound, err := anthropicmessages.DropUnboundThinking(body, model)
	if err != nil {
		return nil, nil, err
	}
	if bound && !sameConversation(sent, body) {
		body = unbound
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
	if bytes.Equal(a, b) {
		return true
	}
	ma, mb := jsonObject(a), jsonObject(b)
	for _, key := range []string{"system", "tools", "messages"} {
		if !bytes.Equal(ma[key], mb[key]) && !reflect.DeepEqual(conversationPart(ma[key]), conversationPart(mb[key])) {
			return false
		}
	}
	return true
}

func conversationPart(raw json.RawMessage) any {
	var v any
	_ = jsonscan.UnmarshalValid(raw, &v)
	return withoutCacheControl(v)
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
