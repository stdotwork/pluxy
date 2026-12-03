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

func TestCountRequestRecordsNoTailOrOpening(t *testing.T) {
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
	if whys[4] != WhySession {
		t.Errorf("count request lost session binding: whys = %v", whys)
	}
	h.wantAttempts("a", "b", "a", "b", "a")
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
