package geminigenerate_test

import (
	"io"
	"testing"

	"github.com/stdotwork/pluxy/sdk/format/formattest"
	"github.com/stdotwork/pluxy/sdk/format/geminigenerate"
	"github.com/stdotwork/pluxy/sdk/llm"
)

func FuzzParseRequest(f *testing.F) {
	parse := func(body []byte) (llm.Request, error) { return geminigenerate.ParseRequest("gemini-x", true, body) }
	formattest.FuzzParse(f, "../../..", llm.FormatGeminiGenerate, parse, func(in llm.Request) ([]byte, []llm.Loss, error) {
		return geminigenerate.EncodeRequestWith(in, geminigenerate.EncodeOptions{})
	})
}

func FuzzStreamDecoder(f *testing.F) {
	formattest.FuzzStreamDecoder(f, "../../..", llm.FormatGeminiGenerate, func(w io.Writer) formattest.EventWriter { return geminigenerate.NewStreamWriter(w) })
}
