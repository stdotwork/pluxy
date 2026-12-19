package openaichat_test

import (
	"io"
	"testing"

	"github.com/stdotwork/pluxy/sdk/format/formattest"
	"github.com/stdotwork/pluxy/sdk/format/openaichat"
	"github.com/stdotwork/pluxy/sdk/llm"
)

func TestStreamSplits(t *testing.T) {
	formattest.CheckStreamSplits(t, "../../..", llm.FormatOpenAIChat, func(w io.Writer) formattest.EventWriter { return openaichat.NewStreamWriter(w, true) })
}
