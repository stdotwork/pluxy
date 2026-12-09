package anthropicmessages_test

import (
	"io"
	"testing"

	"github.com/stdotwork/pluxy/next/format/anthropicmessages"
	"github.com/stdotwork/pluxy/next/format/formattest"
	"github.com/stdotwork/pluxy/next/llm"
)

func TestStreamSplits(t *testing.T) {
	formattest.CheckStreamSplits(t, "../..", llm.FormatAnthropicMessages, func(w io.Writer) formattest.EventWriter { return anthropicmessages.NewStreamWriter(w) })
}
