package openairesponses

import (
	"encoding/json"

	"github.com/stdotwork/pluxy/internal/jsonscan"
	"github.com/stdotwork/pluxy/sdk/format/internal/rawjson"
	"github.com/stdotwork/pluxy/sdk/llm"
)

func canonicalCodeExecutionTool() json.RawMessage {
	return json.RawMessage(`{"type":"code_interpreter","container":{"type":"auto"}}`)
}

// A code_interpreter_call returns outputs only when asked for through include:
// https://developers.openai.com/api/reference/resources/responses/create
const codeInterpreterOutputs = "code_interpreter_call.outputs"

func withInclude(client *llm.Origin, value string) []json.RawMessage {
	var out []json.RawMessage
	if client != nil && client.Format == format {
		_ = jsonscan.Unmarshal(rawjson.Object(client.Raw)["include"], &out)
	}
	want, _ := jsonscan.Marshal(value)
	for _, v := range out {
		var s string
		if jsonscan.Unmarshal(v, &s) == nil && s == value {
			return out
		}
	}
	return append(out, want)
}
