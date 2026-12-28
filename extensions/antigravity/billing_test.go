package main

import (
	"encoding/json"
	"testing"

	"github.com/stdotwork/pluxy/extensions/internal/billingtest"
	"github.com/stdotwork/pluxy/sdk/llm"
)

func TestClaudeCodeBillingLineIsNotSent(t *testing.T) {
	billingtest.Check(t, func(req llm.Request) (string, error) {
		built, err := buildBody(req, modelMeta{})
		if err != nil {
			return "", err
		}
		out, err := json.Marshal(built.inner)
		return string(out), err
	})
}
