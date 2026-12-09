package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"testing"

	"github.com/stdotwork/pluxy/next/conformance"
	"github.com/stdotwork/pluxy/next/extensions/kimi/kimitest"
	"github.com/stdotwork/pluxy/next/internal/host"
	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
)

func TestWholeMessageCarriesStreamEventsOnlyForAClientThatStreams(t *testing.T) {
	srv := kimitest.New(t)
	srv.Generate = func(w http.ResponseWriter, _ *http.Request, _ kimitest.Request) {
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"id":"msg_1","type":"message","role":"assistant","model":"kimi-k3","content":[{"type":"text","text":"Hi"}],"stop_reason":"end_turn","stop_sequence":null,"usage":{"input_tokens":1,"output_tokens":1}}`)
	}
	ext, err := host.Start(conformance.BuildExtension(t, "pluxy-extension.json", "."), host.Options{Log: io.Discard})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(ext.Stop)
	access, _ := srv.Grant()
	acct := protocol.Account{ID: "a", Settings: srv.Settings(), Credential: &protocol.Credential{Kind: protocol.CredentialOAuth, AccessToken: access}}
	for _, streams := range []bool{false, true} {
		body := fmt.Sprintf(`{"model":"kimi-k3","max_tokens":16,"stream":%v,"messages":[{"role":"user","content":"hi"}]}`, streams)
		s := ext.Generate(context.Background(), acct, llm.Request{Model: "kimi-k3", Stream: streams,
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
