package core

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/internal/server"
	"github.com/stdotwork/pluxy/next/management"
)

const mcpCoreAgentKey = "pa-agent-key-for-core-tests-01"

func startHTTPToolsCore(t *testing.T) http.Handler {
	t.Helper()
	_, h := startHTTPToolsCoreWith(t)
	return h
}

func startHTTPToolsCoreWith(t *testing.T) (*Core, http.Handler) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.json")
	config := `{"listen":"127.0.0.1:0","client_keys":["fake-client-key-1"],"management_key":"mgmt-key","agent_keys":["` + mcpCoreAgentKey + `"]}`
	if err := os.WriteFile(path, []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}
	c, err := Start(Options{ConfigPath: path, SafeMode: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Stop)
	mux := http.NewServeMux()
	mux.Handle(ManagementPrefix, c.Management())
	mux.Handle("/", server.NewHandler(c, c.Bindings()))
	return c, server.WithClientIP(c.Config, mux)
}

func agentCall(t *testing.T, h http.Handler, peer, body string) (int, string) {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(body))
	req.RemoteAddr = peer
	req.Header.Set("Authorization", "Bearer "+mcpCoreAgentKey)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec.Code, rec.Body.String()
}

func toolText(t *testing.T, body string) (string, bool) {
	t.Helper()
	var r struct {
		Result struct {
			Content []struct{ Text string } `json:"content"`
			IsError bool                    `json:"isError"`
		} `json:"result"`
	}
	if err := json.Unmarshal([]byte(body), &r); err != nil || len(r.Result.Content) != 1 {
		t.Fatalf("not a tool result: %s", body)
	}
	return r.Result.Content[0].Text, r.Result.IsError
}

func TestAgentToolsAnswerAnotherComputerWithoutRemoteManagement(t *testing.T) {
	h := startHTTPToolsCore(t)
	const remote = "192.0.2.10:4321"

	req := httptest.NewRequest(http.MethodGet, management.Prefix+"/glance", nil)
	req.RemoteAddr = remote
	req.Header.Set("Authorization", "Bearer "+mcpCoreAgentKey)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("the management API from another computer, remote management off: %d %s", rec.Code, rec.Body)
	}

	code, body := agentCall(t, h, remote, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"status","arguments":{}}}`)
	if code != http.StatusOK {
		t.Fatalf("status from another computer: %d %s", code, body)
	}
	if text, failed := toolText(t, body); failed || !strings.Contains(text, `"needs_you":0`) {
		t.Errorf("status from another computer: %s", text)
	}
	code, body = agentCall(t, h, remote, `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"models","arguments":{}}}`)
	if text, failed := toolText(t, body); code != http.StatusOK || failed || !strings.HasPrefix(text, `{"models":`) {
		t.Errorf("models from another computer: %d %s", code, body)
	}

	for _, id := range []string{"..", "../glance", "../../management-key/rotate/stage"} {
		_, body := agentCall(t, h, remote, `{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"request_detail","arguments":{"id":"`+id+`"}}}`)
		text, failed := toolText(t, body)
		if !failed || strings.Contains(text, "needs_you") || strings.Contains(text, "value") {
			t.Errorf("request_detail %q reached another route: %s", id, text)
		}
	}
	_, body = agentCall(t, h, remote, `{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"refresh_quota","arguments":{"account":"../../setup/scan"}}}`)
	if text, failed := toolText(t, body); !failed || !strings.Contains(text, "account quota") {
		t.Errorf("refresh_quota with a path for an account: %s", text)
	}
}

func TestAgentToolsTransportOnlyReads(t *testing.T) {
	c, _ := startHTTPToolsCoreWith(t)
	caller := httptest.NewRequest(http.MethodPost, "/mcp", nil)
	caller.RemoteAddr = "192.0.2.10:4321"
	transport := inProcess{core: c, caller: caller}

	for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete} {
		req, err := http.NewRequest(method, inProcessURL+management.Prefix+"/accounts/none", strings.NewReader("{}"))
		if err != nil {
			t.Fatal(err)
		}
		if res, err := transport.RoundTrip(req); !errors.Is(err, errOnlyReads) || res != nil {
			t.Errorf("%s: %v, %v, want errOnlyReads", method, res, err)
		}
	}

	req, err := http.NewRequest(http.MethodGet, inProcessURL+management.Prefix+"/glance", nil)
	if err != nil {
		t.Fatal(err)
	}
	res, err := transport.RoundTrip(req)
	if err != nil || res.StatusCode != http.StatusOK {
		t.Fatalf("GET /glance: %v, %v", res, err)
	}
	res.Body.Close()
}
