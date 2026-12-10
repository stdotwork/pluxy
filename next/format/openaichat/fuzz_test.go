package openaichat_test

import (
	"io"
	"testing"

	"github.com/stdotwork/pluxy/next/format/formattest"
	"github.com/stdotwork/pluxy/next/format/openaichat"
	"github.com/stdotwork/pluxy/next/llm"
)

func FuzzParseRequest(f *testing.F) {
	formattest.FuzzParse(f, "../..", func(route string) bool { return route == "/v1/chat/completions" }, openaichat.ParseRequest, openaichat.EncodeRequest)
}

func FuzzParseCompletionsRequest(f *testing.F) {
	formattest.FuzzParse(f, "../..", func(route string) bool { return route == "/v1/completions" }, openaichat.ParseCompletionsRequest, openaichat.EncodeRequest)
}

func FuzzStreamDecoder(f *testing.F) {
	formattest.FuzzStreamDecoder(f, "../..", llm.FormatOpenAIChat, func(w io.Writer) formattest.EventWriter { return openaichat.NewStreamWriter(w, true) })
}
