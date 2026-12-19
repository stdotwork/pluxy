package openairesponses_test

import (
	"io"
	"testing"

	"github.com/stdotwork/pluxy/sdk/format/formattest"
	"github.com/stdotwork/pluxy/sdk/format/openairesponses"
	"github.com/stdotwork/pluxy/sdk/llm"
)

func FuzzParseRequest(f *testing.F) {
	formattest.FuzzParse(f, "../../..", llm.FormatOpenAIResponses, openairesponses.ParseRequest, openairesponses.EncodeRequest)
}

func FuzzStreamDecoder(f *testing.F) {
	formattest.FuzzStreamDecoder(f, "../../..", llm.FormatOpenAIResponses, func(w io.Writer) formattest.EventWriter { return openairesponses.NewStreamWriter(w, llm.Request{}) })
}
