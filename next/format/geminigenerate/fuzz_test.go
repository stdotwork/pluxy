package geminigenerate_test

import (
	"io"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/format/formattest"
	"github.com/stdotwork/pluxy/next/format/geminigenerate"
	"github.com/stdotwork/pluxy/next/llm"
)

func isGenerateRoute(route string) bool {
	return strings.HasPrefix(route, "/v1beta/models/") && (strings.HasSuffix(route, ":generateContent") || strings.HasSuffix(route, ":streamGenerateContent"))
}

func FuzzParseRequest(f *testing.F) {
	parse := func(body []byte) (llm.Request, error) { return geminigenerate.ParseRequest("gemini-x", true, body) }
	formattest.FuzzParse(f, "../..", isGenerateRoute, parse, geminigenerate.EncodeRequest)
}

func FuzzStreamDecoder(f *testing.F) {
	formattest.FuzzStreamDecoder(f, "../..", llm.FormatGeminiGenerate, func(w io.Writer) formattest.EventWriter { return geminigenerate.NewStreamWriter(w) })
}
