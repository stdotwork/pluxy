package server

import (
	"net/http"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/llm"
)

func TestChatClientsUserAgentReachesTheExtension(t *testing.T) {
	const agent = "my-chat-client/9.9"
	for _, c := range []struct{ path, body string }{
		{"/v1/chat/completions", chatBody},
		{"/v1/completions", `{"model":"m","prompt":"hello"}`},
	} {
		t.Run(c.path, func(t *testing.T) {
			var seen []llm.Request
			h := testHandler(t, &Config{ClientKeys: []string{"k"}}, func(req llm.Request) []llm.Event {
				seen = append(seen, req)
				return hello(req)
			})
			w := postEndpoint(h, c.path, c.body, map[string]string{"User-Agent": agent})
			if w.Code != http.StatusOK || len(seen) != 1 {
				t.Fatalf("got %d with %d calls: %s", w.Code, len(seen), w.Body)
			}
			if got := seen[0].Native.Headers["user-agent"]; got != agent {
				t.Errorf("native user-agent = %q, want %q (headers %v)", got, agent, seen[0].Native.Headers)
			}
		})
	}
}

func TestEmbeddingsClientsUserAgentReachesTheExtension(t *testing.T) {
	const agent = "my-embedder/1.2"
	h, _, seen := endpointHandler(t, func(string, llm.Request) []llm.Event {
		evs := bodyReply("application/json", `{"object":"list","data":[]}`)
		evs[0].Response.Format = llm.FormatOpenAIEmbeddings
		return evs
	})
	w := postEndpoint(h, "/v1/embeddings", `{"model":"m","input":"hi"}`, map[string]string{"User-Agent": agent})
	if w.Code != http.StatusOK || len(*seen) != 1 {
		t.Fatalf("got %d with %d calls: %s", w.Code, len(*seen), w.Body)
	}
	if got := (*seen)[0].Native.Headers["user-agent"]; got != agent {
		t.Errorf("native user-agent = %q, want %q", got, agent)
	}
	if got := strings.Join(keys((*seen)[0].Native.Headers), ","); got != "user-agent" {
		t.Errorf("native headers = %q, want only user-agent", got)
	}
}

func keys(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}
