package main

import (
	"testing"

	"github.com/stdotwork/pluxy/extensions/internal/billingtest"
	"github.com/stdotwork/pluxy/sdk/llm"
)

func TestClaudeCodeBillingLineIsNotSent(t *testing.T) {
	billingtest.Check(t, func(req llm.Request) (string, error) {
		out, _, err := buildBody(req)
		return string(out), err
	})
}
