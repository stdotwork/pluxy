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
	"github.com/stdotwork/pluxy/next/format/anthropicmessages"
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
	bodies  []string
	refuse  string
	signFor map[string]string
	parts   string
	account protocol.Account
}

func newSignatureUpstream(t *testing.T) *signatureUpstream {
	t.Helper()
	signatures = newSignatureCache()
	signatureOwners = newSignatureOwners()
	t.Cleanup(func() { signatures, signatureOwners = newSignatureCache(), newSignatureOwners() })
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
		u.bodies = append(u.bodies, string(req.Body))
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

const claudeSignature = "CiQBagtestClaudeThinkingSignatureAAA"

func (u *signatureUpstream) lastBody() string {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.bodies[len(u.bodies)-1]
}

func (u *signatureUpstream) on(account string) protocol.Account {
	a := u.account
	a.ID = account
	return a
}

func turnOn(t *testing.T, account protocol.Account, req llm.Request) []llm.Event {
	t.Helper()
	var c collect
	if err := generateTo(context.Background(), sdk.Call{Account: account, Request: req}, &c); err != nil {
		t.Fatal(err)
	}
	return c.events
}

func anthropicTurn(t *testing.T, body string) llm.Request {
	t.Helper()
	req, err := anthropicmessages.ParseRequest([]byte(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Caller = "client-key-1"
	return req
}

func geminiTurn(model, body string) llm.Request {
	return llm.Request{Model: model, Caller: "client-key-1", Native: &llm.Native{Format: llm.FormatGeminiGenerate, Body: json.RawMessage(body)}}
}

const claudeTools = `"tools":[{"name":"get_weather","input_schema":{"type":"object","properties":{"city":{"type":"string"}}}}]`

func claudeSecondTurn(signature string) string {
	return `{"model":"claude-opus-5-5-high","max_tokens":4096,` + claudeTools + `,"messages":[` +
		`{"role":"user","content":"Weather in Paris?"},` +
		`{"role":"assistant","content":[{"type":"thinking","thinking":"","signature":"` + signature + `"},{"type":"tool_use","id":"toolu_1","name":"get_weather","input":{"city":"Paris"}}]},` +
		`{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_1","content":"sunny"}]}]}`
}

func TestAnotherAccountsClaudeSignatureIsScrubbedOnFailover(t *testing.T) {
	u := newSignatureUpstream(t)
	u.parts = `{"text":"Checking the weather.","thought":true,"thoughtSignature":"` + claudeSignature + `"},{"functionCall":{"name":"get_weather","args":{"city":"Paris"}}}`
	first := `{"model":"claude-opus-5-5-high","max_tokens":4096,` + claudeTools + `,"messages":[{"role":"user","content":"Weather in Paris?"}]}`
	turnOn(t, u.on("account-a"), anthropicTurn(t, first))

	turnOn(t, u.on("account-b"), anthropicTurn(t, claudeSecondTurn(claudeSignature)))
	if got := u.lastSent(); got != geminigenerate.SkipSignature {
		t.Errorf("account B was sent thoughtSignature %q on the tool call, want %q", got, geminigenerate.SkipSignature)
	}
	if strings.Contains(u.lastBody(), claudeSignature) {
		t.Errorf("account B's request still carries account A's signature: %s", u.lastBody())
	}

	turnOn(t, u.on("account-a"), anthropicTurn(t, claudeSecondTurn(claudeSignature)))
	if got := u.lastSent(); got != claudeSignature {
		t.Errorf("account A was sent %q, want its own signature %q kept", got, claudeSignature)
	}
}

func TestASignatureFromAnotherModelFamilyIsScrubbed(t *testing.T) {
	u := newSignatureUpstream(t)
	const geminiSignature = "CiQBagtestGeminiSignatureForWeatherA"
	u.parts = `{"functionCall":{"name":"get_weather","args":{"city":"Paris"}},"thoughtSignature":"` + geminiSignature + `"}`
	first := `{"contents":[{"role":"user","parts":[{"text":"Weather in Paris?"}]}]}`
	turnOn(t, u.account, geminiTurn("gemini-3.8-flash-high", first))
	second := `{"contents":[{"role":"user","parts":[{"text":"Weather in Paris?"}]},` +
		`{"role":"model","parts":[{"functionCall":{"name":"get_weather","args":{"city":"Paris"}},"thoughtSignature":"` + geminiSignature + `"}]},` +
		`{"role":"user","parts":[{"functionResponse":{"name":"get_weather","response":{"result":"sunny"}}}]}]}`
	turnOn(t, u.account, geminiTurn("gemini-3.8-flash-low", second))
	if got := u.lastSent(); got != geminiSignature {
		t.Errorf("a sibling Gemini model was sent %q, want the signature kept", got)
	}
	turnOn(t, u.account, geminiTurn("claude-sonnet-5-5-high", second))
	if got := u.lastSent(); got != geminigenerate.SkipSignature {
		t.Errorf("a Claude model was sent %q, want the Gemini signature scrubbed to %q", got, geminigenerate.SkipSignature)
	}
}

func TestEmptyAndUnreadableSignaturesAreScrubbed(t *testing.T) {
	signatureOwners = newSignatureOwners()
	t.Cleanup(func() { signatureOwners = newSignatureOwners() })
	inner := map[string]json.RawMessage{"contents": json.RawMessage(`[` +
		`{"role":"user","parts":[{"text":"hi","thoughtSignature":""}]},` +
		`{"role":"model","parts":[{"text":"Let me think.","thought":true,"thoughtSignature":""},{"text":"Sure.","thoughtSignature":"CiQBunrecordedGoogleShapedAA"}]},` +
		`{"role":"model","parts":[{"text":"Foreign reasoning.","thought":true,"thoughtSignature":"openai#gAAAAB-not-google"}]},` +
		`{"role":"model","parts":[{"functionCall":{"name":"f","args":{}},"thoughtSignature":"openai#gAAAAB-not-google"},{"text":"","thoughtSignature":""}]},` +
		`{"role":"model","parts":[{"text":"","thoughtSignature":null}]}]`)}
	scope := signatureScope{caller: "c", account: "a", model: "gemini-4-argon-high"}
	losses := scrubSignatures(inner, scope.foreign, foreignSignatureDetail)
	want := `[{"parts":[{"text":"hi","thoughtSignature":""}],"role":"user"},` +
		`{"parts":[{"text":"Let me think.","thought":true},{"text":"Sure.","thoughtSignature":"CiQBunrecordedGoogleShapedAA"}],"role":"model"},` +
		`{"parts":[{"functionCall":{"name":"f","args":{}},"thoughtSignature":"skip_thought_signature_validator"}],"role":"model"}]`
	if got := string(inner["contents"]); got != want {
		t.Errorf("contents after scrubbing:\n got %s\nwant %s", got, want)
	}
	var paths []string
	for _, l := range losses {
		paths = append(paths, l.Path)
	}
	if got := strings.Join(paths, " "); got != "contents[2].parts[0] contents[3].parts[0].thoughtSignature" {
		t.Errorf("loss paths %q, want the dropped foreign thought part and the call's signature; empty signatures carried nothing", got)
	}
	for _, l := range losses {
		if l.Kind != llm.LossDropped {
			t.Errorf("loss %+v, want kind dropped", l)
		}
	}
}

func TestARefusedClientSignatureIsScrubbedAndTheTurnRetried(t *testing.T) {
	u := newSignatureUpstream(t)
	const carried = "CiQBsignatureFromBeforeARestartA"
	u.refuse = carried
	second := `{"contents":[{"role":"user","parts":[{"text":"Weather in Paris?"}]},` +
		`{"role":"model","parts":[{"functionCall":{"name":"get_weather","args":{"city":"Paris"}},"thoughtSignature":"` + carried + `"}]},` +
		`{"role":"user","parts":[{"functionResponse":{"name":"get_weather","response":{"result":"sunny"}}}]}]}`
	events := turnOn(t, u.account, geminiTurn("gemini-3.8-flash-high", second))
	u.mu.Lock()
	sent := append([]string(nil), u.sent...)
	u.mu.Unlock()
	if len(sent) != 2 || sent[0] != carried || sent[1] != geminigenerate.SkipSignature {
		t.Fatalf("signatures sent %q, want the unknown one tried, refused, then %q", sent, geminigenerate.SkipSignature)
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
}

func TestAFailoverUnderDropRejectIsRefusedForTheAccount(t *testing.T) {
	u := newSignatureUpstream(t)
	u.parts = `{"text":"Checking the weather.","thought":true,"thoughtSignature":"` + claudeSignature + `"},{"functionCall":{"name":"get_weather","args":{"city":"Paris"}}}`
	first := `{"model":"claude-opus-5-5-high","max_tokens":4096,` + claudeTools + `,"messages":[{"role":"user","content":"Weather in Paris?"}]}`
	turnOn(t, u.on("account-a"), anthropicTurn(t, first))
	sends := len(u.sent)

	req := anthropicTurn(t, claudeSecondTurn(claudeSignature))
	req.DropPolicy = llm.DropReject
	err := generateTo(context.Background(), sdk.Call{Account: u.on("account-b"), Request: req}, &collect{})
	e := asLLMError(err)
	if e == nil || e.Code != llm.CodeUnsupported || e.Scope != llm.ScopeCredential || !e.Retryable {
		t.Fatalf("error %v, want a retryable unsupported error scoped to account B", err)
	}
	if len(u.sent) != sends {
		t.Errorf("account B was sent the turn under drop_policy reject")
	}
}

func TestTheAccountsOwnSignatureIsKeptWhateverItsShape(t *testing.T) {
	u := newSignatureUpstream(t)
	const anthropicShaped = "EqQBCkYIBxgCKkDagtestClaudeThinkingSignature"
	u.parts = `{"functionCall":{"name":"get_weather","args":{"city":"Paris"}},"thoughtSignature":"` + anthropicShaped + `"}`
	first := `{"contents":[{"role":"user","parts":[{"text":"Weather in Paris?"}]}]}`
	turnOn(t, u.account, geminiTurn("claude-opus-5-5-high", first))
	second := `{"contents":[{"role":"user","parts":[{"text":"Weather in Paris?"}]},` +
		`{"role":"model","parts":[{"functionCall":{"name":"get_weather","args":{"city":"Paris"}},"thoughtSignature":"` + anthropicShaped + `"}]},` +
		`{"role":"user","parts":[{"functionResponse":{"name":"get_weather","response":{"result":"sunny"}}}]}]}`
	turnOn(t, u.account, geminiTurn("claude-opus-5-5-high", second))
	if got := u.lastSent(); got != anthropicShaped {
		t.Errorf("the account's own signature was sent as %q, want it kept", got)
	}
	turnOn(t, u.on("another"), geminiTurn("claude-opus-5-5-high", second))
	if got := u.lastSent(); got != geminigenerate.SkipSignature {
		t.Errorf("another account was sent %q, want %q", got, geminigenerate.SkipSignature)
	}
}

func TestARefusedSignatureUnderDropRejectIsRefusedForTheAccount(t *testing.T) {
	u := newSignatureUpstream(t)
	const carried = "CiQBsignatureFromBeforeARestartA"
	u.refuse = carried
	second := `{"contents":[{"role":"user","parts":[{"text":"Weather in Paris?"}]},` +
		`{"role":"model","parts":[{"functionCall":{"name":"get_weather","args":{"city":"Paris"}},"thoughtSignature":"` + carried + `"}]},` +
		`{"role":"user","parts":[{"functionResponse":{"name":"get_weather","response":{"result":"sunny"}}}]}]}`
	req := geminiTurn("gemini-3.8-flash-high", second)
	req.DropPolicy = llm.DropReject
	err := generateTo(context.Background(), sdk.Call{Account: u.account, Request: req}, &collect{})
	e := asLLMError(err)
	if e == nil || e.Code != llm.CodeUnsupported || e.Scope != llm.ScopeCredential || !e.Retryable {
		t.Fatalf("error %v, want a retryable unsupported error scoped to the account", err)
	}
	if len(u.sent) != 1 {
		t.Errorf("sent %d times, want only the refused try under drop_policy reject", len(u.sent))
	}
}
