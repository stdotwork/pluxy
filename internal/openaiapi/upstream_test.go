package openaiapi

import (
	"encoding/json"
	"testing"
)

func TestEmbeddingsBodyNamesTheRoutedModel(t *testing.T) {
	body, err := EmbeddingsBody(json.RawMessage(`{"model":"client-alias","input":["a","b"],"dimensions":256}`), "upstream-embed")
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal(body, &got); err != nil {
		t.Fatal(err)
	}
	if got["model"] != "upstream-embed" || got["dimensions"] != float64(256) {
		t.Errorf("body = %s, want model upstream-embed and the other fields kept", body)
	}
	same := `{"model": "upstream-embed", "input": "a"}`
	if body, err := EmbeddingsBody(json.RawMessage(same), "upstream-embed"); err != nil || string(body) != same {
		t.Errorf("body = %s, %v; want the client's bytes unchanged", body, err)
	}
}
