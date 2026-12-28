package openaiapi

import (
	"encoding/json"
	"testing"

	"github.com/stdotwork/pluxy/sdk/format/openairesponses"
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

func TestPreviousResponseID(t *testing.T) {
	for _, c := range []struct{ body, want string }{
		{`{"model":"m","previous_response_id":"resp_abc","input":"more"}`, "resp_abc"},
		{`{"model":"m","previous\u005fresponse_id":"resp_abc","input":"more"}`, "resp_abc"},
		{`{"model":"m","input":"more"}`, ""},
		{`{"model":"m","metadata":{"previous\u005fresponse_id":"resp_abc"},"input":"more"}`, ""},
	} {
		if got := PreviousResponseID([]byte(c.body)); got != c.want {
			t.Errorf("REST previous ID in %s = %q, want %q", c.body, got, c.want)
		}
		if got := openairesponses.PreviousResponseID([]byte(c.body)); got != c.want {
			t.Errorf("SDK previous ID in %s = %q, want %q", c.body, got, c.want)
		}
	}
}
