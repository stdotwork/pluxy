package e2e

import (
	"encoding/json"
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/extensions/claude/claudetest"
	"github.com/stdotwork/pluxy/next/extensions/codex/codextest"
	"github.com/stdotwork/pluxy/next/extensions/xai/xaitest"
)

func TestAContinuationIsNeverAnsweredWithoutItsEarlierTurns(t *testing.T) {
	t.Parallel()
	claude := claudetest.New(t)
	codex := codextest.New(t)
	xai := xaitest.New(t)
	base, _, logs := runCoreArgs(t, map[string]any{
		"listen":         "127.0.0.1:0",
		"client_keys":    []string{clientKey},
		"management_key": managementKeyHash,
		"extensions": map[string]any{
			"pluxy/claude": map[string]any{"accounts": []any{map[string]any{
				"id": "claude", "models": []string{"claude-opus-5-5", "claude-haiku-5-5"}, "settings": claude.Settings("/v1"),
				"credential": map[string]any{"kind": "api_key", "api_key": claude.IssueKey()},
			}}},
			"pluxy/codex": map[string]any{"accounts": []any{map[string]any{
				"id": "codex", "models": []string{"gpt-6.1-sol"}, "settings": map[string]any{"base_url": codex.URL},
				"credential": map[string]any{"kind": "api_key", "api_key": codex.IssueToken("text")},
			}}},
			"pluxy/xai": map[string]any{"accounts": []any{map[string]any{
				"id": "xai", "models": []string{"grok-4.6"}, "settings": map[string]any{"base_url": xai.URL + "/v1"},
				"credential": map[string]any{"kind": "api_key", "api_key": xai.Key()},
			}}},
		},
		"routing": map[string]any{"chains": map[string]any{"any-pro": []any{
			map[string]any{"model": "claude-opus-5-5", "provider": "pluxy/claude"},
			map[string]any{"model": "gpt-6.1-sol", "provider": "pluxy/codex"},
		}}},
	}, "-bundled", bundledRegistry(t, map[string]string{
		"pluxy/claude": filepath.Join("claude", "claude"),
		"pluxy/codex":  filepath.Join("codex", "codex"),
		"pluxy/xai":    filepath.Join("xai", "xai"),
	}))
	logs.waitFor(t, "config revision 1 active")
	installBundled(t, base, "pluxy/claude", "pluxy/codex", "pluxy/xai")
	continuing := func(model string) string {
		return `{"model":"` + model + `","previous_response_id":"resp_elsewhere","input":"and then?"}`
	}

	code, reply := clientPost(t, base, "/v1/responses", continuing("claude-haiku-5-5"), nil)
	var refused struct {
		Error struct {
			Code  string `json:"code"`
			Param string `json:"param"`
		} `json:"error"`
	}
	if code != http.StatusBadRequest || json.Unmarshal([]byte(reply), &refused) != nil ||
		refused.Error.Code != "previous_response_not_found" || refused.Error.Param != "previous_response_id" {
		t.Errorf("a continuation only a Claude account could serve: %d %s; want 400 previous_response_not_found", code, reply)
	}
	if n := len(claude.Requests()); n != 0 {
		t.Errorf("Claude got %d requests, want none: it would answer only the new turn", n)
	}

	code, reply = clientPost(t, base, "/v1/responses", continuing("any-pro"), nil)
	if code != http.StatusOK {
		t.Fatalf("a continuation a Codex API key can serve after Claude refuses it: %d %s", code, reply)
	}
	if n := len(claude.Requests()); n != 0 {
		t.Errorf("Claude got %d requests, want none", n)
	}
	sent := codex.Requests()
	if len(sent) != 1 || sent[0].Body["previous_response_id"] != "resp_elsewhere" || sent[0].Body["model"] != "gpt-6.1-sol" {
		t.Errorf("Codex got %+v, want one request continuing resp_elsewhere", sent)
	}

	code, reply = clientPost(t, base, "/v1/responses", continuing("grok-4.6"), nil)
	if code != http.StatusOK {
		t.Fatalf("a continuation on an xAI API key: %d %s", code, reply)
	}
	if got := xai.Requests(); len(got) != 1 || !strings.Contains(string(got[0].Body), `"previous_response_id":"resp_elsewhere"`) {
		t.Errorf("xAI got %+v, want one request continuing resp_elsewhere", got)
	}
}
