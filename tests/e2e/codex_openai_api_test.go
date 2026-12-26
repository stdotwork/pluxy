package e2e

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/extensions/codex/codextest"
)

func TestCodexAPIKeyServesEmbeddingsAudioAndFiles(t *testing.T) {
	t.Parallel()
	srv := codextest.New(t)
	key := srv.IssueToken("text")
	base := runCore(t, map[string]any{
		"listen":         "127.0.0.1:0",
		"client_keys":    []string{clientKey},
		"management_key": managementKeyHash,
		"extension": map[string]any{
			"manifest": filepath.Join(binDir, "codex", "pluxy-extension.json"),
			"accounts": []any{map[string]any{
				"id":         "subscription",
				"priority":   10,
				"settings":   map[string]any{"base_url": srv.URL},
				"credential": map[string]any{"kind": "oauth", "access_token": srv.IssueToken("text")},
			}, map[string]any{
				"id":         "openai-key",
				"settings":   map[string]any{"base_url": srv.URL},
				"credential": map[string]any{"kind": "api_key", "api_key": key},
			}},
		},
	})

	code, reply := clientPost(t, base, "/v1/embeddings", `{"model":"`+codextest.EmbeddingModel+`","input":"hello"}`, nil)
	if code != http.StatusOK || !strings.Contains(reply, `"embedding"`) {
		t.Fatalf("embeddings answered %d: %s", code, reply)
	}

	code, reply = clientPost(t, base, "/v1/audio/speech", `{"model":"`+codextest.SpeechModel+`","input":"hello","voice":"alloy"}`, nil)
	if code != http.StatusOK || reply != string(codextest.SpeechAudio) {
		t.Fatalf("speech answered %d: %q, want the audio bytes %q", code, reply, codextest.SpeechAudio)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/v1/files/"+codextest.FileID+"/content", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+clientKey)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	content, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK || !bytes.Equal(content, codextest.FileContent) {
		t.Fatalf("file content answered %d: %q, want %q", resp.StatusCode, content, codextest.FileContent)
	}

	seen := map[string]bool{}
	for _, r := range srv.Requests() {
		if got := r.Header.Get("Authorization"); got != "Bearer "+key {
			t.Errorf("%s %s sent Authorization %q, want the account key", r.Method, r.Path, got)
		}
		seen[r.Path] = true
	}
	for _, p := range []string{"/embeddings", "/audio/speech", "/files/" + codextest.FileID + "/content"} {
		if !seen[p] {
			t.Errorf("the upstream saw no %s; saw %v", p, seen)
		}
	}
}
