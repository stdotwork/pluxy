package main

import (
	"testing"

	"github.com/stdotwork/pluxy/next/conformance"
	"github.com/stdotwork/pluxy/next/protocol"
	"github.com/stdotwork/pluxy/next/quotereader/quotereadertest"
)

func TestConformance(t *testing.T) {
	manifest := conformance.BuildExtension(t, "pluxy-extension.json", ".")
	conformance.Run(t, conformance.Target{Manifest: manifest, Prepare: prepare, PrepareLogin: prepareLogin})
}

func prepare(t *testing.T, s conformance.Scenario) conformance.Setup {
	t.Helper()
	srv := quotereadertest.New(t)
	key := srv.Key()
	if s == conformance.ScenarioAuthFailed {
		srv.Revoke(key)
	}
	return conformance.Setup{Account: protocol.Account{ID: "conformance", Settings: srv.Settings(),
		Credential: &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: key}}}
}

func prepareLogin(t *testing.T, s conformance.LoginScenario, _ string) conformance.LoginSetup {
	t.Helper()
	srv := quotereadertest.New(t)
	key := srv.Key()
	if s == conformance.LoginDenied {
		key = "made-up-rejected-key"
	}
	return conformance.LoginSetup{
		Account: protocol.Account{ID: "conformance", Settings: srv.Settings()},
		Input:   map[string]string{"api_key": key},
	}
}
