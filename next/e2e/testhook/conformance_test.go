package main

import (
	"encoding/json"
	"testing"

	"github.com/stdotwork/pluxy/next/conformance"
)

func TestConformance(t *testing.T) {
	for name, settings := range map[string]string{
		"switched off": `{}`,
		"switched on": `{"gate_pass_status":403,"gate_pass_message":"no","gate_refuse_status":429,"gate_refuse_message":"later",
			"replace_from":"Say hello.","replace_to":"Say hi.","skip_account":"conformance-account","header_name":"X-Test-Hook","header_value":"on"}`,
	} {
		t.Run(name, func(t *testing.T) {
			conformance.Run(t, conformance.Target{
				Manifest: conformance.BuildExtension(t, "pluxy-extension.json", "."),
				Settings: []json.RawMessage{json.RawMessage(settings)},
			})
		})
	}
}
