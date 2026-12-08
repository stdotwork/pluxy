package route

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/next/format/geminigenerate"
	"github.com/stdotwork/pluxy/next/llm"
)

func sysMsg(text string) llm.Item {
	return llm.Item{Type: llm.ItemTypeMessage, Role: llm.RoleSystem, Content: []llm.Part{{Type: llm.PartText, Text: text}}}
}

func devMsg(text string) llm.Item {
	return llm.Item{Type: llm.ItemTypeMessage, Role: llm.RoleDeveloper, Content: []llm.Part{{Type: llm.PartText, Text: text}}}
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

func nativeItem(raw string) llm.Item {
	return llm.Item{Type: llm.ItemTypeNative, Origin: &llm.Origin{Format: llm.FormatAnthropicMessages, Raw: json.RawMessage(raw)}}
}

func toolCallItem(callID, name, args string) llm.Item {
	return llm.Item{Type: llm.ItemTypeToolCall, CallID: callID, Name: name, Arguments: args}
}

func toolResultItem(callID, out string) llm.Item {
	return llm.Item{Type: llm.ItemTypeToolResult, CallID: callID, Output: out}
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
	calls := 0
	parent := func() string {
		calls++
		return "s1"
	}
	h.run(Request{LLM: llm.Request{Model: "m"}, Tenant: "t", Session: "s2", Parent: parent})
	if calls != 1 {
		t.Fatalf("parent called %d times on first lookup, want 1", calls)
	}

	h.on("b", rateLimited(time.Minute), ok())
	h.run(Request{LLM: llm.Request{Model: "m"}, Tenant: "t", Session: "s1"})
	h.now = h.now.Add(2 * time.Minute)
	h.run(Request{LLM: llm.Request{Model: "m"}, Tenant: "t", Session: "s2", Parent: parent})
	if calls != 1 {
		t.Fatalf("parent called %d times after own binding existed, want 1", calls)
	}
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

func TestOneTurnRequestsRotate(t *testing.T) {
	h := newHarness(t, Config{}, accts("a", "b")...)
	req := chatReq(sysMsg("sys"), userMsg("hello"))
	for range 6 {
		h.run(req)
	}
	h.wantAttempts("a", "b", "a", "b", "a", "b")
}

func TestChatOpeningThenDerivedKeySticks(t *testing.T) {
	h := newHarness(t, Config{}, accts("a", "b")...)
	var whys []string
	run := func(req Request) {
		req.Attempting = func(at Attempt) { whys = append(whys, at.Why) }
		h.run(req)
	}
	run(chatReq(sysMsg("sys"), userMsg("hi")))
	run(chatReq(sysMsg("sys"), userMsg("hi"), assistantMsg("yo"), userMsg("q2")))
	run(chatReq(sysMsg("sys"), userMsg("hi")))
	run(chatReq(sysMsg("sys"), userMsg("hi"), assistantMsg("yo"), userMsg("q2"), assistantMsg("r2"), userMsg("q3")))
	h.wantAttempts("a", "a", "b", "a")
	if whys[1] != WhySession || whys[3] != WhySession {
		t.Errorf("whys = %v, want session affinity on turns 2 and 3", whys)
	}
}

func TestSameOpeningDifferentRepliesStaySeparate(t *testing.T) {
	h := newHarness(t, Config{}, accts("a", "b", "c")...)
	h.run(chatReq(sysMsg("sys"), userMsg("same")))
	h.run(chatReq(sysMsg("sys"), userMsg("same"), assistantMsg("reply-A"), userMsg("q2")))
	h.run(chatReq(sysMsg("sys"), userMsg("same")))
	h.run(chatReq(sysMsg("sys"), userMsg("same"), assistantMsg("reply-B"), userMsg("q2")))

	h.on("b", rateLimited(time.Minute), ok())
	h.run(chatReq(sysMsg("sys"), userMsg("same"), assistantMsg("reply-B"), userMsg("q2"), assistantMsg("rB2"), userMsg("q3")))
	h.now = h.now.Add(2 * time.Minute)
	h.run(chatReq(sysMsg("sys"), userMsg("same"), assistantMsg("reply-B"), userMsg("q2"), assistantMsg("rB2"), userMsg("q3"), assistantMsg("rB3"), userMsg("q4")))
	h.run(chatReq(sysMsg("sys"), userMsg("same"), assistantMsg("reply-A"), userMsg("q2"), assistantMsg("rA2"), userMsg("q3")))
	h.wantAttempts("a", "a", "b", "b", "b", "c", "c", "a")
}

func TestTailsAndOpeningsScopedByTenantAndModel(t *testing.T) {
	h := newHarness(t, Config{}, accts("a", "b")...)
	var whys []string
	run := func(tenant, model string, items ...llm.Item) {
		req := Request{
			LLM:        llm.Request{Model: model, Items: items},
			Tenant:     tenant,
			Attempting: func(at Attempt) { whys = append(whys, at.Why) },
		}
		h.run(req)
	}

	run("t1", "m1", sysMsg("sys"), userMsg("open"))
	run("t2", "m1", sysMsg("sys"), userMsg("open"), assistantMsg("r"), userMsg("q"))
	run("t1", "m2", sysMsg("sys"), userMsg("open"), assistantMsg("r"), userMsg("q"))

	run("t1", "m1", sysMsg("sys"), userMsg("u1"), assistantMsg("a1"), userMsg("u2"))
	run("t2", "m1", sysMsg("sys"), userMsg("sum1"), assistantMsg("a1"), userMsg("u2"), userMsg("next"))
	run("t1", "m2", sysMsg("sys"), userMsg("sum2"), assistantMsg("a1"), userMsg("u2"), userMsg("next"))

	for _, idx := range []int{1, 2, 4, 5} {
		if whys[idx] == WhySession {
			t.Errorf("request %d crossed tenant/model boundary: whys = %v", idx, whys)
		}
	}
}

func TestOldTailReplacedOnNextTurn(t *testing.T) {
	h := newHarness(t, Config{}, accts("a", "b")...)
	var whys []string
	run := func(req Request) {
		req.Attempting = func(at Attempt) { whys = append(whys, at.Why) }
		h.run(req)
	}
	run(chatReq(sysMsg("sys"), userMsg("u1"), assistantMsg("a1"), userMsg("u2")))
	run(chatReq(sysMsg("sys"), userMsg("u1"), assistantMsg("a1"), userMsg("u2"), assistantMsg("a2"), userMsg("u3")))
	run(chatReq(sysMsg("sys"), userMsg("sum1"), assistantMsg("a1"), userMsg("u2"), userMsg("next")))
	run(chatReq(sysMsg("sys"), userMsg("sum2"), assistantMsg("a2"), userMsg("u3"), userMsg("next")))
	h.wantAttempts("a", "a", "b", "a")
	if whys[2] == WhySession {
		t.Errorf("old tail still matched: whys = %v", whys)
	}
	if whys[3] != WhySession {
		t.Errorf("current tail did not match: whys = %v", whys)
	}
}

func TestTailsAndOpeningsExpireAfterTTL(t *testing.T) {
	h := newHarness(t, affinityConfig(t, `{"session_affinity": {"ttl_ms": 60000}}`), accts("a", "b")...)
	var whys []string
	run := func(req Request) {
		req.Attempting = func(at Attempt) { whys = append(whys, at.Why) }
		h.run(req)
	}
	run(chatReq(sysMsg("sys"), userMsg("open")))
	h.now = h.now.Add(2 * time.Minute)
	run(chatReq(sysMsg("sys"), userMsg("open"), assistantMsg("r"), userMsg("q")))
	if whys[1] == WhySession {
		t.Errorf("expired opening matched: whys = %v", whys)
	}

	run(chatReq(sysMsg("sys"), userMsg("u1"), assistantMsg("a1"), userMsg("u2")))
	h.now = h.now.Add(2 * time.Minute)
	run(chatReq(sysMsg("sys"), userMsg("sum"), assistantMsg("a1"), userMsg("u2"), userMsg("next")))
	if whys[3] == WhySession {
		t.Errorf("expired tail matched: whys = %v", whys)
	}
}

func TestDeveloperMessageCountsAsSystem(t *testing.T) {
	h := newHarness(t, Config{}, accts("a", "b")...)
	var whys []string
	run := func(req Request) {
		req.Attempting = func(at Attempt) { whys = append(whys, at.Why) }
		h.run(req)
	}
	run(chatReq(devMsg("sys"), userMsg("hi")))
	run(chatReq(sysMsg("sys"), userMsg("hi"), assistantMsg("r"), userMsg("q")))
	run(chatReq(devMsg("other"), userMsg("hi"), assistantMsg("r"), userMsg("q")))
	h.wantAttempts("a", "a", "b")
	if whys[1] != WhySession || whys[2] == WhySession {
		t.Errorf("whys = %v, want developer message to match system message only", whys)
	}
}

func TestToolCallDifferentCallIDMatchesAfterCompaction(t *testing.T) {
	h := newHarness(t, Config{}, accts("a", "b")...)
	var whys []string
	run := func(req Request) {
		req.Attempting = func(at Attempt) { whys = append(whys, at.Why) }
		h.run(req)
	}
	run(chatReq(sysMsg("sys"), userMsg("u1"), toolCallItem("call_1", "read", `{"p":"a"}`), toolResultItem("call_1", "ok")))
	run(chatReq(sysMsg("sys"), userMsg("sum"), toolCallItem("call_99", "read", `{"p":"a"}`), toolResultItem("call_99", "ok"), userMsg("next")))
	h.wantAttempts("a", "a")
	if whys[1] != WhySession {
		t.Errorf("compacted tool call with different CallID missed: whys = %v", whys)
	}
}

func TestNativeItemsSkipped(t *testing.T) {
	h := newHarness(t, Config{}, accts("a", "b")...)
	var whys []string
	run := func(req Request) {
		req.Attempting = func(at Attempt) { whys = append(whys, at.Why) }
		h.run(req)
	}
	run(chatReq(sysMsg("sys"), userMsg("one"), nativeItem(`{"type":"server_tool"}`)))
	run(chatReq(sysMsg("sys"), userMsg("one"), nativeItem(`{"type":"server_tool"}`)))
	if whys[1] == WhySession {
		t.Errorf("native item counted as reply: whys = %v", whys)
	}

	run(chatReq(sysMsg("sys"), userMsg("u1"), assistantMsg("a1"), userMsg("u2")))
	run(chatReq(sysMsg("sys"), userMsg("u1"), nativeItem(`{"a":1}`), assistantMsg("a1"), nativeItem(`{"a":2}`), userMsg("u2"), nativeItem(`{"a":3}`)))
	run(chatReq(sysMsg("sys"), userMsg("sum"), assistantMsg("a1"), nativeItem(`{"a":4}`), userMsg("u2"), nativeItem(`{"a":5}`), userMsg("next")))
	h.wantAttempts("a", "b", "a", "a", "a")
	if whys[3] != WhySession || whys[4] != WhySession {
		t.Errorf("native items broke match: whys = %v", whys)
	}
}

func TestCountRequestWritesNoAffinity(t *testing.T) {
	h := newHarness(t, Config{}, accts("a", "b")...)
	var whys []string
	run := func(req Request) {
		req.Attempting = func(at Attempt) { whys = append(whys, at.Why) }
		h.run(req)
	}
	countSess := chatReq(sysMsg("sys"), userMsg("u1"), assistantMsg("a1"), userMsg("u2"))
	countSess.Session = "s1"
	countSess.Count = true
	run(countSess)
	run(chatReq(sysMsg("sys"), userMsg("sum"), assistantMsg("a1"), userMsg("u2"), userMsg("next")))
	if whys[1] == WhySession {
		t.Errorf("count request recorded a tail: whys = %v", whys)
	}

	countOpen := chatReq(sysMsg("sys"), userMsg("count-open"))
	countOpen.Count = true
	run(countOpen)
	run(chatReq(sysMsg("sys"), userMsg("count-open"), assistantMsg("r"), userMsg("q")))
	if whys[3] == WhySession {
		t.Errorf("count request recorded an opening: whys = %v", whys)
	}

	run(Request{LLM: llm.Request{Model: "m"}, Tenant: "t", Session: "s1"})
	if whys[4] == WhySession {
		t.Errorf("count request bound session: whys = %v", whys)
	}
	h.wantAttempts("a", "b", "a", "b", "a")
}

func TestCountOnBoundChatKeepsTail(t *testing.T) {
	h := newHarness(t, Config{}, accts("a", "b")...)
	var whys []string
	run := func(req Request) {
		req.Attempting = func(at Attempt) { whys = append(whys, at.Why) }
		h.run(req)
	}
	turn := chatReq(sysMsg("sys"), userMsg("u1"), assistantMsg("a1"), userMsg("u2"))
	run(turn)
	countTurn := turn
	countTurn.Count = true
	run(countTurn)
	run(chatReq(sysMsg("sys"), userMsg("sum"), assistantMsg("a1"), userMsg("u2"), userMsg("next")))
	h.wantAttempts("a", "a", "a")
	if whys[1] != WhySession {
		t.Errorf("count request missed existing binding: whys = %v", whys)
	}
	if whys[2] != WhySession {
		t.Errorf("compacted chat missed after count: whys = %v", whys)
	}
}

type geminiPart struct {
	Text string `json:"text"`
}

type geminiContent struct {
	Role  string       `json:"role"`
	Parts []geminiPart `json:"parts"`
}

func geminiChatReq(t *testing.T, sys string, contents ...geminiContent) Request {
	t.Helper()
	payload := struct {
		SystemInstruction geminiContent   `json:"systemInstruction"`
		Contents          []geminiContent `json:"contents"`
	}{
		SystemInstruction: geminiContent{Parts: []geminiPart{{Text: sys}}},
		Contents:          contents,
	}
	body, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	req, err := geminigenerate.ParseRequest("m", false, body)
	if err != nil {
		t.Fatal(err)
	}
	return Request{LLM: req, Tenant: "t"}
}

func gMsg(role, text string) geminiContent {
	return geminiContent{Role: role, Parts: []geminiPart{{Text: text}}}
}

func TestGeminiCLIOpeningAndCompaction(t *testing.T) {
	h := newHarness(t, Config{}, accts("a", "b", "c")...)
	var whys []string
	run := func(req Request) {
		req.Attempting = func(at Attempt) { whys = append(whys, at.Why) }
		h.run(req)
	}

	const (
		sys = "You are Gemini CLI."
		env = "This is the Gemini CLI. Date: 2026-04-01. OS: linux. Workspace: /work/pluxy"
		ack = "Got it. Thanks for the additional context!"
	)

	c1t1 := geminiChatReq(t, sys, gMsg("user", env), gMsg("user", "fix auth"))
	c2t1 := geminiChatReq(t, sys, gMsg("user", env), gMsg("user", "add metrics"))
	c1t2 := geminiChatReq(t, sys, gMsg("user", env), gMsg("user", "fix auth"), gMsg("model", "checking auth"), gMsg("user", "check token.go"))
	c2t2 := geminiChatReq(t, sys, gMsg("user", env), gMsg("user", "add metrics"), gMsg("model", "adding metrics"), gMsg("user", "use prom"))

	if conversationOf(c1t2.LLM).key == conversationOf(c2t2.LLM).key {
		t.Fatal("two Gemini CLI chats in the same project got the same derived key")
	}

	run(c1t1)
	run(c2t1)
	run(c1t2)
	run(c2t2)

	c3t1 := geminiChatReq(t, sys, gMsg("user", env), gMsg("user", "write docs"))
	run(c3t1)

	c1Compact := geminiChatReq(t, sys,
		gMsg("user", env),
		gMsg("user", "summary of chat 1"),
		gMsg("model", ack),
		gMsg("model", "checking auth"),
		gMsg("user", "check token.go"),
		gMsg("user", "continue auth"),
	)
	c2Compact := geminiChatReq(t, sys,
		gMsg("user", env),
		gMsg("user", "summary of chat 2"),
		gMsg("model", ack),
		gMsg("model", "adding metrics"),
		gMsg("user", "use prom"),
		gMsg("user", "continue metrics"),
	)
	run(c1Compact)
	run(c2Compact)

	h.wantAttempts("a", "b", "a", "b", "c", "a", "b")
	if whys[1] == WhySession || whys[4] == WhySession {
		t.Errorf("new chat in same project inherited another chat's opening: whys = %v", whys)
	}
	if whys[2] != WhySession || whys[3] != WhySession {
		t.Errorf("turn 2 missed opening hint: whys = %v", whys)
	}
	if whys[5] != WhySession || whys[6] != WhySession {
		t.Errorf("compacted chat missed its account by tail: whys = %v", whys)
	}
}

func TestDeadOpeningHintFallsThroughToTail(t *testing.T) {
	h := newHarness(t, Config{}, accts("a", "b", "c")...)
	var whys []string
	run := func(req Request) {
		req.Attempting = func(at Attempt) { whys = append(whys, at.Why) }
		h.run(req)
	}

	run(chatReq(sysMsg("sys"), userMsg("summary")))
	run(chatReq(sysMsg("sys"), userMsg("chat"), assistantMsg("r1"), userMsg("q2")))

	h.on("a", rateLimited(time.Hour))
	pinA := h.req("m")
	pinA.Pin = "a"
	h.run(pinA)

	run(chatReq(sysMsg("sys"), userMsg("summary"), assistantMsg("r1"), userMsg("q2"), userMsg("next")))

	h.wantAttempts("a", "b", "a", "b")
	if whys[2] != WhySession {
		t.Errorf("compacted request with cooling opening hint missed tail match: whys = %v", whys)
	}
}

func TestExplicitSessionDoesNotUseOpening(t *testing.T) {
	h := newHarness(t, Config{}, accts("a", "b")...)
	var whys []string
	run := func(req Request) {
		req.Attempting = func(at Attempt) { whys = append(whys, at.Why) }
		h.run(req)
	}

	run(chatReq(sysMsg("sys"), userMsg("open")))
	explicit := chatReq(sysMsg("sys"), userMsg("open"), assistantMsg("r"), userMsg("q"))
	explicit.Session = "explicit-1"
	run(explicit)

	h.wantAttempts("a", "b")
	if whys[1] == WhySession {
		t.Errorf("explicit session used opening hint: whys = %v", whys)
	}
}

func TestRecordOpeningIgnoresChangedAccount(t *testing.T) {
	t.Run("reload", func(t *testing.T) {
		h := newHarness(t, Config{}, accts("a", "b")...)
		old := h.r
		h.onAttempt = func(id string) {
			if id == "a" && h.r == old {
				h.reload(Config{}, withSettings(Account{ID: "a"}, `{"x":1}`), Account{ID: "b", Priority: 1})
			}
		}
		h.runOn(old, chatReq(sysMsg("sys"), userMsg("open")))
		h.onAttempt = nil
		h.attempts = nil

		var why string
		turn2 := chatReq(sysMsg("sys"), userMsg("open"), assistantMsg("r"), userMsg("q"))
		turn2.Attempting = func(at Attempt) { why = at.Why }
		h.run(turn2)
		h.wantAttempts("b")
		if why == WhySession {
			t.Errorf("changed account kept opening after reload: why = %q", why)
		}
	})

	t.Run("SetAccounts", func(t *testing.T) {
		h := newHarness(t, Config{}, accts("a", "b")...)
		h.onAttempt = func(id string) {
			if id == "a" {
				h.onAttempt = nil
				h.setAccounts(withSettings(Account{ID: "a"}, `{"x":1}`), Account{ID: "b", Priority: 1})
			}
		}
		h.run(chatReq(sysMsg("sys"), userMsg("open")))
		h.attempts = nil

		var why string
		turn2 := chatReq(sysMsg("sys"), userMsg("open"), assistantMsg("r"), userMsg("q"))
		turn2.Attempting = func(at Attempt) { why = at.Why }
		h.run(turn2)
		h.wantAttempts("b")
		if why == WhySession {
			t.Errorf("changed account kept opening after SetAccounts: why = %q", why)
		}
	})
}

func TestAffinityCapsEvictAndStayBounded(t *testing.T) {
	defer func(b, o int) {
		maxBindings = b
		maxOpenings = o
	}(maxBindings, maxOpenings)
	maxBindings = 4
	maxOpenings = 4

	f := newAffinity()
	a := &Account{ID: "a"}
	t0 := time.Unix(1_700_000_000, 0)
	ttl := time.Minute

	f.bind(affinityKey{tenant: "t", model: "m", session: "s0"}, a, "m", 1, 100, true, t0, ttl)
	for i := 1; i < 4; i++ {
		f.bind(affinityKey{tenant: "t", model: "m", session: fmt.Sprintf("s%d", i)}, a, "m", 1, uint64(100+i), true, t0.Add(30*time.Second), ttl)
	}

	t1 := t0.Add(61 * time.Second)
	f.bind(affinityKey{tenant: "t", model: "m", session: "s4"}, a, "m", 1, 104, true, t1, ttl)
	if len(f.bindings) > maxBindings || len(f.tails) > maxBindings {
		t.Fatalf("maps exceeded cap %d: bindings=%d tails=%d", maxBindings, len(f.bindings), len(f.tails))
	}
	if _, ok := f.bindings[affinityKey{tenant: "t", model: "m", session: "s0"}]; ok {
		t.Error("expired binding s0 was not evicted when full")
	}
	if _, ok := f.tails[tailKey{tenant: "t", model: "m", sys: 1, pair: 100}]; ok {
		t.Error("expired binding s0's tail was not dropped on eviction")
	}
	for _, s := range []string{"s1", "s2", "s3", "s4"} {
		if _, ok := f.lookup(affinityKey{tenant: "t", model: "m", session: s}, t1); !ok {
			t.Errorf("binding %s missing after evicting expired entry", s)
		}
	}

	f.bind(affinityKey{tenant: "t", model: "m", session: "s5"}, a, "m", 1, 105, true, t1, ttl)
	if len(f.bindings) > maxBindings || len(f.tails) > maxBindings {
		t.Fatalf("maps exceeded cap %d after live eviction: bindings=%d tails=%d", maxBindings, len(f.bindings), len(f.tails))
	}
	if _, ok := f.lookup(affinityKey{tenant: "t", model: "m", session: "s5"}, t1); !ok {
		t.Error("new binding s5 refused when map was full of live entries")
	}

	f2 := newAffinity()
	f2.tails[tailKey{tenant: "t", model: "m", sys: 1, pair: 1}] = tailEntry{session: "old", expires: t0.Add(ttl)}
	for i := 2; i <= 4; i++ {
		f2.tails[tailKey{tenant: "t", model: "m", sys: 1, pair: uint64(i)}] = tailEntry{session: fmt.Sprintf("live%d", i), expires: t0.Add(30*time.Second + ttl)}
	}
	f2.bind(affinityKey{tenant: "t", model: "m", session: "new1"}, a, "m", 1, 5, true, t1, ttl)
	if len(f2.tails) > maxBindings {
		t.Fatalf("tails exceeded cap %d: got %d", maxBindings, len(f2.tails))
	}
	if _, ok := f2.tails[tailKey{tenant: "t", model: "m", sys: 1, pair: 1}]; ok {
		t.Error("expired tail was not evicted when tails map was full")
	}
	for _, p := range []uint64{2, 3, 4, 5} {
		if _, ok := f2.tails[tailKey{tenant: "t", model: "m", sys: 1, pair: p}]; !ok {
			t.Errorf("tail %d missing after evicting expired tail", p)
		}
	}
	f2.bind(affinityKey{tenant: "t", model: "m", session: "new2"}, a, "m", 1, 6, true, t1, ttl)
	if len(f2.tails) > maxBindings {
		t.Fatalf("tails exceeded cap %d after live eviction: got %d", maxBindings, len(f2.tails))
	}
	if _, ok := f2.tails[tailKey{tenant: "t", model: "m", sys: 1, pair: 6}]; !ok {
		t.Error("new tail refused when tails map was full of live entries")
	}

	f3 := newAffinity()
	f3.recordOpening(openingKey{tenant: "t", model: "m", opening: 1}, a, "m", t0, ttl)
	for i := 2; i <= 4; i++ {
		f3.recordOpening(openingKey{tenant: "t", model: "m", opening: uint64(i)}, a, "m", t0.Add(30*time.Second), ttl)
	}
	f3.recordOpening(openingKey{tenant: "t", model: "m", opening: 5}, a, "m", t1, ttl)
	if len(f3.openings) > maxOpenings {
		t.Fatalf("openings exceeded cap %d: got %d", maxOpenings, len(f3.openings))
	}
	if _, ok := f3.openings[openingKey{tenant: "t", model: "m", opening: 1}]; ok {
		t.Error("expired opening was not evicted when full")
	}
	for _, o := range []uint64{2, 3, 4, 5} {
		if _, ok := f3.lookupOpening(openingKey{tenant: "t", model: "m", opening: o}, t1); !ok {
			t.Errorf("opening %d missing after evicting expired opening", o)
		}
	}
	f3.recordOpening(openingKey{tenant: "t", model: "m", opening: 6}, a, "m", t1, ttl)
	if len(f3.openings) > maxOpenings {
		t.Fatalf("openings exceeded cap %d after live eviction: got %d", maxOpenings, len(f3.openings))
	}
	if _, ok := f3.lookupOpening(openingKey{tenant: "t", model: "m", opening: 6}, t1); !ok {
		t.Error("new opening refused when openings map was full of live entries")
	}

	t2 := t1.Add(2 * ttl)
	if _, ok := f.lookup(affinityKey{tenant: "t", model: "m", session: "s5"}, t2); ok {
		t.Error("lookup returned expired binding")
	}
	if _, exists := f.bindings[affinityKey{tenant: "t", model: "m", session: "s5"}]; exists {
		t.Error("lookup did not delete expired binding")
	}
	if _, exists := f.tails[tailKey{tenant: "t", model: "m", sys: 1, pair: 105}]; exists {
		t.Error("lookup did not drop expired binding's tail")
	}
	if _, ok := f3.lookupOpening(openingKey{tenant: "t", model: "m", opening: 6}, t2); ok {
		t.Error("lookupOpening returned expired opening")
	}
	if _, exists := f3.openings[openingKey{tenant: "t", model: "m", opening: 6}]; exists {
		t.Error("lookupOpening did not delete expired opening")
	}
}

func TestAffinityEvictsSoonestExpiringWhenNoneExpired(t *testing.T) {
	defer func(b, o int) {
		maxBindings = b
		maxOpenings = o
	}(maxBindings, maxOpenings)
	const n = 16
	maxBindings = n
	maxOpenings = n

	a := &Account{ID: "a"}
	t0 := time.Unix(1_700_000_000, 0)
	soonest := 7

	ttlFor := func(i int) time.Duration {
		if i == soonest {
			return time.Minute
		}
		return time.Duration(i+2) * time.Minute
	}

	f := newAffinity()
	for i := range n {
		f.bind(affinityKey{tenant: "t", model: "m", session: fmt.Sprintf("s%d", i)}, a, "m", 1, uint64(100+i), true, t0, ttlFor(i))
	}
	f.bind(affinityKey{tenant: "t", model: "m", session: "sNew"}, a, "m", 1, 200, true, t0, 30*time.Minute)
	if _, ok := f.bindings[affinityKey{tenant: "t", model: "m", session: fmt.Sprintf("s%d", soonest)}]; ok {
		t.Errorf("soonest-expiring binding s%d was not evicted", soonest)
	}
	if _, ok := f.tails[tailKey{tenant: "t", model: "m", sys: 1, pair: uint64(100 + soonest)}]; ok {
		t.Errorf("evicted binding s%d kept its tail", soonest)
	}
	for i := range n {
		if i == soonest {
			continue
		}
		if _, ok := f.lookup(affinityKey{tenant: "t", model: "m", session: fmt.Sprintf("s%d", i)}, t0); !ok {
			t.Errorf("binding s%d was evicted instead of soonest-expiring s%d", i, soonest)
		}
	}
	if _, ok := f.lookup(affinityKey{tenant: "t", model: "m", session: "sNew"}, t0); !ok {
		t.Error("new binding sNew missing")
	}

	f2 := newAffinity()
	for i := range n {
		f2.tails[tailKey{tenant: "t", model: "m", sys: 1, pair: uint64(i)}] = tailEntry{session: fmt.Sprintf("s%d", i), expires: t0.Add(ttlFor(i))}
	}
	f2.bind(affinityKey{tenant: "t", model: "m", session: "sNew"}, a, "m", 1, 200, true, t0, 30*time.Minute)
	if _, ok := f2.tails[tailKey{tenant: "t", model: "m", sys: 1, pair: uint64(soonest)}]; ok {
		t.Errorf("soonest-expiring tail %d was not evicted", soonest)
	}
	for i := range n {
		if i == soonest {
			continue
		}
		if _, ok := f2.tails[tailKey{tenant: "t", model: "m", sys: 1, pair: uint64(i)}]; !ok {
			t.Errorf("tail %d was evicted instead of soonest-expiring %d", i, soonest)
		}
	}

	f3 := newAffinity()
	for i := range n {
		f3.recordOpening(openingKey{tenant: "t", model: "m", opening: uint64(i)}, a, "m", t0, ttlFor(i))
	}
	f3.recordOpening(openingKey{tenant: "t", model: "m", opening: 200}, a, "m", t0, 30*time.Minute)
	if _, ok := f3.openings[openingKey{tenant: "t", model: "m", opening: uint64(soonest)}]; ok {
		t.Errorf("soonest-expiring opening %d was not evicted", soonest)
	}
	for i := range n {
		if i == soonest {
			continue
		}
		if _, ok := f3.lookupOpening(openingKey{tenant: "t", model: "m", opening: uint64(i)}, t0); !ok {
			t.Errorf("opening %d was evicted instead of soonest-expiring %d", i, soonest)
		}
	}
}

func TestAccountRemovedDropsOpeningsAndTails(t *testing.T) {
	t.Run("SetAccounts", func(t *testing.T) {
		h := newHarness(t, Config{}, accts("a", "b")...)
		var whys []string
		run := func(req Request) {
			req.Attempting = func(at Attempt) { whys = append(whys, at.Why) }
			h.run(req)
		}
		run(chatReq(sysMsg("sys"), userMsg("open")))
		run(chatReq(sysMsg("sys"), userMsg("filler")))
		run(chatReq(sysMsg("sys"), userMsg("u1"), assistantMsg("a1"), userMsg("u2")))

		if err := h.r.SetAccounts([]Account{{ID: "a", Held: HealthDisabled}, {ID: "b"}}, nil); err != nil {
			t.Fatal(err)
		}
		if err := h.r.SetAccounts(accts("a", "b"), nil); err != nil {
			t.Fatal(err)
		}

		run(chatReq(sysMsg("sys"), userMsg("open"), assistantMsg("r"), userMsg("q")))
		run(chatReq(sysMsg("sys"), userMsg("sum"), assistantMsg("a1"), userMsg("u2"), userMsg("next")))
		if whys[3] == WhySession || whys[4] == WhySession {
			t.Errorf("removed account kept opening/tail: whys = %v", whys)
		}
	})

	t.Run("Retain", func(t *testing.T) {
		h := newHarness(t, Config{}, accts("a", "b")...)
		var whys []string
		run := func(req Request) {
			req.Attempting = func(at Attempt) { whys = append(whys, at.Why) }
			h.run(req)
		}
		run(chatReq(sysMsg("sys"), userMsg("open")))
		run(chatReq(sysMsg("sys"), userMsg("filler")))
		run(chatReq(sysMsg("sys"), userMsg("u1"), assistantMsg("a1"), userMsg("u2")))

		same := func(_, _ *Account) bool { return true }
		r2, err := New(Config{}, accts("b"), h.attempt, h.r.state)
		if err != nil {
			t.Fatal(err)
		}
		h.r.state.Retain(h.r, r2, same)
		r3, err := New(Config{}, accts("a", "b"), h.attempt, h.r.state)
		if err != nil {
			t.Fatal(err)
		}
		h.r.state.Retain(r2, r3, same)
		r3.now = h.r.now
		h.r = r3

		run(chatReq(sysMsg("sys"), userMsg("open"), assistantMsg("r"), userMsg("q")))
		run(chatReq(sysMsg("sys"), userMsg("sum"), assistantMsg("a1"), userMsg("u2"), userMsg("next")))
		if whys[3] == WhySession || whys[4] == WhySession {
			t.Errorf("Retain kept dropped account opening/tail: whys = %v", whys)
		}
	})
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

func TestUnusableOwnBindingFallsThroughToParent(t *testing.T) {
	h := newHarness(t, Config{}, accts("a", "b", "c")...)
	var whys []string
	run := func(req Request) {
		req.Attempting = func(at Attempt) { whys = append(whys, at.Why) }
		h.run(req)
	}
	run(Request{LLM: llm.Request{Model: "m"}, Tenant: "t", Session: "s1"})
	run(Request{LLM: llm.Request{Model: "m"}, Tenant: "t", Session: "s2"})

	h.on("b", rateLimited(time.Hour))
	pinB := h.req("m")
	pinB.Pin = "b"
	run(pinB)

	run(Request{LLM: llm.Request{Model: "m"}, Tenant: "t", Session: "s2", Parent: func() string { return "s1" }})
	h.wantAttempts("a", "b", "b", "a")
	if whys[3] != WhySession {
		t.Errorf("session whose own account is out did not take its parent's: whys = %v", whys)
	}
}

func TestEvictedBindingDoesNotShadowLiveTail(t *testing.T) {
	defer func(b int) { maxBindings = b }(maxBindings)
	maxBindings = 2

	f := newAffinity()
	a, b := &Account{ID: "a"}, &Account{ID: "b"}
	t0 := time.Unix(1_700_000_000, 0)
	ttl := time.Minute
	key := func(s string) affinityKey { return affinityKey{tenant: "t", model: "m", session: s} }

	f.bind(key("old"), a, "m", 1, 10, true, t0, ttl)
	f.bind(key("live"), b, "m", 1, 20, true, t0.Add(time.Second), ttl)
	f.bind(key("new"), b, "m", 1, 0, false, t0.Add(2*time.Second), ttl)
	if _, ok := f.bindings[key("old")]; ok {
		t.Fatal("oldest binding was not evicted when full")
	}

	sess, ok := f.continued("t", "m", 1, []uint64{10, 20}, t0.Add(3*time.Second))
	if !ok || sess != "live" {
		t.Errorf("continued = %q, %v; want the live session behind the evicted one's tail", sess, ok)
	}
}

func TestContinuedDeletesExpiredTails(t *testing.T) {
	f := newAffinity()
	a := &Account{ID: "a"}
	t0 := time.Unix(1_700_000_000, 0)
	f.bind(affinityKey{tenant: "t", model: "m", session: "s"}, a, "m", 1, 10, true, t0, time.Minute)

	if _, ok := f.continued("t", "m", 1, []uint64{10}, t0.Add(2*time.Minute)); ok {
		t.Error("expired tail matched")
	}
	if len(f.tails) != 0 {
		t.Errorf("expired tail kept after continued read it: %d tails", len(f.tails))
	}
}
