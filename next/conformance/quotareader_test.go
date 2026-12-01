package conformance

import (
	"context"
	"fmt"
	"os"
	"testing"

	"github.com/stdotwork/pluxy/next/protocol"
	"github.com/stdotwork/pluxy/next/sdk"
)

func serveFakeQuotaReader() {
	used := 40.0
	err := sdk.Serve(sdk.Extension{ID: "test/cap", Version: "0.1.0",
		Quota: func(context.Context, sdk.QuotaCall) (*protocol.Quota, error) {
			return &protocol.Quota{Limits: []protocol.QuotaLimit{{ID: "five_hour", Label: "5 hours", UsedPercent: &used}}}, nil
		},
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, "quota reader:", err)
		os.Exit(1)
	}
	os.Exit(0)
}

func TestAQuotaReaderPassesTheKit(t *testing.T) {
	Run(t, Target{Manifest: fakeCapabilitiesManifest(t, "quota-reader"), Prepare: func(*testing.T, Scenario) Setup { return Setup{} }})
}
