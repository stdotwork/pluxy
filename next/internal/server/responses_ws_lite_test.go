package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/stdotwork/pluxy/next/internal/route"
	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
)

func TestWebSocketLiteTurnKeepsOutputOnlyWhereDeclared(t *testing.T) {
	const (
		created = `{"type":"response.created","response":{"id":"resp_1","status":"in_progress","output":[]}}`
		item    = `{"type":"response.output_item.done","output_index":0,"item":{"type":"message","id":"msg_1","role":"assistant","content":[{"type":"output_text","text":"hi"}]}}`
		done    = `{"type":"response.completed","response":{"id":"resp_1","status":"completed","output":[]}}`
	)
	lite := map[string]string{"ws_request_header_x_openai_internal_codex_responses_lite": "true"}
	for _, tc := range []struct {
		name     string
		declares bool
		metadata map[string]string
		items    int
	}{
		{name: "lite turn on an extension that declares it", declares: true, metadata: lite, items: 0},
		{name: "lite turn on an extension that does not", metadata: lite, items: 1},
		{name: "turn that is not lite on an extension that declares it", declares: true, items: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			attempt := func(context.Context, string, protocol.Account, llm.Request) route.Stream {
				return &events{evs: decoded(t, created, item, done)}
			}
			router, err := route.New(route.Config{}, []route.Account{{ID: "a1", Extension: "acme/lite"}}, attempt, nil)
			if err != nil {
				t.Fatal(err)
			}
			cfg := &Config{ClientKeys: []string{"k"}}
			if err := cfg.CORS.prepare(); err != nil {
				t.Fatal(err)
			}
			g := &Generation{Config: cfg, Router: router, Attempt: attempt, Info: func(ext string) protocol.Info {
				return protocol.Info{ID: ext, KeepsLiteOutput: tc.declares}
			}}
			srv := httptest.NewServer(NewHandler(fixedSource{g}, nil))
			t.Cleanup(srv.Close)

			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			c, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(srv.URL, "http")+"/v1/responses", &websocket.DialOptions{
				HTTPHeader: http.Header{"Authorization": {"Bearer k"}}, CompressionMode: websocket.CompressionDisabled})
			if err != nil {
				t.Fatal(err)
			}
			defer c.CloseNow()
			msg := map[string]any{"type": "response.create", "model": "gpt-test", "input": []any{}}
			if tc.metadata != nil {
				msg["client_metadata"] = tc.metadata
			}
			b, _ := json.Marshal(msg)
			if err := c.Write(ctx, websocket.MessageText, b); err != nil {
				t.Fatal(err)
			}
			for {
				_, data, err := c.Read(ctx)
				if err != nil {
					t.Fatal(err)
				}
				var ev struct {
					Type     string `json:"type"`
					Response struct {
						Output []json.RawMessage `json:"output"`
					} `json:"response"`
				}
				if err := json.Unmarshal(data, &ev); err != nil {
					t.Fatal(err)
				}
				if ev.Type != "response.completed" {
					continue
				}
				if len(ev.Response.Output) != tc.items {
					t.Errorf("response.completed output has %d items, want %d: %s", len(ev.Response.Output), tc.items, data)
				}
				return
			}
		})
	}
}
