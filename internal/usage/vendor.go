package usage

import (
	"cmp"
	"encoding/json"
	"strings"

	"github.com/stdotwork/pluxy/sdk/llm"
)

type billable struct {
	audioIn, audioOut, imageIn, imageCached int64
	web, files, code                        int
}

type breakdown struct {
	Audio  int64 `json:"audio_tokens"`
	Image  int64 `json:"image_tokens"`
	Cached struct {
		Image int64 `json:"image_tokens"`
	} `json:"cached_tokens_details"`
}

type receipt struct {
	Service string `json:"service_tier"`
	Speed   string `json:"speed"`
	Output  []struct {
		Type string `json:"type"`
	} `json:"output"`
}

func (e *Event) NoteCharges(u *llm.Usage, finish json.RawMessage) {
	if u == nil {
		return
	}
	var d struct {
		Input      breakdown `json:"input_tokens_details"`
		Prompt     breakdown `json:"prompt_tokens_details"`
		Output     breakdown `json:"output_tokens_details"`
		Completion breakdown `json:"completion_tokens_details"`
		Service    string    `json:"service_tier"`
		Speed      string    `json:"speed"`
		Tools      struct {
			Search int `json:"web_search_requests"`
		} `json:"server_tool_use"`
	}
	if len(u.Raw) > 0 {
		_ = json.Unmarshal(u.Raw, &d)
	}
	b := billable{audioIn: max(0, d.Input.Audio, d.Prompt.Audio), audioOut: max(0, d.Output.Audio, d.Completion.Audio), imageIn: max(0, d.Input.Image), imageCached: max(0, d.Input.Cached.Image), web: max(0, d.Tools.Search)}
	var result struct {
		receipt
		Response *receipt `json:"response"`
	}
	if len(finish) > 0 && json.Unmarshal(finish, &result) == nil {
		if result.Response != nil {
			result.receipt = *result.Response
		}
		for _, item := range result.Output {
			switch item.Type {
			case "web_search_call":
				b.web++
			case "file_search_call":
				b.files++
			case "code_interpreter_call":
				b.code++
			}
		}
	}
	e.ServiceTier = llm.CanonicalServiceTier(cmp.Or(result.Speed, d.Speed, result.Service, d.Service, e.ServiceTier))
	switch e.ServiceTier {
	case "", "standard", "standard_only", "default", "auto", "batch", "priority", "flex", "ultrafast", "scale":
	default:
		e.ServiceTier = "unknown"
	}
	e.bill = b
}

func (e *Event) NoteResponse(info *llm.ResponseInfo) {
	if info == nil {
		return
	}
	for _, path := range info.Translation.DroppedPaths() {
		if path == "service_tier" || path == "serviceTier" || path == "speed" {
			e.ServiceTier = ""
		}
	}
	var r struct {
		Tier string `json:"service_tier"`
	}
	if len(info.Raw) > 0 && json.Unmarshal(info.Raw, &r) == nil && r.Tier != "" {
		switch r.Tier {
		case "default", "priority", "fast", "flex", "ultrafast", "scale", "auto", "batch":
			e.ServiceTier = llm.CanonicalServiceTier(r.Tier)
		}
	}
}

func (p Price) Factor(tier string) (float64, bool) {
	if p.Provider == "google" && p.Model == "gemini-3.8-flash" {
		switch tier {
		case "batch", "flex":
			return .5, true
		case "priority":
			return 1.8, true
		}
	}
	if p.Provider == "xai" && strings.HasPrefix(p.Model, "grok-4") {
		if tier == "priority" {
			return 2, true
		}
		if tier == "batch" {
			switch p.Model {
			case "grok-4.7", "grok-4.6", "grok-4.5", "grok-4.3", "grok-4.20-multi-agent-0309", "grok-4.20-0309-reasoning", "grok-4.20-0309-non-reasoning":
				return .8, true
			}
		}
	}
	switch llm.CanonicalServiceTier(tier) {
	case "", "standard", "standard_only", "default", "auto":
		return 1, true
	case "batch":
		if p.Provider == "openai" || p.Provider == "anthropic" {
			return .5, true
		}
	case "flex":
		if p.Provider == "openai" && (strings.HasPrefix(p.Model, "gpt-5") || p.Model == "gpt-6.1-terra" || p.Model == "gpt-6-luna") {
			return .5, true
		}
	case "priority":
		if p.Provider == "openai" && (strings.HasPrefix(p.Model, "gpt-6") || p.Model == "gpt-5.6-sol") {
			return 2, true
		}
	case "ultrafast":
		if p.Provider == "openai" && (p.Model == "gpt-6.2-sol" || p.Model == "gpt-6.2-astra") {
			return 3, true
		}
	}
	return 0, false
}

func (e *Event) vendorCost(p Price, base float64, applied *AppliedPrice) (float64, string) {
	b := e.bill
	factor, ok := p.Factor(e.ServiceTier)
	if !ok {
		return 0, "tier"
	}
	if factor != 1 {
		applied.Multiplier = factor
	}
	if b.audioIn > 0 || b.audioOut > 0 {
		if p.Provider != "openai" || p.Model != "gpt-audio" || b.audioIn > deref(e.Tokens.Input) || b.audioOut > deref(e.Tokens.Output) || deref(e.Tokens.Cached) > 0 {
			return 0, "audio"
		}
		applied.MediaUSD = (float64(b.audioIn)*(32-applied.Input) + float64(b.audioOut)*(64-applied.Output)) / 1e6
	}
	if b.imageIn > 0 && p.Provider == "openai" && p.Model == "gpt-image-1" {
		if b.imageIn > deref(e.Tokens.Input) || b.imageCached > b.imageIn || b.imageCached > deref(e.Tokens.Cached) {
			return 0, "image"
		}
		applied.MediaUSD += (float64(b.imageIn-b.imageCached)*(10-applied.Input) + float64(b.imageCached)*(2.5-rateOr(applied.CacheRead, applied.Input))) / 1e6
	}
	if b.web > 0 || b.files > 0 || b.code > 0 {
		switch p.Provider {
		case "openai", "anthropic":
			if b.code > 0 || p.Provider == "anthropic" && b.files > 0 {
				return 0, "tool"
			}
			applied.ToolsUSD = float64(b.web)*.01 + float64(b.files)*.0025
		case "xai":
			applied.ToolsUSD = float64(b.web)*.005 + float64(b.code)*.005 + float64(b.files)*.0025
		default:
			return 0, "tool"
		}
	}
	return roundUSD((base+applied.MediaUSD)*factor + applied.ToolsUSD), ""
}
