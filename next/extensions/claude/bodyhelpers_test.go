package main

import (
	"github.com/stdotwork/pluxy/next/format/anthropicmessages"
	"github.com/stdotwork/pluxy/next/llm"
)

func buildBody(req llm.Request) ([]byte, *llm.Translation, error) {
	return buildBodyWithTTL(req, cacheTTL5m)
}

func buildBodyWithTTL(req llm.Request, cacheTTL string) ([]byte, *llm.Translation, error) {
	return buildBodyWith(req, cacheTTL, serviceOptions(anthropicmessages.EncodeOptions{}, req, defaultBaseURL))
}

func buildBodyWith(req llm.Request, cacheTTL string, opts anthropicmessages.EncodeOptions) ([]byte, *llm.Translation, error) {
	return buildBodyFor(req, settings{CacheTTL: cacheTTL}, opts)
}
