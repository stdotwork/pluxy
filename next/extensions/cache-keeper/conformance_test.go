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
		Settings: []json.RawMessage{json.RawMessage(`{"keep_chats_warm":true,"max_chats":4,"keep_hours":2,"interval_minutes":50}`), json.RawMessage(`{"keep_chats_warm":false}`),
			json.RawMessage(`{"start_windows":true,"start_hour":0,"end_hour":0,"end_grace_minutes":0,"grace_seconds":3,"retry_minutes":5,"backoff_multiplier":3,"max_failures":3,"hold_seconds":60,"window_choices":"{\"extensions\":{\"pluxy/claude\":{}}}"}`)},
		Events: []protocol.Event{{Type: protocol.EventRequestFinished, Data: data}, {Type: protocol.EventAccountChanged, Data: json.RawMessage(`{"id":"claude-1"}`)}},
	})
}
