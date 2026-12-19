package e2e

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
)

func TestResponsesWebSocketTurnOfACrashedExtensionEndsWithResponseFailed(t *testing.T) {
	t.Parallel()
	g := newGate(t)
	cfg := lifecycleConfig(testPackage(t, "0.1.0"), g, nil)
	base, _, _ := runCoreArgs(t, cfg, noWatch...)
	askOK(t, base, "plain")

	c := dialResponses(t, base)
	msg := wsCreate("hi", "")
	msg["model"] = "crash"
	b, _ := json.Marshal(msg)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := c.Write(ctx, websocket.MessageText, b); err != nil {
		t.Fatal(err)
	}
	var types []string
	var failed map[string]any
	for {
		_, data, err := c.Read(ctx)
		if err != nil {
			if got := websocket.CloseStatus(err); got != websocket.StatusInternalError {
				t.Errorf("close status %d (%v), want 1011 after the frames %v", got, err, types)
			}
			break
		}
		var m map[string]any
		if err := json.Unmarshal(data, &m); err != nil {
			t.Fatalf("frame %q: %v", data, err)
		}
		types = append(types, m["type"].(string))
		if m["type"] == "response.failed" {
			failed = m
		}
	}
	if failed == nil {
		t.Fatalf("frames %v, want response.failed before the socket closes", types)
	}
	e := failed["response"].(map[string]any)["error"].(map[string]any)
	if e["code"] != "server_error" || !strings.Contains(e["message"].(string), "extension_crashed") {
		t.Errorf("error = %v, want code server_error and the extension's crash in the message", e)
	}
}
