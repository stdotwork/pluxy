package anthropicmessages_test

import (
	"io"
	"testing"

	"github.com/stdotwork/pluxy/format/anthropicmessages"
	"github.com/stdotwork/pluxy/format/formattest"
	"github.com/stdotwork/pluxy/llm"
)

func FuzzParseRequest(f *testing.F) {
	formattest.FuzzParse(f, "../..", llm.FormatAnthropicMessages, anthropicmessages.ParseRequest, anthropicmessages.EncodeRequest)
}

func FuzzStreamDecoder(f *testing.F) {
	formattest.FuzzStreamDecoder(f, "../..", llm.FormatAnthropicMessages, func(w io.Writer) formattest.EventWriter { return anthropicmessages.NewStreamWriter(w) })
}
