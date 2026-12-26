package main

import (
	"bytes"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/extensions/internal/modellogtest"
	"github.com/stdotwork/pluxy/sdk"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

const logTestExt = "claude"

const logTestSecret = modellogtest.Secret

func captureModelLog(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	prev := modelLog
	modelLog = sdk.NewModelListLog(logTestExt, &buf)
	t.Cleanup(func() { modelLog = prev })
	return &buf
}

func modelLogSuite(t *testing.T) modellogtest.Suite {
	t.Helper()
	return modellogtest.Suite{
		Name:       logTestExt,
		Log:        captureModelLog(t),
		List:       listModels,
		Credential: &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: logTestSecret},
		Success:    `{"data":[{"id":"claude-test-model","display_name":"T"}],"has_more":false}`,
	}
}

func TestFailedModelReadIsLogged(t *testing.T) {
	modelLogSuite(t).FailedModelReadIsLogged(t)
}

func TestModelReadLogRedactsCredential(t *testing.T) {
	buf := captureModelLog(t)
	modelLog.Failed("acct", &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: logTestSecret}, "request failed: bad "+logTestSecret, "serving the built-in list")
	if got := buf.String(); got == "" || strings.Contains(got, logTestSecret) {
		t.Errorf("log = %q, want one line without the credential", got)
	}
}

func TestModelReadLogCannotReachProvider(t *testing.T) {
	modelLogSuite(t).ModelReadLogCannotReachProvider(t)
}

func TestModelReadLogHoldsNoReplyText(t *testing.T) {
	modelLogSuite(t).ModelReadLogHoldsNoReplyText(t)
}

func TestModelReadCancelledIsNotLogged(t *testing.T) {
	modelLogSuite(t).ModelReadCancelledIsNotLogged(t)
}
