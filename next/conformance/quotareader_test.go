package conformance

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"testing"

	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
	"github.com/stdotwork/pluxy/next/sdk"
)

func serveFakeQuotaReader(withSettings, leases bool) {
	used := 40.0
	ext := sdk.Extension{ID: "test/cap", Version: "0.1.0",
		Quota: func(_ context.Context, call sdk.QuotaCall) (*protocol.Quota, error) {
			if leases && (call.Account.Credential == nil || call.Account.Credential.AccessToken == "") {
				return nil, &llm.Error{Code: llm.CodeAuth, Scope: llm.ScopeCredential, Message: "no access token"}
			}
			return &protocol.Quota{Limits: []protocol.QuotaLimit{{ID: "five_hour", Label: "5 hours", UsedPercent: &used}}}, nil
		},
	}
	if withSettings {
		ext.Configure = func(context.Context, json.RawMessage) error { return nil }
	}
	if leases {
		ext.Lease = func(_ context.Context, call sdk.LeaseCall) (*protocol.Credential, error) {
			return sdk.CallOnly(call.Account.Credential, nil)
		}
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

func TestAQuotaReaderThatLeasesPassesTheKit(t *testing.T) {
	Run(t, Target{Manifest: fakeCapabilitiesManifest(t, "quota-reader-lease"), Prepare: func(*testing.T, Scenario) Setup { return Setup{} },
		PrepareLease: func(*testing.T) Setup {
			return Setup{Account: protocol.Account{ID: "conformance", Credential: &protocol.Credential{Kind: protocol.CredentialOAuth,
				AccessToken: "conformance-access-token", RefreshToken: "conformance-refresh-token"}}}
		}})
}
