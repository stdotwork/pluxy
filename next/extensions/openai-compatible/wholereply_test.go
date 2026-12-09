package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stdotwork/pluxy/next/conformance"
	"github.com/stdotwork/pluxy/next/internal/host"
	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
)

func TestWholeMessageCarriesStreamEventsOnlyForAClientThatStreams(t *testing.T) {
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"id":"msg_1","type":"message","role":"assistant","model":"claude-test","content":[{"type":"text","text":"Hi"}],"stop_reason":"end_turn","stop_sequence":null,"usage":{"input_tokens":1,"output_tokens":1}}`)
	}))
	t.Cleanup(up.Close)
	ext, err := host.Start(conformance.BuildExtension(t, "pluxy-extension.json", "."), host.Options{Log: io.Discard})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(ext.Stop)
	acct := protocol.Account{ID: "a", Settings: json.RawMessage(`{"base_url":"` + up.URL + `/v1","wire_api":"messages"}`),
		Credential: &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: "sk-test"}}
	for _, streams := range []bool{false, true} {
		body := fmt.Sprintf(`{"model":"claude-test","max_tokens":16,"stream":%v,"messages":[{"role":"user","content":"hi"}]}`, streams)
		s := ext.Generate(context.Background(), acct, llm.Request{Model: "claude-test", Stream: streams,
			Native: &llm.Native{Format: llm.FormatAnthropicMessages, Body: json.RawMessage(body)}})
		var delta llm.Event
		ev := s.Next()
		for ; !ev.Terminal(); ev = s.Next() {
			if ev.Type == llm.EventTextDelta {
				delta = ev
			}
		}
		s.Close()
		if ev.Type != llm.EventFinish || delta.Delta != "Hi" {
			t.Fatalf("client streams %v: terminal %+v, text delta %+v", streams, ev, delta)
		}
		if got := len(delta.Raw) > 0; got != streams {
			t.Errorf("client streams %v: text delta raw %s; want a raw only for a client that streams", streams, delta.Raw)
		}
	}
}
