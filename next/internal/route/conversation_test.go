package route

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/next/llm"
)

func sysMsg(text string) llm.Item {
	return llm.Item{Type: llm.ItemTypeMessage, Role: llm.RoleSystem, Content: []llm.Part{{Type: llm.PartText, Text: text}}}
}

func userMsg(text string) llm.Item {
	return llm.Item{Type: llm.ItemTypeMessage, Role: llm.RoleUser, Content: []llm.Part{{Type: llm.PartText, Text: text}}}
}

func assistantMsg(text string) llm.Item {
	return llm.Item{Type: llm.ItemTypeMessage, Role: llm.RoleAssistant, Content: []llm.Part{{Type: llm.PartText, Text: text}}}
}

func reasoningItem(text string) llm.Item {
	return llm.Item{Type: llm.ItemTypeReasoning, Text: text}
}

func chatReq(items ...llm.Item) Request {
	return Request{LLM: llm.Request{Model: "m", Items: items}, Tenant: "t"}
}

func TestDerivedSessionAffinity(t *testing.T) {
	h := newHarness(t, Config{}, accts("a", "b")...)
	h.run(chatReq(sysMsg("sys"), userMsg("hello")))
	h.run(chatReq(sysMsg("sys"), userMsg("hello"), assistantMsg("hi"), userMsg("more")))
	h.run(chatReq(sysMsg("sys"), userMsg("different")))
	h.run(chatReq(sysMsg("sys"), userMsg("different"), assistantMsg("yo"), userMsg("next")))
	h.run(chatReq(sysMsg("sys"), userMsg("hello"), assistantMsg("hi"), userMsg("more")))
	h.wantAttempts("a", "a", "b", "b", "a")
}

func TestDerivedSessionSystemPromptPrefix(t *testing.T) {
	h := newHarness(t, Config{}, accts("a", "b")...)
	prefix := strings.Repeat("p", 256)
	h.run(chatReq(sysMsg(prefix+" date=2026-01-01"), userMsg("hello")))
	h.run(chatReq(sysMsg(prefix+" date=2026-01-02"), userMsg("hello"), assistantMsg("hi"), userMsg("next")))
	h.run(chatReq(sysMsg("X"+prefix[1:]+" date=2026-01-02"), userMsg("hello")))
	h.wantAttempts("a", "a", "b")
}

func TestCompactedChatKeepsAccount(t *testing.T) {
	h := newHarness(t, Config{}, accts("a", "b")...)
	h.run(chatReq(sysMsg("sys"), userMsg("other")))
	h.run(chatReq(sysMsg("sys"), userMsg("start")))
	h.run(chatReq(sysMsg("sys"), userMsg("start"), assistantMsg("r1"), userMsg("q2"), assistantMsg("r2"), userMsg("q3")))
	h.run(chatReq(sysMsg("sys"), userMsg("summary"), assistantMsg("r2"), userMsg("q3"), userMsg("next")))
	h.run(chatReq(sysMsg("sys"), userMsg("summary"), assistantMsg("r2"), userMsg("q3"), userMsg("next"), assistantMsg("r4"), userMsg("after")))
	h.wantAttempts("a", "b", "b", "b", "b")
}

func TestAmbiguousTailGetsNoInheritance(t *testing.T) {
	h := newHarness(t, Config{}, accts("a", "b")...)
	var whys []string
	run := func(req Request) {
		req.Attempting = func(at Attempt) { whys = append(whys, at.Why) }
		h.run(req)
	}
	run(chatReq(sysMsg("sys"), userMsg("chat1")))
	run(chatReq(sysMsg("sys"), userMsg("chat2")))
	run(chatReq(sysMsg("sys"), userMsg("chat1"), assistantMsg("shared-a"), userMsg("shared-u")))
	run(chatReq(sysMsg("sys"), userMsg("chat2"), assistantMsg("shared-a"), userMsg("shared-u")))
	run(chatReq(sysMsg("sys"), userMsg("summary1"), assistantMsg("shared-a"), userMsg("shared-u"), userMsg("go1")))
	run(chatReq(sysMsg("sys"), userMsg("summary2"), assistantMsg("shared-a"), userMsg("shared-u"), userMsg("go2")))
	h.wantAttempts("a", "b", "a", "b", "a", "b")
	if whys[4] == WhySession || whys[5] == WhySession {
		t.Errorf("ambiguous tail inherited session: whys = %v", whys)
	}
}

func TestOriginIDAndReasoningDoNotBreakMatch(t *testing.T) {
	h := newHarness(t, Config{}, accts("a", "b")...)
	sys1 := sysMsg("sys")
	sys1.Origin = &llm.Origin{Format: llm.FormatAnthropicMessages, Raw: json.RawMessage(`{"cache_control":{"type":"ephemeral"}}`)}
	u1 := userMsg("hello")
	u1.ID = "msg_1"
	u1.Origin = &llm.Origin{Format: llm.FormatAnthropicMessages, Raw: json.RawMessage(`{"a":1}`)}
	u1.Content[0].Origin = &llm.Origin{Format: llm.FormatAnthropicMessages, Raw: json.RawMessage(`{"cache_control":{"type":"ephemeral"}}`)}
	a1 := assistantMsg("reply 1")
	a1.ID = "msg_2"
	u2 := userMsg("follow up")
	u2.ID = "msg_3"

	h.run(chatReq(sys1, u1, reasoningItem("thinking 1"), a1, u2))

	u1b := userMsg("hello")
	u1b.ID = "msg_99"
	u1b.Origin = &llm.Origin{Format: llm.FormatAnthropicMessages, Raw: json.RawMessage(`{"a":2}`)}
	a1b := assistantMsg("reply 1")
	a1b.ID = "msg_100"
	u2b := userMsg("follow up")
	u2b.ID = "msg_101"
	a2 := assistantMsg("reply 2")
	u3 := userMsg("more")

	h.run(chatReq(sysMsg("sys"), u1b, a1b, u2b, reasoningItem("rewritten"), a2, u3))
	h.run(chatReq(sysMsg("sys"), userMsg("summary"), reasoningItem("before"), assistantMsg("reply 2"), reasoningItem("between"), userMsg("more"), userMsg("after")))
	h.wantAttempts("a", "a", "a")
}

func TestParentSessionInheritance(t *testing.T) {
	h := newHarness(t, Config{}, accts("a", "b")...)
	h.run(Request{LLM: llm.Request{Model: "m"}, Tenant: "t", Session: "other"})
	h.run(Request{LLM: llm.Request{Model: "m"}, Tenant: "t", Session: "s1"})
	h.run(Request{LLM: llm.Request{Model: "m"}, Tenant: "t", Session: "s2", Parent: "s1"})

	h.on("b", rateLimited(time.Minute), ok())
	h.run(Request{LLM: llm.Request{Model: "m"}, Tenant: "t", Session: "s1"})
	h.now = h.now.Add(2 * time.Minute)
	h.run(Request{LLM: llm.Request{Model: "m"}, Tenant: "t", Session: "s2", Parent: "s1"})
	h.wantAttempts("a", "b", "b", "b", "a", "b")
}

func TestNoUserMessageHasNoDerivedSession(t *testing.T) {
	h := newHarness(t, Config{}, accts("a", "b")...)
	req := chatReq(sysMsg("sys"))
	h.run(req)
	h.run(req)
	h.run(req)
	h.wantAttempts("a", "b", "a")
}

func benchmarkConversation() llm.Request {
	const chunkSize = 5 * 1024
	items := make([]llm.Item, 0, 200)
	items = append(items, sysMsg(strings.Repeat("system prompt ", 32)))
	items = append(items, userMsg("initial user prompt"))
	payload := strings.Repeat("x", chunkSize)
	for i := range 99 {
		items = append(items,
			llm.Item{
				Type:      llm.ItemTypeToolCall,
				CallID:    fmt.Sprintf("call_%d", i),
				Name:      "read_file",
				Arguments: fmt.Sprintf(`{"path":"file_%d.go","pad":"%s"}`, i, payload),
			},
			llm.Item{
				Type:   llm.ItemTypeToolResult,
				CallID: fmt.Sprintf("call_%d", i),
				Output: fmt.Sprintf("out_%d:%s", i, payload),
			},
		)
	}
	return llm.Request{Model: "m", Items: items}
}

func BenchmarkConversationOf(b *testing.B) {
	req := benchmarkConversation()
	b.ResetTimer()
	for b.Loop() {
		_ = conversationOf(req)
	}
}

func BenchmarkPairs(b *testing.B) {
	req := benchmarkConversation()
	c := conversationOf(req)
	b.ResetTimer()
	for b.Loop() {
		_ = pairs(c, maxContinuationPairs)
	}
}
