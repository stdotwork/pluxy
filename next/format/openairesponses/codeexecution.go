package openairesponses

import (
	"encoding/json"

	"github.com/stdotwork/pluxy/next/format/internal/rawjson"
	"github.com/stdotwork/pluxy/next/llm"
)

func canonicalCodeExecutionTool() json.RawMessage {
	return json.RawMessage(`{"type":"code_interpreter","container":{"type":"auto"}}`)
}

// codeInterpreterOutputs is the include value that makes a code_interpreter_call item carry its
// outputs. The Responses create reference lists it under include, and a call returns outputs only
// when it is asked for: https://developers.openai.com/api/reference/resources/responses/create
const codeInterpreterOutputs = "code_interpreter_call.outputs"

func withInclude(client *llm.Origin, value string) []json.RawMessage {
	var out []json.RawMessage
	if client != nil && client.Format == format {
		_ = json.Unmarshal(rawjson.Object(client.Raw)["include"], &out)
	}
	want, _ := json.Marshal(value)
	for _, v := range out {
		var s string
		if json.Unmarshal(v, &s) == nil && s == value {
			return out
		}
	}
	return append(out, want)
}
