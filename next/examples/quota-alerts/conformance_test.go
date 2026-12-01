package main

import (
	"encoding/json"
	"testing"

	"github.com/stdotwork/pluxy/next/conformance"
	"github.com/stdotwork/pluxy/next/protocol"
)

func TestConformance(t *testing.T) {
	manifest := conformance.BuildExtension(t, "pluxy-extension.json", ".")
	data, err := json.Marshal(reading("alpha-1", "", fiveHour(85, window1)))
	if err != nil {
		t.Fatal(err)
	}
	conformance.Run(t, conformance.Target{
		Manifest: manifest,
		Settings: []json.RawMessage{json.RawMessage(`{"low_percent":20}`)},
		Events:   []protocol.Event{{Type: protocol.EventQuotaUpdated, Data: data}},
		Calls:    []string{protocol.HostStateGet},
	})
}
