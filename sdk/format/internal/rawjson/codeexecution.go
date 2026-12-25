package rawjson

import "github.com/stdotwork/pluxy/sdk/llm"

func CodeExecutionLosses(t llm.Tool, fallbackPath, target string) []llm.Loss {
	p := toolPath(t, fallbackPath)
	m, format := originObject(t)
	if m == nil {
		return nil
	}
	var rules fieldRules
	switch format {
	case llm.FormatOpenAIResponses:
		container := fieldRules{
			"type":         keptIfString(func(s string) bool { return s == "" || s == "auto" }),
			"file_ids":     keptIf(false, isEmptyArray),
			"memory_limit": keptIf(false, isEmptyString),
		}
		rules = fieldRules{"type": kept, "container": container.object, "allowed_callers": keptIf(false, isEmptyArray)}
	case llm.FormatAnthropicMessages:
		rules = fieldRules{"type": kept, "name": kept, "allowed_callers": keptIf(false, isEmptyArray)}
	case llm.FormatGeminiGenerate:
		rules = fieldRules{"codeExecution": fieldsAt(p)}
	default:
		return nil
	}
	return toolLosses(target+" code execution", rules.lost(m, p))
}
