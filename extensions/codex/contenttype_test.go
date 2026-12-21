package main

import (
	"io"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/extensions/codex/codextest"
	"github.com/stdotwork/pluxy/internal/host"
	"github.com/stdotwork/pluxy/sdk/conformance"
	"github.com/stdotwork/pluxy/sdk/llm"
)

func TestCodexReadsAStreamThatNamesNoContentType(t *testing.T) {
	manifest := conformance.BuildExtension(t, "pluxy-extension.json", ".")
	ext, err := host.Start(manifest, host.Options{Log: io.Discard})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(ext.Stop)
	srv := codextest.New(t)
	srv.NoContentType = true
	for _, stream := range []bool{false, true} {
		req := llm.Request{Model: "gpt-6.1-sol", Stream: stream, Items: []llm.Item{
			{Type: llm.ItemTypeMessage, Role: llm.RoleUser, Content: []llm.Part{{Type: llm.PartText, Text: "hi"}}},
		}}
		evs := collectEvents(ext.Generate(t.Context(), testAccount(srv, subscription(srv.IssueToken("text"), "")), req))
		var text strings.Builder
		for _, ev := range evs {
			if ev.Type == llm.EventTextDelta {
				text.WriteString(ev.Delta)
			}
		}
		last := evs[len(evs)-1]
		if last.Type != llm.EventFinish {
			t.Errorf("stream=%v: reply ended with %s %+v, want a finish", stream, last.Type, last.Error)
		}
		if text.String() != "Hello from the conformance kit." {
			t.Errorf("stream=%v: text %q, want the streamed reply", stream, text.String())
		}
	}
}
