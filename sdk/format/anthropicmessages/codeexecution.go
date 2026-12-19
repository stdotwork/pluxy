package anthropicmessages

import "encoding/json"

const (
	codeExecutionToolType = "code_execution_20250825"
	codeExecutionToolName = "code_execution"
)

func canonicalCodeExecutionTool() json.RawMessage {
	return json.RawMessage(`{"name":"` + codeExecutionToolName + `","type":"` + codeExecutionToolType + `"}`)
}
