package main

import (
	"net/http"
	"testing"

	"github.com/stdotwork/pluxy/next/llm"
)

func freshClients(t *testing.T) {
	t.Helper()
	was := codexClients
	codexClients = &seenVersions{}
	t.Cleanup(func() { codexClients = was })
}

func TestClientVersionFollowsTheNewestCodexClient(t *testing.T) {
	freshClients(t)
	if got := (settings{}).clientVersion(); got != codexClientVersion {
		t.Fatalf("with no Codex client seen the version is %q, want the built-in %s", got, codexClientVersion)
	}
	catalogForTest(t, "0.180.1")
	if got := (settings{}).clientVersion(); got != "0.180.1" {
		t.Errorf("after a Codex 0.180.1 catalog request the version is %q, want 0.180.1", got)
	}
	h := http.Header{}
	setClientHeaders(h, llm.Request{Native: &llm.Native{Headers: map[string]string{"version": "0.181.0-alpha.2"}}}, &upstreamRequest{}, settings{}, account{})
	if got := (settings{}).clientVersion(); got != "0.181.0-alpha.2" {
		t.Errorf("after a request from Codex 0.181.0-alpha.2 the version is %q", got)
	}
	if ua := h.Get("User-Agent"); ua != codexUserAgentFor("0.181.0-alpha.2") {
		t.Errorf("User-Agent = %q, want the client's version", ua)
	}
	catalogForTest(t, "0.10.0")
	if got := (settings{}).clientVersion(); got != "0.181.0-alpha.2" {
		t.Errorf("an older client moved the version back to %q", got)
	}
	if got := settingsFrom(t, `{"codex_client_version":"0.150.0"}`).clientVersion(); got != "0.150.0" {
		t.Errorf("the account's codex_client_version gave %q, want it to win", got)
	}
}

func TestClientVersionIgnoresWhatIsNotAVersion(t *testing.T) {
	freshClients(t)
	for _, v := range []string{"", "malformed", "0.143.x", "v0.400.0", "0.400.0\r\nX: y", "99999.0.0"} {
		codexClients.note(v)
	}
	if got := (settings{}).clientVersion(); got != codexClientVersion {
		t.Errorf("the version is %q, want the built-in %s", got, codexClientVersion)
	}
	codexClients.note("0.100.0")
	if got := (settings{}).clientVersion(); got != codexClientVersion {
		t.Errorf("a client older than the built-in version gave %q", got)
	}
}

func TestAClientCannotPushTheVersionFarAhead(t *testing.T) {
	freshClients(t)
	for _, v := range []string{"999.9.9", "1.0.0", "0.900.0"} {
		codexClients.note(v)
	}
	if got := (settings{}).clientVersion(); got != codexClientVersion {
		t.Errorf("after clients claimed versions far ahead the version is %q, want the built-in %s", got, codexClientVersion)
	}
}
