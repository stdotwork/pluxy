package anthropicmessages_test

import (
	"io"
	"testing"

	"github.com/stdotwork/pluxy/next/format/anthropicmessages"
	"github.com/stdotwork/pluxy/next/format/formattest"
	"github.com/stdotwork/pluxy/next/llm"
)

func FuzzParseRequest(f *testing.F) {
	formattest.FuzzParse(f, "../..", func(route string) bool { return route == "/v1/messages" }, anthropicmessages.ParseRequest, anthropicmessages.EncodeRequest)
}

func FuzzStreamDecoder(f *testing.F) {
	formattest.FuzzStreamDecoder(f, "../..", llm.FormatAnthropicMessages, func(w io.Writer) formattest.EventWriter { return anthropicmessages.NewStreamWriter(w) })
}
