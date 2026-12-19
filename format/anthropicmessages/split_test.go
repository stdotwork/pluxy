package anthropicmessages_test

import (
	"io"
	"testing"

	"github.com/stdotwork/pluxy/format/anthropicmessages"
	"github.com/stdotwork/pluxy/format/formattest"
	"github.com/stdotwork/pluxy/llm"
)

func TestStreamSplits(t *testing.T) {
	formattest.CheckStreamSplits(t, "../..", llm.FormatAnthropicMessages, func(w io.Writer) formattest.EventWriter { return anthropicmessages.NewStreamWriter(w) })
}
