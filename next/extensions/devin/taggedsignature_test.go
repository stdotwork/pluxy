package main

import (
	"bytes"
	"context"
	"encoding/json"
	"slices"
	"testing"

	"github.com/stdotwork/pluxy/next/extensions/devin/devintest"
	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
	"github.com/stdotwork/pluxy/next/sdk"
)

func TestTaggedSignatureNotSentToDevin(t *testing.T) {
	const blob = "R3JvayBibG9i"
	req := llm.Request{Model: "swe-2", Items: []llm.Item{
		userText("Hi"),
		{Type: llm.ItemTypeReasoning, Text: "Grok's reasoning", Origin: &llm.Origin{Format: llm.FormatAnthropicMessages, Path: "messages[1].content[0]",
			Raw: json.RawMessage(`{"signature":"grok#` + blob + `"}`)}},
		{Type: llm.ItemTypeMessage, Role: llm.RoleAssistant, Content: []llm.Part{{Type: llm.PartText, Text: "Hello."}}},
		userText("Again"),
	}}
	c, err := buildRequest(&req)
	if err != nil {
		t.Fatal(err)
	}
	if got := lossPaths(c); !slices.Contains(got, "messages[1].content[0].signature") {
		t.Errorf("dropped %v, want the tagged signature reported", got)
	}
	srv := devintest.New(t)
	err = chat(context.Background(), sdk.Call{Account: protocol.Account{Settings: srv.Settings(), Credential: tokenCredential(srv.Token())}, Request: req}, &recorder{})
	if err != nil {
		t.Fatal(err)
	}
	sent := srv.Requests()
	if len(sent) != 1 {
		t.Fatalf("%d requests sent, want 1", len(sent))
	}
	if msg := sent[0].Message; bytes.Contains(msg, []byte(blob)) || !bytes.Contains(msg, []byte("Grok's reasoning")) {
		t.Errorf("Devin request carries the Grok blob or lost the thinking text: %q", msg)
	}
}
