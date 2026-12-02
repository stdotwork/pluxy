package main

import (
	"encoding/json"
	"testing"

	"github.com/stdotwork/pluxy/next/conformance"
	"github.com/stdotwork/pluxy/next/protocol"
)

func TestConformance(t *testing.T) {
	manifest := conformance.BuildExtension(t, "pluxy-extension.json", ".")
	data, err := json.Marshal(protocol.UsageRecord{ID: "trace-1", Model: model, Provider: "pluxy/claude", Account: account})
	if err != nil {
		t.Fatal(err)
	}
	conformance.Run(t, conformance.Target{
		Manifest: manifest,
		Settings: []json.RawMessage{json.RawMessage(`{"keep_chats_warm":true,"max_chats":4,"keep_hours":2,"interval_minutes":50}`), json.RawMessage(`{"keep_chats_warm":false}`)},
		Events:   []protocol.Event{{Type: protocol.EventRequestFinished, Data: data}},
	})
}
