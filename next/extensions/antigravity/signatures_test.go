package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/stdotwork/pluxy/next/extensions/antigravity/agtest"
	"github.com/stdotwork/pluxy/next/format/geminigenerate"
	"github.com/stdotwork/pluxy/next/format/openaichat"
	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
	"github.com/stdotwork/pluxy/next/sdk"
)

const toolSignature = "CiQBagtest-signature-for-get_weather"

type signatureUpstream struct {
	*agtest.Server
	mu      sync.Mutex
	sent    []string
	refuse  string
	signFor map[string]string
	parts   string
	account protocol.Account
}

func newSignatureUpstream(t *testing.T) *signatureUpstream {
	t.Helper()
	signatures = newSignatureCache()
	t.Cleanup(func() { signatures = newSignatureCache() })
	u := &signatureUpstream{Server: agtest.New(t)}
	u.Generate = func(w http.ResponseWriter, r *http.Request, req agtest.Request) {
		var env struct {
			Request struct {
				Contents []struct {
					Parts []map[string]json.RawMessage `json:"parts"`
				} `json:"contents"`
			} `json:"request"`
		}
		_ = json.Unmarshal(req.Body, &env)
		var sig string
		answered := false
		for _, turn := range env.Request.Contents {
			for _, p := range turn.Parts {
				if _, ok := p["functionCall"]; ok {
					_ = json.Unmarshal(p["thoughtSignature"], &sig)
				}
				if _, ok := p["functionResponse"]; ok {
					answered = true
				}
			}
		}
		u.mu.Lock()
		u.sent = append(u.sent, sig)
		refuse := u.refuse
		signature := toolSignature
		for text, s := range u.signFor {
			if strings.Contains(string(req.Body), text) {
				signature = s
			}
		}
		parts := `{"functionCall":{"name":"get_weather","args":{"city":"Paris"}},"thoughtSignature":"` + signature + `"}`
		if u.parts != "" {
			parts = u.parts
		}
		u.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		switch {
		case refuse != "" && sig == refuse:
			w.WriteHeader(http.StatusBadRequest)
			io.WriteString(w, `{"error":{"code":400,"message":"Corrupted thought signature.","status":"INVALID_ARGUMENT"}}`)
		case answered:
			agtest.JSONText(w, "It is sunny.")
		default:
			io.WriteString(w, `{"response":{"candidates":[{"content":{"role":"model","parts":[`+parts+`]},"finishReason":"STOP","index":0}],"usageMetadata":`+agtest.Usage+`,"modelVersion":"agtest","responseId":"agtest"},"traceId":"agtest-trace"}`)
		}
	}
	access, refresh := u.Grant()
	u.account = protocol.Account{ID: "sig", Settings: u.Settings(), Credential: signedIn(access, refresh)}
	return u
}

func (u *signatureUpstream) lastSent() string {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.sent[len(u.sent)-1]
}

const weatherTool = `"tools":[{"type":"function","function":{"name":"get_weather","parameters":{"type":"object","properties":{"city":{"type":"string"}}}}}]`

func chatTurn(t *testing.T, u *signatureUpstream, caller, body string) []llm.Event {
	t.Helper()
	req, err := openaichat.ParseRequest([]byte(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Caller = caller
	var c collect
	if err := generateTo(context.Background(), sdk.Call{Account: u.account, Request: req}, &c); err != nil {
		t.Fatal(err)
	}
	return c.events
}

func firstCallID(t *testing.T, events []llm.Event) string {
	t.Helper()
	for _, ev := range events {
		if ev.Type == llm.EventItemStart && ev.Item != nil && ev.Item.Kind == llm.ItemToolCall {
			return ev.Item.CallID
		}
	}
	t.Fatal("the first turn made no tool call")
	return ""
}

func secondTurn(callID string) string {
	return secondTurnIn("Paris", callID)
}

func secondTurnIn(city, callID string) string {
	return `{"model":"gemini-3.8-flash-high",` + weatherTool + `,"messages":[` +
		`{"role":"user","content":"Weather in ` + city + `?"},` +
		`{"role":"assistant","content":null,"tool_calls":[{"id":"` + callID + `","type":"function","function":{"name":"get_weather","arguments":"{\"city\":\"Paris\"}"}}]},` +
		`{"role":"tool","tool_call_id":"` + callID + `","content":"sunny"}]}`
}

const firstTurn = `{"model":"gemini-3.8-flash-high",` + weatherTool + `,"messages":[{"role":"user","content":"Weather in Paris?"}]}`

func TestChatClientsSecondTurnCarriesTheCachedSignature(t *testing.T) {
	u := newSignatureUpstream(t)
	callID := firstCallID(t, chatTurn(t, u, "client-key-1", firstTurn))
	chatTurn(t, u, "client-key-1", secondTurn(callID))
	if got := u.lastSent(); got != toolSignature {
		t.Errorf("second turn sent thoughtSignature %q, want the cached %q", got, toolSignature)
	}
}

func TestCachedSignaturesStayWithTheirCaller(t *testing.T) {
	u := newSignatureUpstream(t)
	callID := firstCallID(t, chatTurn(t, u, "client-key-1", firstTurn))
	chatTurn(t, u, "client-key-2", secondTurn(callID))
	if got := u.lastSent(); got != geminigenerate.SkipSignature {
		t.Errorf("another client's turn sent %q, want %q", got, geminigenerate.SkipSignature)
	}
	callID = firstCallID(t, chatTurn(t, u, "", firstTurn))
	chatTurn(t, u, "", secondTurn(callID))
	if got := u.lastSent(); got != geminigenerate.SkipSignature {
		t.Errorf("a turn with no caller sent %q, want %q: nothing is cached without a caller", got, geminigenerate.SkipSignature)
	}
	callID = firstCallID(t, chatTurn(t, u, "client-key-3", firstTurn))
	turn := strings.Replace(secondTurn(callID), "gemini-3.8-flash-high", "claude-opus-5-5-high", 1)
	chatTurn(t, u, "client-key-3", turn)
	if got := u.lastSent(); got == toolSignature {
		t.Errorf("a Claude turn replayed a Gemini signature")
	}
}

func TestARefusedCachedSignatureIsDroppedAndTheTurnRetried(t *testing.T) {
	u := newSignatureUpstream(t)
	callID := firstCallID(t, chatTurn(t, u, "client-key-1", firstTurn))
	u.mu.Lock()
	u.refuse = toolSignature
	u.mu.Unlock()
	events := chatTurn(t, u, "client-key-1", secondTurn(callID))
	u.mu.Lock()
	sent := append([]string(nil), u.sent...)
	u.mu.Unlock()
	if len(sent) != 3 || sent[1] != toolSignature || sent[2] != geminigenerate.SkipSignature {
		t.Fatalf("signatures sent %q, want the cached one refused, then %q", sent, geminigenerate.SkipSignature)
	}
	var text string
	for _, ev := range events {
		if ev.Type == llm.EventTextDelta {
			text += ev.Delta
		}
	}
	if text != "It is sunny." {
		t.Errorf("reply text %q, want the retried turn's answer", text)
	}
	for key := range signatures.entries {
		if strings.HasSuffix(key, "\x00"+callID) {
			t.Errorf("the refused signature is still cached under %q", key)
		}
	}
}

func TestConversationsSharingACallIDKeepTheirOwnSignatures(t *testing.T) {
	u := newSignatureUpstream(t)
	u.signFor = map[string]string{"Berlin": "CiQBagtest-signature-for-berlin"}
	parisCall := firstCallID(t, chatTurn(t, u, "client-key-1", firstTurn))
	berlinFirst := `{"model":"gemini-3.8-flash-high",` + weatherTool + `,"messages":[{"role":"user","content":"Weather in Berlin?"}]}`
	berlinCall := firstCallID(t, chatTurn(t, u, "client-key-1", berlinFirst))
	if parisCall != berlinCall {
		t.Fatalf("call IDs %q and %q differ; the test needs them shared", parisCall, berlinCall)
	}
	chatTurn(t, u, "client-key-1", secondTurnIn("Paris", parisCall))
	if got := u.lastSent(); got != toolSignature {
		t.Errorf("the Paris conversation sent %q, want its own %q", got, toolSignature)
	}
	chatTurn(t, u, "client-key-1", secondTurnIn("Berlin", berlinCall))
	if got := u.lastSent(); got != "CiQBagtest-signature-for-berlin" {
		t.Errorf("the Berlin conversation sent %q, want its own signature", got)
	}
}

func TestASignatureOnAnEarlierPartIsNotGivenToAnUnsignedCall(t *testing.T) {
	u := newSignatureUpstream(t)
	u.parts = `{"inlineData":{"mimeType":"image/png","data":"iVBORw0KGgo="},"thoughtSignature":"CiQBagtest-image-signature"},{"functionCall":{"name":"get_weather","args":{"city":"Paris"}}}`
	callID := firstCallID(t, chatTurn(t, u, "client-key-1", firstTurn))
	chatTurn(t, u, "client-key-1", secondTurn(callID))
	if got := u.lastSent(); got != geminigenerate.SkipSignature {
		t.Errorf("second turn sent %q, want %q rather than the image's signature", got, geminigenerate.SkipSignature)
	}
}
