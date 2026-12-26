package main

import (
	"encoding/json"
	"testing"

	"github.com/stdotwork/pluxy/internal/exttest"
	"github.com/stdotwork/pluxy/sdk/conformance"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

func TestConformance(t *testing.T) {
	manifest := exttest.Local(t)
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
