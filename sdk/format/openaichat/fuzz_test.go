package openaichat_test

import (
	"io"
	"testing"

	"github.com/stdotwork/pluxy/sdk/format/formattest"
	"github.com/stdotwork/pluxy/sdk/format/openaichat"
	"github.com/stdotwork/pluxy/sdk/llm"
)

func FuzzParseRequest(f *testing.F) {
	formattest.FuzzParse(f, "../../..", llm.FormatOpenAIChat, openaichat.ParseRequest, openaichat.EncodeRequest)
}

func FuzzParseCompletionsRequest(f *testing.F) {
	formattest.FuzzParse(f, "../../..", formattest.FormatCompletions, openaichat.ParseCompletionsRequest, openaichat.EncodeRequest)
}

func FuzzStreamDecoder(f *testing.F) {
	formattest.FuzzStreamDecoder(f, "../../..", llm.FormatOpenAIChat, func(w io.Writer) formattest.EventWriter { return openaichat.NewStreamWriter(w, true) })
}
