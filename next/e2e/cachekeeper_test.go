package e2e

import (
	"encoding/json"
	"io"
	"net/http"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/next/protocol"
)

const (
	timeScale     = 20
	keptPrompt    = "Plan the release for Friday"
	keptSystem    = "You answer in one line."
	hourChatBody  = `{"model":"claude-test","max_tokens":1024,"system":[{"type":"text","text":"` + keptSystem + `","cache_control":{"type":"ephemeral","ttl":"1h"}}],"messages":[{"role":"user","content":"` + keptPrompt + `"}]}`
	shortChatBody = `{"model":"claude-test","max_tokens":1024,"system":[{"type":"text","text":"Short.","cache_control":{"type":"ephemeral"}}],"messages":[{"role":"user","content":"A five-minute chat"}]}`
)

func sendClaudeChat(t *testing.T, base, session, body string) {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, base+"/v1/messages", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+clientKey)
	req.Header.Set("Anthropic-Version", "2023-06-01")
	req.Header.Set("X-Claude-Code-Session-Id", session)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("POST /v1/messages: status %d: %s", resp.StatusCode, raw)
	}
}

func keptChats(t *testing.T, base string) (protocol.List, bool) {
	t.Helper()
	for _, p := range homeCard(t, base).Pieces {
		if p.Package != "pluxy/cache-keeper" {
			continue
		}
		if p.ID != "kept-chats" || p.Shape != "list" || p.Error != nil || p.Bad != "" {
			t.Fatalf("the cache keeper's card is %+v (data %s)", p, p.Data)
		}
		var list protocol.List
		if err := json.Unmarshal(p.Data, &list); err != nil {
			t.Fatal(err)
		}
		return list, true
	}
	return protocol.List{}, false
}

func cacheKeeperCore(t *testing.T, extension map[string]any) (string, []string) {
	t.Helper()
	out := t.TempDir()
	runPack(t, buildPackTool(t), out, "-extensions", "cache-keeper")
	if p, ok := readPackIndex(t, out).Packages["pluxy/cache-keeper"]; !ok || p.Title != "Keep the prompt cache warm" || p.Kind != "hook" || !slices.Equal(p.Suggest, []string{"setup"}) {
		t.Fatalf("the packed index lists the cache keeper as %+v; want it titled, a hook, suggested at setup", p)
	}
	base, env := secretGuardCore(t, filepath.Join(out, "bundled", "index.json"), extension)
	r := runCLIAgreeing(t, env, "ext", "install", "pluxy/cache-keeper")
	if r.code != 0 || !strings.Contains(r.stdout, "pluxy/cache-keeper ") {
		t.Fatalf("installing the cache keeper from a packed registry: %s", r)
	}
	return base, env
}

func keepChat(t *testing.T, base, account, name string) protocol.ListItem {
	t.Helper()
	var list protocol.List
	for deadline := time.Now().Add(45 * time.Second); ; {
		sendClaudeChat(t, base, "e2e-short-chat", shortChatBody)
		sendClaudeChat(t, base, "e2e-kept-chat", hourChatBody)
		time.Sleep(time.Second)
		var shown bool
		list, shown = keptChats(t, base)
		if shown && len(list.Items) > 0 && list.Items[0].Title == "claude-test" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the home card never listed the chat: shown %v, %+v", shown, list.Items)
		}
	}
	if len(list.Items) != 1 {
		t.Fatalf("the card lists %+v; want only the chat that asked for the 1-hour cache", list.Items)
	}
	it := list.Items[0]
	if it.Badge != "Kept" || it.Href != "#/accounts/"+account || !strings.HasPrefix(it.Detail, "Account "+name+" · last message ") || !strings.Contains(it.Detail, " · next warm-up ") {
		t.Errorf("the card lists %+v; want the chat kept on %s with its next warm-up", it, account)
	}
	shown, _ := json.Marshal(list)
	for _, prompt := range []string{keptPrompt, keptSystem, "A five-minute chat"} {
		if strings.Contains(string(shown), prompt) {
			t.Errorf("the card shows prompt text %q: %s", prompt, shown)
		}
	}
	return it
}

func TestCacheKeeperListsAnHourCachedClaudeChatOnItsHomeCard(t *testing.T) {
	t.Parallel()
	pkg := testPackageID(t, "test/claude", "1.0.0")
	base, _ := cacheKeeperCore(t, map[string]any{
		"manifest": filepath.Join(pkg, "pluxy-extension.json"),
		"accounts": []any{map[string]any{"id": "claude-1", "models": []string{"claude-test"}}},
	})
	keepChat(t, base, "claude-1", "claude-1")
}

func TestCacheKeeperNamesAKeptChatsAccountByItsLabel(t *testing.T) {
	t.Parallel()
	pkg := testPackageID(t, "test/claude", "1.0.0")
	base, env := cacheKeeperCore(t, map[string]any{"manifest": filepath.Join(pkg, "pluxy-extension.json"), "accounts": []any{},
		"model_alias": []any{map[string]any{"name": "fake-model", "alias": "claude-test"}}})
	const id = "e2e-signed-in"
	for deadline := time.Now().Add(15 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		r := runCLIStdin(t, env, "", "account", "add", "test/claude", "--id", id, "--method", "browser",
			"--input", "redirect_url=https://localhost:1455/auth/callback?code=ok")
		if r.code == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("account add: %s", r)
		}
	}
	if r := runCLI(t, env, "account", "set", id, "label=Work Max"); r.code != 0 {
		t.Fatalf("account set label: %s", r)
	}
	keepChat(t, base, id, "Work Max")
}

func TestCacheKeeperWarmsAKeptChatUpWithOneOutputToken(t *testing.T) {
	t.Setenv(protocol.EnvTestTimeScale, strconv.Itoa(timeScale))
	u := newMessagesUpstream(t)
	base, _ := cacheKeeperCore(t, messagesAccount(u))
	var reply map[string]any
	if code := manage(t, base, http.MethodPatch, "/extensions/pluxy/cache-keeper/config", map[string]any{"values": map[string]any{"interval_minutes": 1}}, &reply); code != http.StatusOK {
		t.Fatalf("PATCH the cache keeper's settings: %d %v", code, reply)
	}
	keepChat(t, base, "messages-1", "messages-1")
	_, sent := u.received()
	chat := sent[len(sent)-1]
	if !strings.Contains(chat, `"max_tokens":1024`) || !strings.Contains(chat, keptPrompt) {
		t.Fatalf("the upstream's last request is %s, want the kept chat", chat)
	}
	want := strings.Replace(chat, `"max_tokens":1024`, `"max_tokens":1`, 1)
	for deadline := time.Now().Add(30 * time.Second); ; time.Sleep(time.Second) {
		_, bodies := u.received()
		if i := slices.IndexFunc(bodies, func(b string) bool {
			return strings.Contains(b, `"max_tokens":1,`) || strings.Contains(b, `"max_tokens":1}`)
		}); i >= 0 {
			if bodies[i] != want {
				t.Fatalf("the warm-up sent\n%s\nwant the chat's last request with max_tokens 1:\n%s", bodies[i], want)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("no warm-up reached the upstream within 30 seconds of the chat's last message, with interval_minutes 1 at 1/%d of its time", timeScale)
		}
	}
	var page struct {
		Events []protocol.UsageRecord `json:"events"`
	}
	if code := manage(t, base, http.MethodGet, "/usage/events", nil, &page); code != http.StatusOK {
		t.Fatalf("GET /usage/events: %d", code)
	}
	if !slices.ContainsFunc(page.Events, func(e protocol.UsageRecord) bool {
		return e.Package == "pluxy/cache-keeper" && e.Account == "messages-1" && !e.Failed
	}) {
		t.Errorf("the usage records %+v hold no warm-up by the cache keeper on messages-1", page.Events)
	}
}
