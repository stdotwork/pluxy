package xaitest

import (
	"net/http"
)

var modelListPaths = map[string]bool{
	"/v1/language-models":         true,
	"/v1/image-generation-models": true,
	"/v1/video-generation-models": true,
	"/v1/embedding-models":        true,
}

func modelListBody(r *http.Request) string {
	if r.Header.Get("x-grok-client-identifier") == "grok-shell" {
		return CLIModelsBody
	}
	switch r.URL.Path {
	case "/v1/language-models":
		return LanguageModelsBody
	case "/v1/image-generation-models":
		return ImageModelsBody
	case "/v1/video-generation-models":
		return VideoModelsBody
	case "/v1/embedding-models":
		return EmbeddingModelsBody
	}
	return APIModelsBody
}

const (
	CLIModelsBody = `{"object":"list","data":[` +
		`{"id":"grok-4.7","object":"model","owned_by":"xAI","model":"grok-4.7","model_family":"xai","name":"Grok 4.7","description":"SpaceXAI's latest frontier model",` +
		`"context_window":256000,"context_windows":[256000,500000],"api_backend":"responses","reasoning_effort":"high","supports_reasoning_effort":true,` +
		`"reasoning_efforts":[{"id":"xhigh","value":"xhigh","label":"Extra High","default":false},{"id":"high","value":"high","label":"High","default":true},` +
		`{"id":"medium","value":"medium","label":"Medium","default":false},{"id":"low","value":"low","label":"Low","default":false}]},` +
		`{"id":"grok-4.5","object":"model","owned_by":"xAI","model":"grok-4.5","name":"Grok 4.5","description":"A coding model","context_window":500000,"api_backend":"responses",` +
		`"reasoning_effort":"high","supports_reasoning_effort":true,"reasoning_efforts":[{"id":"high","value":"high","default":true},{"id":"medium","value":"medium","default":false},{"id":"low","value":"low","default":false}]},` +
		`{"id":"grok-4.20-0309-non-reasoning","object":"model","owned_by":"xAI","model":"grok-4.20-0309-non-reasoning","name":"Grok 4.20 Non Reasoning","context_window":2000000,"api_backend":"responses","supports_reasoning_effort":false}]}`

	APIModelsBody = `{"object":"list","data":[` +
		`{"id":"grok-4.7","aliases":["grok-4.7-latest"],"created":1789948800,"object":"model","owned_by":"xai","context_length":500000,` +
		`"capabilities":{"reasoning_effort":["low","medium","high","xhigh"],"default_reasoning_effort":"high"}},` +
		`{"id":"grok-4.3","aliases":[],"created":1775606400,"object":"model","owned_by":"xai","context_length":1000000,` +
		`"capabilities":{"reasoning_effort":["none","low","medium"],"default_reasoning_effort":"low"}},` +
		`{"id":"grok-4.20-0309-non-reasoning","aliases":[],"created":1773014400,"object":"model","owned_by":"xai","context_length":2000000,"capabilities":{"reasoning_effort":[]}},` +
		`{"id":"grok-imagine-image","aliases":[],"created":1769472000,"object":"model","owned_by":"xai","context_length":1024,"image_price":200000000}]}`

	LanguageModelsBody = `{"models":[` +
		`{"id":"grok-4.7","aliases":["grok-4.7-latest"],"object":"model","owned_by":"xai","version":"1.0","input_modalities":["text","image"],"output_modalities":["text"],` +
		`"capabilities":{"reasoning_effort":["low","medium","high","xhigh"],"default_reasoning_effort":"high"}},` +
		`{"id":"grok-4.3","aliases":[],"object":"model","owned_by":"xai","version":"1.0","input_modalities":["text","image"],"output_modalities":["text"],` +
		`"capabilities":{"reasoning_effort":["none","low","medium"],"default_reasoning_effort":"low"}},` +
		`{"id":"grok-4.20-0309-non-reasoning","aliases":[],"object":"model","owned_by":"xai","version":"1.0","input_modalities":["text"],"output_modalities":["text"],` +
		`"capabilities":{"reasoning_effort":[]}}]}`

	ImageModelsBody = `{"models":[{"id":"grok-imagine-image","aliases":[],"object":"model","owned_by":"xai","version":"1.0.0","input_modalities":["text","image"],"output_modalities":["image"]}]}`

	EmbeddingModelsBody = `{"models":[{"id":"grok-embedding-1","fingerprint":"fp_xaitest","created":1775606400,"object":"model","owned_by":"xai","version":"1.0.0",` +
		`"input_modalities":["text"],"output_modalities":["embedding"],"prompt_text_token_price":100,"prompt_image_token_price":0,"aliases":["grok-embedding-latest"]}]}`

	VideoModelsBody = `{"models":[{"id":"grok-imagine-video","aliases":[],"object":"model","owned_by":"xai","version":"1.0.0","input_modalities":["text","image"],"output_modalities":["video"]}]}`
)
