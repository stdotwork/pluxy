package openaichat_test

import (
	"io"
	"testing"

	"github.com/stdotwork/pluxy/format/formattest"
	"github.com/stdotwork/pluxy/format/openaichat"
	"github.com/stdotwork/pluxy/llm"
)

func TestStreamSplits(t *testing.T) {
	formattest.CheckStreamSplits(t, "../..", llm.FormatOpenAIChat, func(w io.Writer) formattest.EventWriter { return openaichat.NewStreamWriter(w, true) })
}
