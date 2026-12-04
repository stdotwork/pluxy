package main

import (
	"encoding/json"
	"net/url"
	"slices"
	"strings"

	"github.com/stdotwork/pluxy/next/protocol"
)

type listedModel struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	DisplayName string `json:"display_name"`
	Description string `json:"description"`
	Created     int64  `json:"created"`
	OwnedBy     string `json:"owned_by"`

	ContextLength    int `json:"context_length"`
	ContextWindow    int `json:"context_window"`
	MaxContextLength int `json:"max_context_length"`
	MaxModelLen      int `json:"max_model_len"`
	MaxOutputTokens  int `json:"max_output_tokens"`
	TopProvider      *struct {
		ContextLength       int `json:"context_length"`
		MaxCompletionTokens int `json:"max_completion_tokens"`
	} `json:"top_provider"`
	Meta *struct {
		ContextTrain int `json:"n_ctx_train"`
	} `json:"meta"`

	Architecture *struct {
		InputModalities  []string `json:"input_modalities"`
		OutputModalities []string `json:"output_modalities"`
	} `json:"architecture"`
	InputModalities  []string `json:"input_modalities"`
	OutputModalities []string `json:"output_modalities"`

	SupportedParameters []string `json:"supported_parameters"`
}

func openRouterModelsQuery(baseURL string) string {
	if u, err := url.Parse(baseURL); err == nil && u.Hostname() == "openrouter.ai" {
		return "output_modalities=all"
	}
	return ""
}

func decodeListedModel(raw json.RawMessage) listedModel {
	var item listedModel
	if err := json.Unmarshal(raw, &item); err != nil {
		item = listedModel{}
		var idOnly struct {
			ID string `json:"id"`
		}
		_ = json.Unmarshal(raw, &idOnly)
		item.ID = idOnly.ID
	}
	return item
}

func (item listedModel) protocolModel() protocol.Model {
	m := protocol.Model{
		ID:          strings.TrimSpace(item.ID),
		DisplayName: strings.TrimSpace(cmpFirst(item.DisplayName, item.Name)),
		Description: strings.TrimSpace(item.Description),
		Created:     max(item.Created, 0),
		OwnedBy:     strings.TrimSpace(item.OwnedBy),
	}
	var topContext, topOutput, trainContext int
	if item.TopProvider != nil {
		topContext, topOutput = item.TopProvider.ContextLength, item.TopProvider.MaxCompletionTokens
	}
	if item.Meta != nil {
		trainContext = item.Meta.ContextTrain
	}
	m.ContextLength = firstPositive(item.ContextLength, item.ContextWindow, item.MaxContextLength, item.MaxModelLen, topContext, trainContext)
	m.MaxCompletionTokens = firstPositive(topOutput, item.MaxOutputTokens)

	in, out := item.InputModalities, item.OutputModalities
	if item.Architecture != nil {
		in, out = cmpSlice(in, item.Architecture.InputModalities), cmpSlice(out, item.Architecture.OutputModalities)
	}
	m.InputModalities, m.OutputModalities = normalizeModalities(in), normalizeModalities(out)
	m.Capabilities = item.capabilities(m.InputModalities)
	return m
}

func (item listedModel) capabilities(inputs []string) *protocol.ModelCapabilities {
	if len(item.SupportedParameters) == 0 {
		return nil
	}
	return &protocol.ModelCapabilities{
		Tools:            slices.Contains(item.SupportedParameters, "tools"),
		StructuredOutput: slices.Contains(item.SupportedParameters, "structured_outputs"),
		Vision:           slices.Contains(inputs, "image"),
		PDF:              slices.Contains(inputs, "pdf"),
		Reasoning:        slices.Contains(item.SupportedParameters, "reasoning"),
	}
}

func normalizeModalities(in []string) []string {
	var out []string
	for _, name := range in {
		name = strings.ToLower(strings.TrimSpace(name))
		if name == "file" {
			name = "pdf"
		}
		if name != "" && !slices.Contains(out, name) {
			out = append(out, name)
		}
	}
	return out
}

func firstPositive(values ...int) int {
	for _, v := range values {
		if v > 0 {
			return v
		}
	}
	return 0
}

func cmpFirst(a, b string) string {
	if strings.TrimSpace(a) != "" {
		return a
	}
	return b
}

func cmpSlice(a, b []string) []string {
	if len(a) > 0 {
		return a
	}
	return b
}
