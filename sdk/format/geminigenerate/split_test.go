package geminigenerate_test

import (
	"io"
	"testing"

	"github.com/stdotwork/pluxy/sdk/format/formattest"
	"github.com/stdotwork/pluxy/sdk/format/geminigenerate"
	"github.com/stdotwork/pluxy/sdk/llm"
)

func TestStreamSplits(t *testing.T) {
	formattest.CheckStreamSplits(t, "../../..", llm.FormatGeminiGenerate, func(w io.Writer) formattest.EventWriter { return geminigenerate.NewStreamWriter(w) })
}
