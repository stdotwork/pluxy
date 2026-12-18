package e2e

import (
	"encoding/json"
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/extensions/antigravity/agtest"
	"github.com/stdotwork/pluxy/next/extensions/xai/xaitest"
)

func TestCodexCompactionV2OnXAI(t *testing.T) {
	t.Parallel()
	srv := xaitest.New(t)
	base := runCore(t, map[string]any{
		"listen":         "127.0.0.1:0",
		"client_keys":    []string{clientKey},
		"management_key": managementKeyHash,
		"extension": map[string]any{
			"manifest": filepath.Join(binDir, "xai", "pluxy-extension.json"),
			"accounts": []any{map[string]any{
				"id": "xai-compact", "models": []string{"grok-4.6"},
				"settings":   map[string]any{"base_url": srv.URL + "/v1"},
				"credential": map[string]any{"kind": "api_key", "api_key": srv.Key()},
			}},
		},
	})
	trigger := `{"type":"compaction_trigger"}`

	code, reply := clientPost(t, base, "/v1/responses", compactionV2Body("grok-4.6", true, trigger), codexV2Headers)
	if code != http.StatusOK {
		t.Fatalf("streamed turn: status %d: %s", code, reply)
	}
	streamed := requireCompactionStream(t, reply)
	code, reply = clientPost(t, base, "/v1/responses", compactionV2Body("grok-4.6", false, trigger), codexV2Headers)
	if code != http.StatusOK {
		t.Fatalf("non-streamed turn: status %d: %s", code, reply)
	}
	whole := requireCompactionResponse(t, reply)
	for _, item := range []map[string]any{streamed, whole} {
		if item["encrypted_content"] != xaitest.CompactionContent {
			t.Errorf("compaction item %v; want xAI's own item, unchanged", item)
		}
	}

	reqs := srv.Requests()
	if len(reqs) != 2 {
		t.Fatalf("xAI got %d requests, want 2", len(reqs))
	}
	for _, r := range reqs {
		if r.Method != http.MethodPost || r.Path != "/v1/responses/compact" || strings.Contains(string(r.Body), "compaction_trigger") {
			t.Errorf("xAI got %s %s %s; want POST /v1/responses/compact without the trigger", r.Method, r.Path, r.Body)
		}
	}
	t.Logf("xAI saw: %s %s\nheaders: %v\nbody: %s", reqs[0].Method, reqs[0].Path, reqs[0].Header, reqs[0].Body)

	item, _ := json.Marshal(streamed)
	code, reply = clientPost(t, base, "/v1/responses",
		compactionV2Body("grok-4.6", false, string(item), `{"type":"message","role":"user","content":[{"type":"input_text","text":"Now delete it."}]}`), codexV2Headers)
	if code != http.StatusOK {
		t.Fatalf("turn after the compaction: status %d: %s", code, reply)
	}
	reqs = srv.Requests()
	if last := reqs[len(reqs)-1]; len(reqs) != 3 || last.Path != "/v1/responses" || !strings.Contains(string(last.Body), xaitest.CompactionContent) {
		t.Errorf("turn after the compaction reached xAI as %d requests, last %s %s; want POST /v1/responses carrying xAI's compaction item", len(reqs), last.Path, last.Body)
	}
}

func TestAntigravityResponsesCompact(t *testing.T) {
	t.Parallel()
	srv := agtest.New(t)
	srv.Generate = func(w http.ResponseWriter, _ *http.Request, _ agtest.Request) { agtest.JSONText(w, compactionSummary) }
	access, refresh := srv.Grant()
	base := runCore(t, map[string]any{
		"listen":         "127.0.0.1:0",
		"client_keys":    []string{clientKey},
		"management_key": managementKeyHash,
		"extension": map[string]any{
			"manifest": filepath.Join(binDir, "antigravity", "pluxy-extension.json"),
			"accounts": []any{map[string]any{
				"id": "ag", "models": []string{"gemini-3.8-flash-high"}, "settings": srv.Settings(),
				"credential": map[string]any{"kind": "oauth", "access_token": access, "refresh_token": refresh,
					"data": map[string]any{"project_id": agtest.Project}},
			}},
		},
	})
	code, reply := clientPost(t, base, "/v1/responses/compact", `{"model":"gemini-3.8-flash-high","instructions":"You are a coding agent.","input":[`+
		`{"type":"message","role":"user","content":[{"type":"input_text","text":"List the files."}]},`+
		`{"type":"message","role":"assistant","content":[{"type":"output_text","text":"There is one file, a.txt."}]}]}`, codexV2Headers)
	if code != http.StatusOK {
		t.Fatalf("status %d: %s", code, reply)
	}
	var got struct {
		Object string `json:"object"`
		Output []struct {
			Type    string `json:"type"`
			Content []struct {
				Text string `json:"text"`
			} `json:"content"`
		} `json:"output"`
	}
	if err := json.Unmarshal([]byte(reply), &got); err != nil || got.Object != "response.compaction" || len(got.Output) != 1 ||
		len(got.Output[0].Content) != 1 || !strings.HasSuffix(got.Output[0].Content[0].Text, compactionSummary) {
		t.Fatalf("reply %s (%v); want a response.compaction whose one message ends with the model's summary", reply, err)
	}
	var generations int
	for _, r := range srv.Requests() {
		if strings.HasPrefix(r.Path, "/v1internal:generateContent") || strings.HasPrefix(r.Path, "/v1internal:streamGenerateContent") {
			generations++
			if !strings.Contains(string(r.Body), "CONTEXT CHECKPOINT COMPACTION") {
				t.Errorf("Cloud Code got %s; want the compaction prompt", r.Body)
			}
		}
	}
	if generations != 1 {
		t.Errorf("Cloud Code got %d generation requests, want 1", generations)
	}
}
