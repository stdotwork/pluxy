package main

import (
	"encoding/json"
	"testing"

	"github.com/stdotwork/pluxy/next/conformance"
)

func TestConformance(t *testing.T) {
	manifest := conformance.BuildExtension(t, "pluxy-extension.json", ".")
	conformance.Run(t, conformance.Target{
		Manifest: manifest,
		Settings: []json.RawMessage{json.RawMessage(`{"strong":"claude-opus-5-5","fast":"claude-sonnet-5-5","long_prompt":2000}`)},
	})
}
