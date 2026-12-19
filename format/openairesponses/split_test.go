package openairesponses_test

import (
	"io"
	"testing"

	"github.com/stdotwork/pluxy/format/formattest"
	"github.com/stdotwork/pluxy/format/openairesponses"
	"github.com/stdotwork/pluxy/llm"
)

func TestStreamSplits(t *testing.T) {
	formattest.CheckStreamSplits(t, "../..", llm.FormatOpenAIResponses, func(w io.Writer) formattest.EventWriter { return openairesponses.NewStreamWriter(w, llm.Request{}) })
}
