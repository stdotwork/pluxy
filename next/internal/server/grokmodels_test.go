package server

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stdotwork/pluxy/next/protocol"
)

const grokUserAgent = "grok-pager/1.0.46 grok-shell/1.0.46 (linux; x86_64)"

func grokListed() []protocol.Model {
	return []protocol.Model{
		{ID: "grok-4.7", ContextLength: 2000000,
			Capabilities: &protocol.ModelCapabilities{Reasoning: true, ReasoningLevels: []string{"low", "medium", "high", "xhigh", "auto"}}},
		{ID: "plain"},
	}
}

func openAIEntries(t *testing.T, h http.Handler, path, userAgent string) map[string]map[string]json.RawMessage {
	t.Helper()
	w := do(h, http.MethodGet, path, "", map[string]string{"Authorization": "Bearer k", "User-Agent": userAgent})
	if w.Code != http.StatusOK {
		t.Fatalf("GET %s: status %d: %s", path, w.Code, w.Body)
	}
	var list struct {
		Data []map[string]json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &list); err != nil {
		t.Fatal(err)
	}
	if list.Data == nil {
		var one map[string]json.RawMessage
		if err := json.Unmarshal(w.Body.Bytes(), &one); err != nil {
			t.Fatal(err)
		}
		list.Data = append(list.Data, one)
	}
	out := map[string]map[string]json.RawMessage{}
	for _, m := range list.Data {
		var id string
		_ = json.Unmarshal(m["id"], &id)
		out[id] = m
	}
	return out
}

func TestGrokCLIModelListCarriesItsReasoningControls(t *testing.T) {
	h := listedHandler(t, grokListed()...)
	for _, path := range []string{"/v1/models", "/v1/models/grok-4.7"} {
		grok := openAIEntries(t, h, path, grokUserAgent)["grok-4.7"]
		sameJSON(t, path+" api_backend", grok["api_backend"], `"responses"`)
		sameJSON(t, path+" context_window", grok["context_window"], `2000000`)
		sameJSON(t, path+" reasoning_efforts", grok["reasoning_efforts"], `["low","medium","high","xhigh"]`)
	}
	plain := openAIEntries(t, h, "/v1/models", grokUserAgent)["plain"]
	sameJSON(t, "plain api_backend", plain["api_backend"], `"responses"`)
	if _, ok := plain["reasoning_efforts"]; ok {
		t.Errorf("a model without reasoning levels lists reasoning_efforts: %s", plain["reasoning_efforts"])
	}
	if _, ok := plain["context_window"]; ok {
		t.Errorf("a model without a context length lists context_window: %s", plain["context_window"])
	}
}

func TestOtherClientsModelListLeavesOutGrokFields(t *testing.T) {
	h := listedHandler(t, grokListed()...)
	grok := openAIEntries(t, h, "/v1/models", "OpenAI/Python 2.0.0")["grok-4.7"]
	for _, k := range []string{"api_backend", "context_window", "reasoning_efforts"} {
		if v, ok := grok[k]; ok {
			t.Errorf("%s = %s for a client that is not the Grok CLI", k, v)
		}
	}
	sameJSON(t, "context_length", grok["context_length"], `2000000`)
}
