package geminigenerate_test

import (
	"io"
	"testing"

	"github.com/stdotwork/pluxy/format/formattest"
	"github.com/stdotwork/pluxy/format/geminigenerate"
	"github.com/stdotwork/pluxy/llm"
)

func TestStreamSplits(t *testing.T) {
	formattest.CheckStreamSplits(t, "../..", llm.FormatGeminiGenerate, func(w io.Writer) formattest.EventWriter { return geminigenerate.NewStreamWriter(w) })
}
