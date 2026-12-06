package main

import (
	"encoding/json"
	"fmt"
	"strconv"

	"github.com/stdotwork/pluxy/next/llm"
)

func capOutputTokens(body []byte, limit int, tr *llm.Translation) []byte {
	if limit <= 0 {
		return body
	}
	var top map[string]json.RawMessage
	if json.Unmarshal(body, &top) != nil {
		return body
	}
	changed := false
	for _, configKey := range []string{"generationConfig", "generation_config"} {
		var config map[string]json.RawMessage
		if json.Unmarshal(top[configKey], &config) != nil {
			continue
		}
		lowered := false
		for _, key := range []string{"maxOutputTokens", "max_output_tokens"} {
			var asked json.Number
			if json.Unmarshal(config[key], &asked) != nil {
				continue
			}
			if n, err := asked.Float64(); err == nil && n > float64(limit) {
				config[key] = json.RawMessage(strconv.Itoa(limit))
				lowered = true
			}
		}
		if !lowered {
			continue
		}
		raw, err := marshalRaw(config)
		if err != nil {
			return body
		}
		top[configKey], changed = raw, true
	}
	if !changed {
		return body
	}
	out, err := marshalRaw(top)
	if err != nil {
		return body
	}
	if !tr.Passthrough {
		tr.Losses = llm.AddLoss(tr.Losses, llm.Loss{Kind: llm.LossApproximated, Path: "generationConfig.maxOutputTokens",
			Detail: fmt.Sprintf("lowered to the model's output limit of %d tokens", limit)})
	}
	return out
}
