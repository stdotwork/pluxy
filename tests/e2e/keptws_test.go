package e2e

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/coder/websocket"
	mgmt "github.com/stdotwork/pluxy/management"
)

func wsRefusal(t *testing.T, c *websocket.Conn, msg map[string]any) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	b, _ := json.Marshal(msg)
	if err := c.Write(ctx, websocket.MessageText, b); err != nil {
		return "closed: " + err.Error()
	}
	for {
		_, data, err := c.Read(ctx)
		if err != nil {
			return "closed: " + err.Error()
		}
		var m map[string]any
		_ = json.Unmarshal(data, &m)
		switch m["type"] {
		case "response.completed", "response.incomplete":
			return ""
		case "response.failed", "error":
			return string(data)
		}
	}
}

func TestAWebSocketConversationFollowsItsKeyAndItsAccountsRule(t *testing.T) {
	t.Parallel()
	manage := func(t *testing.T, base, method, path, body string) []byte {
		t.Helper()
		var in any
		if body != "" {
			in = json.RawMessage(body)
		}
		status, reply := managedJSON(t, base, managementKey, method, path, in)
		if status >= 300 {
			t.Fatalf("%s %s %s: %d %s", method, path, body, status, reply)
		}
		return reply
	}
	for name, change := range map[string]func(t *testing.T, base, key string){
		"its key ends": func(t *testing.T, base, key string) {
			manage(t, base, http.MethodPatch, "/client-keys/"+key, `{"ends_at":"2020-01-01T00:00:00Z"}`)
		},
		"its key is removed": func(t *testing.T, base, key string) {
			manage(t, base, http.MethodDelete, "/client-keys/"+key, "")
		},
		"its key is limited to another account": func(t *testing.T, base, key string) {
			manage(t, base, http.MethodPatch, "/client-keys/"+key, `{"accounts":["acct-sk-b"]}`)
		},
		"its account is kept from the key": func(t *testing.T, base, key string) {
			manage(t, base, http.MethodPatch, "/accounts/acct-sk-a", `{"not_for":["`+key+`"]}`)
		},
		"its account is kept for a tool": func(t *testing.T, base, key string) {
			manage(t, base, http.MethodPatch, "/accounts/acct-sk-a", `{"only_for":["codex"]}`)
		},
	} {
		for _, sockets := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s, upstream WebSocket %v", name, sockets), func(t *testing.T) {
				t.Parallel()
				u := newWSUpstream(t)
				base := startWSCore(t, u, sockets, "sk-a", "sk-b")
				manage(t, base, http.MethodPatch, "/accounts/acct-sk-b", `{"disabled":true}`)
				var made mgmt.NewClientKeyReply
				if err := json.Unmarshal(manage(t, base, http.MethodPost, "/client-keys", `{"label":"sam"}`), &made); err != nil {
					t.Fatal(err)
				}
				c := dialResponses(t, base, "Authorization", "Bearer "+made.Value)
				first := wsTurn(t, c, wsCreate("one", ""))
				if first["type"] != "response.completed" {
					t.Fatalf("the first turn ended with %v", first)
				}
				before := u.asked()
				change(t, base, made.Key.ID)
				for _, previous := range []string{responseID(first), ""} {
					if why := wsRefusal(t, c, wsCreate("two", previous)); why == "" {
						t.Errorf("a turn after %s (continuing %q) was answered", name, previous)
					}
				}
				if after := u.asked(); !slices.Equal(after, before) {
					t.Errorf("after %s the upstream was asked again: %v, then %v", name, before, after)
				}
			})
		}
	}
}

func (u *wsUpstream) asked() []string {
	var turns []string
	for i, c := range u.connections() {
		for j := range c.messages {
			turns = append(turns, fmt.Sprintf("socket %d turn %d by %s", i, j, c.key))
		}
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	return append(turns, fmt.Sprintf("%d posts", len(u.posts)))
}
