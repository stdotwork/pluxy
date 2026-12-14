package corpus

import (
	"encoding/json"
	"strings"
	"testing"
)

func sentCase(t *testing.T, provider, client string, then ...string) *Case {
	t.Helper()
	c := &Case{Provider: provider, Client: ClientRequest{Path: "/v1/responses", Body: json.RawMessage(client)}}
	for _, b := range then {
		c.Then = append(c.Then, ClientRequest{Path: "/v1/responses", Body: json.RawMessage(b)})
	}
	return c
}

func sentExceptions(provider string, paths ...string) []Exception {
	var out []Exception
	for _, p := range paths {
		out = append(out, Exception{Path: p, Kind: KindIntended, Reason: "the client's field is left alone", Sent: true, Provider: provider})
	}
	return out
}

func TestSentPinAcceptsOnlyTheClientsValue(t *testing.T) {
	c := sentCase(t, "codex", `{"model":"m","input":"hi","temperature":0.2}`)
	old := judgeObs(t, `{"upstream":[{"body":{"model":"m","input":[{"role":"user"}],"store":false,"include":["a"]}}]}`)
	ex := sentExceptions("codex", "upstream[*].body.input", "upstream[*].body.temperature", "upstream[*].body.store", "upstream[*].body.include")
	good := `{"upstream":[{"body":{"model":"m","input":"hi","temperature":0.2}}]}`
	if v := JudgeIn(c.ScopeOf(), old, judgeObs(t, good), nil, ex); !v.OK() {
		t.Fatalf("the client's own values were refused: %+v", v)
	}
	for name, got := range map[string]string{
		"a changed value":          `{"upstream":[{"body":{"model":"m","input":"hi","temperature":0.9}}]}`,
		"a value the client lacks": `{"upstream":[{"body":{"model":"m","input":"hi","temperature":0.2,"include":["b"]}}]}`,
		"a value the client lacks under another recorded value": `{"upstream":[{"body":{"model":"m","input":"hi","temperature":0.2,"store":true}}]}`,
		"a rewritten input": `{"upstream":[{"body":{"model":"m","input":[{"role":"user","content":"hi"}],"temperature":0.2}}]}`,
		"a corrupted value": `{"upstream":[{"body":{"model":"m","input":{"corpus-probe":true},"temperature":0.2}}]}`,
	} {
		if v := JudgeIn(c.ScopeOf(), old, judgeObs(t, got), nil, ex); v.OK() {
			t.Errorf("%s passed", name)
		}
	}
}

func TestSentPinDoesNotCoverOtherFields(t *testing.T) {
	c := sentCase(t, "codex", `{"model":"m","input":"hi"}`)
	old := judgeObs(t, `{"upstream":[{"body":{"model":"m","input":"hi","tools":[1]}}]}`)
	ex := sentExceptions("codex", "upstream[*].body.input")
	if v := JudgeIn(c.ScopeOf(), old, judgeObs(t, `{"upstream":[{"body":{"model":"m","input":"hi"}}]}`), nil, ex); v.OK() || len(v.Uncovered) != 1 {
		t.Errorf("a difference at a field the exception does not list passed: %+v", v)
	}
}

func TestSentPinAppliesOnlyToItsProvider(t *testing.T) {
	old := judgeObs(t, `{"upstream":[{"body":{"model":"m","store":false}}]}`)
	got := judgeObs(t, `{"upstream":[{"body":{"model":"m"}}]}`)
	ex := sentExceptions("codex", "upstream[*].body.store")
	if v := JudgeIn(sentCase(t, "codex", `{"model":"m"}`).ScopeOf(), old, got, nil, ex); !v.OK() {
		t.Errorf("the provider's own case was refused: %+v", v)
	}
	if v := JudgeIn(sentCase(t, "openai-compatible", `{"model":"m"}`).ScopeOf(), old, got, nil, ex); v.OK() {
		t.Error("another provider's case passed on the provider's exception")
	}
	if v := Judge(old, got, nil, ex); v.OK() {
		t.Error("a judgement with no scope passed on the provider's exception")
	}
}

func TestSentPinReadsTheClientRequestAtTheSamePosition(t *testing.T) {
	c := sentCase(t, "codex", `{"model":"m","temperature":0.1}`, `{"model":"m","temperature":0.2}`)
	old := judgeObs(t, `{"upstream":[{"body":{"model":"m"}},{"body":{"model":"m"}}]}`)
	ex := sentExceptions("codex", "upstream[*].body.temperature")
	if v := JudgeIn(c.ScopeOf(), old, judgeObs(t, `{"upstream":[{"body":{"model":"m","temperature":0.1}},{"body":{"model":"m","temperature":0.2}}]}`), nil, ex); !v.OK() {
		t.Fatalf("each turn's own value was refused: %+v", v)
	}
	if v := JudgeIn(c.ScopeOf(), old, judgeObs(t, `{"upstream":[{"body":{"model":"m","temperature":0.2}},{"body":{"model":"m","temperature":0.2}}]}`), nil, ex); v.OK() {
		t.Error("the second turn's value passed for the first turn")
	}
	retried := sentCase(t, "codex", `{"model":"m","temperature":0.1}`)
	if v := JudgeIn(retried.ScopeOf(), old, judgeObs(t, `{"upstream":[{"body":{"model":"m","temperature":0.1}},{"body":{"model":"m","temperature":0.1}}]}`), nil, ex); !v.OK() {
		t.Errorf("a retried request carrying the client's value was refused: %+v", v)
	}
}

func TestSentPinReadsTheClientsWebSocketFrames(t *testing.T) {
	c := &Case{Provider: "codex-ws", Client: ClientRequest{Path: "/v1/responses", WebSocket: []ClientStep{
		{Send: json.RawMessage(`{"type":"response.create","tools":[{"type":"function"}]}`)},
		{Read: "response.completed"},
	}}}
	old := judgeObs(t, `{"upstream":[{"websocket":{"messages":[{"type":"response.create","tools":[{"type":"function"},{"type":"image_generation"}]}]}}]}`)
	ex := sentExceptions("codex-ws", "upstream[*].websocket.messages[*].tools[*]")
	if v := JudgeIn(c.ScopeOf(), old, judgeObs(t, `{"upstream":[{"websocket":{"messages":[{"type":"response.create","tools":[{"type":"function"}]}]}}]}`), nil, ex); !v.OK() {
		t.Fatalf("the client's tools were refused: %+v", v)
	}
	if v := JudgeIn(c.ScopeOf(), old, judgeObs(t, `{"upstream":[{"websocket":{"messages":[{"type":"response.create","tools":[{"type":"function"},{"type":"web_search"}]}]}}]}`), nil, ex); v.OK() {
		t.Error("a tool the client did not send passed")
	}
}

func TestSentIsExclusiveWithWantAndAbsent(t *testing.T) {
	for _, e := range []Exception{
		{Path: "a", Kind: KindIntended, Reason: "r", Sent: true, Absent: true},
		{Path: "a", Kind: KindIntended, Reason: "r", Sent: true, Want: json.RawMessage(`1`)},
	} {
		if err := e.validate(); err == nil || !strings.Contains(err.Error(), "one of") {
			t.Errorf("%+v: %v, want a refusal", e, err)
		}
	}
}
