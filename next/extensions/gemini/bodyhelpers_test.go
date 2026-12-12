package main

import (
	"encoding/json"
	"testing"

	"github.com/stdotwork/pluxy/next/llm"
)

func buildBody(req llm.Request) ([]byte, *llm.Translation, error) {
	return buildBodyOn(req, settings{BaseURL: defaultBaseURL})
}

func mustUnmarshal(t testing.TB, data []byte, v any) {
	t.Helper()
	if err := json.Unmarshal(data, v); err != nil {
		t.Fatalf("not JSON: %v: %s", err, data)
	}
}
