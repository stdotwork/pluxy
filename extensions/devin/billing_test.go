package main

import (
	"testing"

	"github.com/stdotwork/pluxy/extensions/internal/billingtest"
	"github.com/stdotwork/pluxy/sdk/llm"
)

func TestClaudeCodeBillingLineIsNotSent(t *testing.T) {
	billingtest.Check(t, func(req llm.Request) (string, error) {
		c, err := buildRequest(&req)
		if err != nil {
			return "", err
		}
		out := c.system
		for _, turn := range c.turns {
			out += "\n" + turn.content
		}
		return out, nil
	})
}
