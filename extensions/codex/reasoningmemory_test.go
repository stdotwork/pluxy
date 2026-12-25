package main

import (
	"context"
	"encoding/json"
	"io"
	"slices"
	"strconv"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stdotwork/pluxy/internal/host"
	"github.com/stdotwork/pluxy/sdk"
	"github.com/stdotwork/pluxy/sdk/conformance"
	"github.com/stdotwork/pluxy/sdk/llm"
	"github.com/stdotwork/pluxy/sdk/protocol"
	"github.com/stdotwork/pluxy/sdk/sdktest"
)

func reasoningBy(token string, n int) string {
	return "gAAAAA" + token + "-" + strconv.Itoa(n)
}

func reasoningIn(body map[string]any) []string {
	out := []string{}
	items, _ := body["input"].([]any)
	for _, it := range items {
		m, _ := it.(map[string]any)
		if enc, ok := m["encrypted_content"].(string); ok {
			out = append(out, enc)
		}
	}
	return out
}

func readableBy(token string, body map[string]any) bool {
	for _, enc := range reasoningIn(body) {
		if !strings.HasPrefix(enc, "gAAAAA"+token+"-") {
			return false
		}
	}
	return true
}

type movingConversation struct {
	t     *testing.T
	ext   *host.Extension
	u     *reasoningUpstream
	items []string
}

func startConversation(t *testing.T) *movingConversation {
	t.Helper()
	ext, err := host.Start(conformance.BuildExtension(t, "pluxy-extension.json", "."), host.Options{Log: io.Discard})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(ext.Stop)
	u := newReasoningUpstream(t, 0, foreignReasoningRefusal)
	u.ownReasoning = true
	return &movingConversation{t: t, ext: ext, u: u}
}

func (c *movingConversation) turn(account, policy string) (uploads []map[string]any, lost []string, failure *llm.Error) {
	c.t.Helper()
	c.items = append(c.items, `{"role":"user","content":"go"}`)
	before := len(c.u.requests())
	settingsJSON, _ := json.Marshal(map[string]any{"base_url": c.u.URL})
	req := responsesReq("gpt-6.1-sol", `{"model":"gpt-6.1-sol","input":[`+strings.Join(c.items, ",")+`]}`, nil)
	req.DropPolicy = policy
	s := c.ext.Generate(context.Background(), protocol.Account{ID: account, Settings: settingsJSON, Credential: subscription(account, "")}, req)
	defer s.Close()
	for {
		ev := s.Next()
		switch {
		case ev.Type == llm.EventError:
			failure = ev.Error
		case ev.Type == llm.EventResponseStart && ev.Response.Translation != nil:
			lost = ev.Response.Translation.DroppedPaths()
		case ev.Type == llm.EventItemEnd && ev.Opaque != nil:
			c.items = append(c.items, `{"type":"reasoning","id":"rs_x","summary":[],"encrypted_content":"`+ev.Opaque.Data+`"}`)
		}
		if ev.Terminal() {
			break
		}
	}
	return c.u.requests()[before:], lost, failure
}

func TestRefusedReasoningIsLeftOutOfLaterTurns(t *testing.T) {
	c := startConversation(t)
	a := func(n int) string { return reasoningBy("a", n) }
	b := func(n int) string { return reasoningBy("b", n) }
	for i, turn := range []struct {
		account string
		sent    [][]string
		lost    []string
	}{
		{"a", [][]string{{}}, nil},
		{"a", [][]string{{a(1)}}, nil},
		{"b", [][]string{{a(1), a(2)}, {}}, []string{"input[1]", "input[3]"}},
		{"b", [][]string{{b(4)}}, []string{"input[1]", "input[3]"}},
		{"b", [][]string{{b(4), b(5)}}, []string{"input[1]", "input[3]"}},
		{"a", [][]string{{a(1), a(2), b(4), b(5), b(6)}, {a(1), a(2)}}, []string{"input[5]", "input[7]", "input[9]"}},
		{"a", [][]string{{a(1), a(2), a(8)}}, []string{"input[5]", "input[7]", "input[9]"}},
		{"b", [][]string{{b(4), b(5), b(6), a(8), a(9)}, {b(4), b(5), b(6)}}, []string{"input[1]", "input[3]", "input[11]", "input[13]"}},
	} {
		uploads, lost, failure := c.turn(turn.account, "")
		if failure != nil {
			t.Fatalf("turn %d on %s failed: %+v", i+1, turn.account, failure)
		}
		sent := [][]string{}
		for _, u := range uploads {
			sent = append(sent, reasoningIn(u))
		}
		if !slices.EqualFunc(sent, turn.sent, slices.Equal[[]string]) {
			t.Errorf("turn %d on %s uploaded reasoning %v, want %v", i+1, turn.account, sent, turn.sent)
		}
		if !slices.Equal(lost, turn.lost) {
			t.Errorf("turn %d on %s reported %v dropped, want %v", i+1, turn.account, lost, turn.lost)
		}
	}
}

func TestRejectPolicyStillSendsRefusedReasoning(t *testing.T) {
	c := startConversation(t)
	c.turn("a", "")
	c.turn("b", "")
	uploads, _, failure := c.turn("b", llm.DropReject)
	if len(uploads) != 1 || !slices.Contains(reasoningIn(uploads[0]), reasoningBy("a", 1)) {
		t.Errorf("uploads %v, want one with the refused reasoning in it", uploads)
	}
	if failure == nil || failure.ProviderCode != "invalid_encrypted_content" {
		t.Errorf("error %+v, want the upstream's refusal", failure)
	}
}

func generateOnce(u *reasoningUpstream, account, body string) error {
	settingsJSON, _ := json.Marshal(map[string]any{"base_url": u.URL})
	return generate(context.Background(), sdk.Call{Account: protocol.Account{ID: account, Settings: settingsJSON, Credential: subscription(account, "")},
		Request: responsesReq("gpt-6.1-sol", body, nil)}, nil)
}

func ownerAt(u *reasoningUpstream, account string) reasoningOwner {
	return ownerOf(account, settings{BaseURL: u.URL}, accountWith(account))
}

func accountWith(token string) account {
	a, _ := accountOf(subscription(token, ""))
	return a
}

func TestOwnReasoningIsDroppedOnlyWhenRefusedAgain(t *testing.T) {
	u := newReasoningUpstream(t, 3, foreignReasoningRefusal)
	body := `{"model":"gpt-6.1-sol","input":[{"role":"user","content":"hi"},
		{"type":"reasoning","id":"rs_1","summary":[],"encrypted_content":"gAAAAAown"},
		{"type":"reasoning","id":"rs_2","summary":[],"encrypted_content":"gAAAAAother"}]}`
	own := ownerAt(u, "acct").key("gAAAAAown")
	other := ownerAt(u, "acct").key("gAAAAAother")
	seenReasoning.remember(reasoningMade, own)
	sdktest.WantError(t, generateOnce(u, "acct", body), llm.CodeInvalidRequest, false)
	var sent [][]string
	for _, r := range u.requests() {
		sent = append(sent, reasoningIn(r))
	}
	want := [][]string{{"gAAAAAown", "gAAAAAother"}, {"gAAAAAown"}, {}}
	if !slices.EqualFunc(sent, want, slices.Equal[[]string]) {
		t.Errorf("uploaded reasoning %v, want %v", sent, want)
	}
	if got := seenReasoning.origin(own); got != reasoningMade {
		t.Errorf("own reasoning has origin %d after a call that never succeeded", got)
	}
	if got := seenReasoning.origin(other); got != reasoningUnknown {
		t.Errorf("other reasoning has origin %d after a call that never succeeded", got)
	}
}

func TestReasoningOwners(t *testing.T) {
	base := ownerOf("codex", settings{}, account{subscription: true, accountID: "one", token: "t1"})
	if base != ownerOf("codex", settings{}, account{subscription: true, accountID: "one", token: "t2"}) {
		t.Error("a renewed sign-in token changed the owner")
	}
	for name, other := range map[string]reasoningOwner{
		"account":          ownerOf("codex2", settings{}, account{subscription: true, accountID: "one"}),
		"ChatGPT account":  ownerOf("codex", settings{}, account{subscription: true, accountID: "two"}),
		"upstream address": ownerOf("codex", settings{BaseURL: "https://example.com"}, account{subscription: true, accountID: "one"}),
	} {
		if base == other {
			t.Errorf("another %s has the same owner", name)
		}
	}
	if ownerOf("codex", settings{}, account{token: "k1"}) == ownerOf("codex", settings{}, account{token: "k2"}) {
		t.Error("another API key has the same owner")
	}
}

func TestReasoningMemoryIsBounded(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		o := reasoningOwner("o")
		m := newReasoningMemory(2)
		m.remember(reasoningRefused, o.key("1"), o.key("2"))
		m.origin(o.key("1"))
		m.remember(reasoningMade, o.key("3"))
		if got := []reasoningOrigin{m.origin(o.key("1")), m.origin(o.key("2")), m.origin(o.key("3"))}; !slices.Equal(got, []reasoningOrigin{reasoningRefused, reasoningUnknown, reasoningMade}) {
			t.Errorf("origins %v, want the least recently used one forgotten", got)
		}
		time.Sleep(rememberedReasoningFor - time.Second)
		m.origin(o.key("1"))
		time.Sleep(time.Second)
		if got := []reasoningOrigin{m.origin(o.key("1")), m.origin(o.key("3"))}; !slices.Equal(got, []reasoningOrigin{reasoningRefused, reasoningUnknown}) {
			t.Errorf("origins %v, want the unused one expired", got)
		}
		if len(m.entries) != 1 || m.recent.Len() != 1 {
			t.Errorf("%d entries and %d uses left, want 1", len(m.entries), m.recent.Len())
		}
	})
}
