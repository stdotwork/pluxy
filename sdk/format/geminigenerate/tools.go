package geminigenerate

import (
	"github.com/stdotwork/pluxy/sdk/format/internal/clienttools"
	"github.com/stdotwork/pluxy/sdk/format/internal/toolname"
	"github.com/stdotwork/pluxy/sdk/llm"
)

var toolNameRule = toolname.Rule{MaxLen: 128, ExtraBytes: ".:", FirstLetterOrUnderscore: true}

func ToolNames(req llm.Request) map[string]string { return toolNameRule.Map(req) }

func FunctionTools(req llm.Request) []llm.Tool {
	req, _ = clienttools.Lower(req)
	return req.Tools
}

func ToolName(names map[string]string, name string) string { return toolNameRule.Lookup(names, name) }
