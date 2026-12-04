package main

import (
	"testing"

	"github.com/stdotwork/pluxy/next/protocol"
)

func TestSettingsMoveLoginHostOnlyUnderTest(t *testing.T) {
	const raw = `{"authorize_url":"http://127.0.0.1:9/a","token_url":"http://127.0.0.1:9/t","callback_port":"9"}`
	t.Setenv(protocol.EnvTestLoginHosts, "")
	set, err := readSettings([]byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	if set.AuthorizeURL != defaultAuthorizeURL || set.TokenURL != defaultTokenURL || set.CallbackPort != defaultCallbackPort {
		t.Errorf("outside a test, the endpoints are %q, %q and port %q, want %q, %q and %q", set.AuthorizeURL, set.TokenURL, set.CallbackPort, defaultAuthorizeURL, defaultTokenURL, defaultCallbackPort)
	}
	t.Setenv(protocol.EnvTestLoginHosts, "1")
	set, err = readSettings([]byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	if set.AuthorizeURL != "http://127.0.0.1:9/a" || set.TokenURL != "http://127.0.0.1:9/t" || set.CallbackPort != "9" {
		t.Errorf("under test, the endpoints are %q and %q, want the settings'", set.AuthorizeURL, set.TokenURL)
	}
}
