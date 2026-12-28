package main

import (
	"slices"
	"strings"
	"sync"

	"github.com/stdotwork/pluxy/sdk/llm"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

type effortSupport struct {
	levels []string
}

var accountEfforts = struct {
	sync.Mutex
	byAccount map[string]map[string]effortSupport
}{byAccount: map[string]map[string]effortSupport{}}

func rememberEfforts(accountID string, pulled []protocol.Model, aliases map[string]string) {
	known := effortsOf(pulled)
	for alias, id := range aliases {
		if s, ok := known[id]; ok {
			known[alias] = s
		}
	}
	accountEfforts.Lock()
	accountEfforts.byAccount[accountID] = known
	accountEfforts.Unlock()
}

func effortsOf(list []protocol.Model) map[string]effortSupport {
	out := map[string]effortSupport{}
	for _, m := range list {
		if m.Capabilities != nil {
			out[strings.ToLower(m.ID)] = effortSupport{levels: m.Capabilities.ReasoningLevels}
		}
	}
	return out
}

var embeddedEfforts = func() map[string]effortSupport {
	list, err := embeddedModels()
	if err != nil {
		return nil
	}
	return effortsOf(list.Models)
}()

func effortSupportOf(accountID, model string) (effortSupport, bool) {
	model = strings.ToLower(strings.TrimSpace(model))
	accountEfforts.Lock()
	s, ok := accountEfforts.byAccount[accountID][model]
	accountEfforts.Unlock()
	if ok {
		return s, true
	}
	s, ok = embeddedEfforts[model]
	return s, ok
}

func fitEffort(body []byte, accountID string, req llm.Request) ([]byte, []llm.Loss, error) {
	m, err := decodeObject(body)
	if err != nil {
		return body, nil, nil
	}
	reasoning, _ := m["reasoning"].(map[string]any)
	effort, _ := reasoning["effort"].(string)
	suffix := req.Options.ThinkingSuffix
	if suffix != "" {
		effort = llm.ThinkingEffort(suffix)
	}
	effort = strings.ToLower(strings.TrimSpace(effort))
	if effort == "" {
		return body, nil, nil
	}
	fitted, loss := fittedEffort(effort, accountID, req.Model)
	var losses []llm.Loss
	if loss != "" {
		kind := llm.LossApproximated
		if fitted == "" {
			kind = llm.LossDropped
		}
		losses = []llm.Loss{{Kind: kind, Path: "reasoning.effort", Detail: loss}}
		if kind == llm.LossDropped && req.DropPolicy == llm.DropReject {
			return nil, nil, droppedError(&llm.Translation{Losses: losses})
		}
	}
	if current, _ := reasoning["effort"].(string); fitted == current {
		return body, losses, nil
	}
	if reasoning == nil {
		reasoning = map[string]any{}
	}
	if fitted == "" {
		delete(reasoning, "effort")
	} else {
		reasoning["effort"] = fitted
	}
	if len(reasoning) == 0 {
		delete(m, "reasoning")
	} else {
		m["reasoning"] = reasoning
	}
	out, err := marshal(m)
	if err != nil {
		return nil, nil, err
	}
	return out, losses, nil
}

func fittedEffort(effort, accountID, model string) (fitted, loss string) {
	support, known := effortSupportOf(accountID, model)
	switch {
	case !known:
		if effort == "auto" {
			return "", ""
		}
		return effort, ""
	case effort == "auto":
		return "", ""
	case len(support.levels) == 0:
		return "", effort + " is not sent: " + model + " takes no reasoning effort"
	}
	to := nearestLevel(effort, support.levels)
	if to == effort {
		return effort, ""
	}
	return to, effort + " is not a reasoning level of " + model + "; sent " + to
}

func nearestLevel(effort string, levels []string) string {
	rank := slices.Index(effortOrder, effort)
	if rank < 0 {
		return effort
	}
	if slices.Contains(levels, effort) {
		return effort
	}
	var below, above string
	belowRank, aboveRank := -1, len(effortOrder)
	for _, l := range levels {
		r := slices.Index(effortOrder, l)
		switch {
		case r < 0, l == "none":
		case r < rank && r > belowRank:
			below, belowRank = l, r
		case r > rank && r < aboveRank:
			above, aboveRank = l, r
		}
	}
	switch {
	case effort != "none" && below != "":
		return below
	case above != "":
		return above
	case below != "":
		return below
	}
	return levels[0]
}
