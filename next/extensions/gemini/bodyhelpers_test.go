package main

import "github.com/stdotwork/pluxy/next/llm"

func buildBody(req llm.Request) ([]byte, *llm.Translation, error) {
	return buildBodyOn(req, settings{BaseURL: defaultBaseURL})
}
