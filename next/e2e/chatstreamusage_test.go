package e2e

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/next/protocol"
)

func usageOnRequestReply(w http.ResponseWriter, _ *http.Request, body []byte) {
	var in struct {
		Stream        bool `json:"stream"`
		StreamOptions struct {
			IncludeUsage bool `json:"include_usage"`
		} `json:"stream_options"`
	}
	_ = json.Unmarshal(body, &in)
	const head = `"id":"chatcmpl-u","object":"chat.completion.chunk","created":1700000000,"model":"gpt-test-upstream"`
	if !in.Stream {
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"id":"chatcmpl-u","object":"chat.completion","created":1700000000,"model":"gpt-test-upstream",`+
			`"choices":[{"index":0,"message":{"role":"assistant","content":"Hi"},"finish_reason":"stop"}],`+
			`"usage":{"prompt_tokens":9,"completion_tokens":3,"total_tokens":12}}`)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	io.WriteString(w, "data: {"+head+`,"choices":[{"index":0,"delta":{"role":"assistant","content":"Hi"},"finish_reason":null}]}`+"\n\n")
	io.WriteString(w, "data: {"+head+`,"choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`+"\n\n")
	if in.StreamOptions.IncludeUsage {
		io.WriteString(w, "data: {"+head+`,"choices":[],"usage":{"prompt_tokens":9,"completion_tokens":3,"total_tokens":12}}`+"\n\n")
	}
	io.WriteString(w, "data: [DONE]\n\n")
}

func TestChatStreamAsksUpstreamForUsage(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name, body, wantUpstream string
		wantClientUsage          bool
		wantTokens               bool
	}{
		{
			name:         "no stream_options",
			body:         `{"model":"gpt-test","stream":true,"messages":[{"role":"user","content":"hi"}]}`,
			wantUpstream: `{"include_usage":true}`,
			wantTokens:   true,
		},
		{
			name:         "another stream_options field is kept",
			body:         `{"model":"gpt-test","stream":true,"stream_options":{"x_vendor":{"keep":1}},"messages":[{"role":"user","content":"hi"}]}`,
			wantUpstream: `{"include_usage":true,"x_vendor":{"keep":1}}`,
			wantTokens:   true,
		},
		{
			name:         "include_usage false",
			body:         `{"model":"gpt-test","stream":true,"stream_options":{"include_usage":false},"messages":[{"role":"user","content":"hi"}]}`,
			wantUpstream: `{"include_usage":true}`,
			wantTokens:   true,
		},
		{
			name:            "the client asked",
			body:            `{"model":"gpt-test","stream":true,"stream_options":{"include_usage":true},"messages":[{"role":"user","content":"hi"}]}`,
			wantUpstream:    `{"include_usage":true}`,
			wantClientUsage: true,
			wantTokens:      true,
		},
		{
			name:         "not streamed",
			body:         `{"model":"gpt-test","messages":[{"role":"user","content":"hi"}]}`,
			wantUpstream: ``,
			wantTokens:   true,
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			u := newUpstream(t)
			u.respond = usageOnRequestReply
			base := startCore(t, u)
			ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
			defer cancel()
			resp := post(t, ctx, base, clientKey, c.body)
			defer resp.Body.Close()
			if resp.StatusCode != http.StatusOK {
				b, _ := io.ReadAll(resp.Body)
				t.Fatalf("status %d: %s", resp.StatusCode, b)
			}
			sawUsage := false
			if strings.Contains(c.body, `"stream":true`) {
				r := bufio.NewReader(resp.Body)
				for data := readData(t, r); data != "[DONE]"; data = readData(t, r) {
					var ch chunk
					if err := json.Unmarshal([]byte(data), &ch); err != nil {
						t.Fatal(err)
					}
					sawUsage = sawUsage || ch.Usage != nil
				}
			} else {
				io.Copy(io.Discard, resp.Body)
			}
			if sawUsage != c.wantClientUsage {
				t.Errorf("client got a usage chunk = %v, want %v", sawUsage, c.wantClientUsage)
			}

			bodies, _ := u.received()
			if len(bodies) != 1 {
				t.Fatalf("upstream got %d requests, want 1", len(bodies))
			}
			var sent struct {
				StreamOptions json.RawMessage `json:"stream_options"`
			}
			if err := json.Unmarshal(bodies[0], &sent); err != nil {
				t.Fatalf("%v: %s", err, bodies[0])
			}
			if got := string(sent.StreamOptions); c.wantUpstream == "" && got != "" || c.wantUpstream != "" && !rawJSONEqual(t, got, c.wantUpstream) {
				t.Errorf("upstream stream_options = %q, want %q; body %s", got, c.wantUpstream, bodies[0])
			}

			if c.wantTokens {
				var page struct {
					Events []protocol.UsageRecord `json:"events"`
				}
				for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(50 * time.Millisecond) {
					page.Events = nil
					if code := manage(t, base, http.MethodGet, "/usage/events", nil, &page); code != http.StatusOK {
						t.Fatalf("GET /usage/events: %d", code)
					}
					if len(page.Events) > 0 || time.Now().After(deadline) {
						break
					}
				}
				if len(page.Events) != 1 {
					t.Fatalf("usage events %+v, want 1", page.Events)
				}
				tk := page.Events[0].Tokens
				if tk.Input == nil || *tk.Input != 9 || tk.Output == nil || *tk.Output != 3 {
					t.Errorf("recorded tokens %+v, want 9 in and 3 out", tk)
				}
			}
		})
	}
}

func rawJSONEqual(t *testing.T, a, b string) bool {
	t.Helper()
	var x, y any
	if json.Unmarshal([]byte(a), &x) != nil || json.Unmarshal([]byte(b), &y) != nil {
		return false
	}
	xb, _ := json.Marshal(x)
	yb, _ := json.Marshal(y)
	return string(xb) == string(yb)
}
