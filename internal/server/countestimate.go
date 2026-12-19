package server

import (
	"github.com/stdotwork/pluxy/internal/tokenest"
	"github.com/stdotwork/pluxy/sdk/llm"
)

func estimateInputTokens(req llm.Request) int64 {
	return tokenest.Request(req)
}

func estimateText(req llm.Request) string {
	return tokenest.RequestText(req)
}
