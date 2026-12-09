package openairesponses_test

import (
	"io"
	"testing"

	"github.com/stdotwork/pluxy/next/format/formattest"
	"github.com/stdotwork/pluxy/next/format/openairesponses"
	"github.com/stdotwork/pluxy/next/llm"
)

func FuzzParseRequest(f *testing.F) {
	formattest.FuzzParse(f, "../..", func(route string) bool { return route == "/v1/responses" }, openairesponses.ParseRequest, openairesponses.EncodeRequest)
}

func FuzzStreamDecoder(f *testing.F) {
	formattest.FuzzStreamDecoder(f, "../..", llm.FormatOpenAIResponses, func(w io.Writer) formattest.EventWriter { return openairesponses.NewStreamWriter(w, llm.Request{}) })
}
