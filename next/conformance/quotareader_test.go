package conformance

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"testing"

	"github.com/stdotwork/pluxy/next/protocol"
	"github.com/stdotwork/pluxy/next/sdk"
)

func serveFakeQuotaReader(withSettings bool) {
	used := 40.0
	ext := sdk.Extension{ID: "test/cap", Version: "0.1.0",
		Quota: func(context.Context, sdk.QuotaCall) (*protocol.Quota, error) {
			return &protocol.Quota{Limits: []protocol.QuotaLimit{{ID: "five_hour", Label: "5 hours", UsedPercent: &used}}}, nil
		},
	}
	if withSettings {
		ext.Configure = func(context.Context, json.RawMessage) error { return nil }
	}
	err := sdk.Serve(ext)
	if err != nil {
		fmt.Fprintln(os.Stderr, "quota reader:", err)
		os.Exit(1)
	}
	os.Exit(0)
}

func TestAQuotaReaderPassesTheKit(t *testing.T) {
	Run(t, Target{Manifest: fakeCapabilitiesManifest(t, "quota-reader"), Prepare: func(*testing.T, Scenario) Setup { return Setup{} }})
}

func TestAQuotaReaderThatTakesSettingsPassesTheKitsAttachChecks(t *testing.T) {
	Run(t, Target{Manifest: fakeCapabilitiesManifest(t, "quota-reader-settings"), Prepare: func(*testing.T, Scenario) Setup { return Setup{} }})
}
