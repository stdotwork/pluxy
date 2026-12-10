package openaichat

import (
	"github.com/stdotwork/pluxy/next/format/internal/toolname"
	"github.com/stdotwork/pluxy/next/llm"
)

var toolNameRule = toolname.Rule{MaxLen: 64}

func ToolNames(req llm.Request) map[string]string { return toolNameRule.Map(req) }

func ToolName(names map[string]string, name string) string { return toolNameRule.Lookup(names, name) }
