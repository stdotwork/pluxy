package sdk

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stdotwork/pluxy/next/format/openairesponses"
	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
)

const continuation = `{"model":"m","previous_response_id":"resp_stored","input":"more"}`

func storedRun(t *testing.T, ext Extension, account, nativeFormat, body string, fail error) (bool, *llm.Error) {
	t.Helper()
	called := false
	ext.ID, ext.Version = "test/sdk", "0.0.0"
	handler := func(_ context.Context, _ Call, out *Stream) error {
		called = true
		if fail != nil {
			return fail
		}
		if err := out.Start(llm.ResponseInfo{ID: "r"}); err != nil {
			return err
		}
		return out.Finish(llm.Finish{Reason: llm.FinishStop}, nil)
	}
	op, nativeOnly := protocol.OpGenerate, true
	if nativeFormat == llm.FormatOpenAIResponses || nativeFormat == llm.FormatOpenAIChat {
		ext.Generate = handler
	} else {
		ext.Endpoint, op, nativeOnly = handler, protocol.OpEndpoint, false
	}
	socket, stdin, _ := startServe(t, ext)
	defer stdin.Close()
	conn := dial(t, socket)
	defer conn.Close()
	call := protocol.Call{Type: protocol.TypeCall, ID: "c-1", Op: op, NativeOnly: nativeOnly,
		Account: &protocol.Account{ID: account},
		Request: &llm.Request{Model: "m", Native: &llm.Native{Format: nativeFormat, Body: json.RawMessage(body)}}}
	if err := protocol.WriteFrame(conn, call); err != nil {
		t.Fatal(err)
	}
	for {
		var r protocol.Reply
		if err := protocol.ReadFrame(conn, &r); err != nil {
			t.Fatal(err)
		}
		if r.Event.Terminal() {
			return called, r.Event.Error
		}
	}
}

func keptOnlyBy(id string) func(protocol.Account) bool {
	return func(a protocol.Account) bool { return a.ID == id }
}

func TestAContinuationReachesOnlyAnAccountThatKeepsStoredResponses(t *testing.T) {
	for _, f := range []string{llm.FormatOpenAIResponses, llm.FormatOpenAIResponsesCompact, llm.FormatOpenAIResponsesInputTokens} {
		called, err := storedRun(t, Extension{}, "a", f, continuation, nil)
		if called || err == nil || err.Code != llm.CodeUnsupported || err.Scope != llm.ScopeCredential || !err.Retryable || err.Status != 0 ||
			err.ProviderCode != openairesponses.CodePreviousResponseNotFound {
			t.Errorf("%s with no StoredResponses: handler called %v, error %+v; want a status-less retryable credential refusal before the handler", f, called, err)
		}
		called, err = storedRun(t, Extension{StoredResponses: keptOnlyBy("a")}, "b", f, continuation, nil)
		if called || err == nil || err.Code != llm.CodeUnsupported {
			t.Errorf("%s on an account that keeps none: handler called %v, error %+v; want the refusal", f, called, err)
		}
		if called, err = storedRun(t, Extension{StoredResponses: keptOnlyBy("a")}, "a", f, continuation, nil); !called || err != nil {
			t.Errorf("%s on an account that keeps them: handler called %v, error %+v; want the handler to serve it", f, called, err)
		}
	}
	for name, c := range map[string]struct{ format, body string }{
		"no previous response": {llm.FormatOpenAIResponses, `{"model":"m","input":"hi"}`},
		"a blank one":          {llm.FormatOpenAIResponses, `{"model":"m","previous_response_id":"  ","input":"hi"}`},
		"a Chat request":       {llm.FormatOpenAIChat, `{"model":"m","previous_response_id":"resp_stored","messages":[{"role":"user","content":"hi"}]}`},
	} {
		if called, err := storedRun(t, Extension{}, "a", c.format, c.body, nil); !called || err != nil {
			t.Errorf("%s: handler called %v, error %+v; want it served", name, called, err)
		}
	}
}

func TestAnUpstreamThatLacksThePreviousResponseLetsRoutingTryTheNextAccount(t *testing.T) {
	notFound := `{"error":{"message":"Previous response with id 'resp_stored' not found.","type":"invalid_request_error","param":"previous_response_id","code":"previous_response_not_found"}}`
	otherParam := `{"error":{"message":"previous_response_id and max_output_tokens of 1 cannot be used together","type":"invalid_request_error","param":"max_output_tokens","code":"invalid_value"}}`
	keeps := Extension{StoredResponses: keptOnlyBy("a")}
	for name, c := range map[string]struct {
		err     *llm.Error
		retries bool
	}{
		"param and code":           {&llm.Error{Code: llm.CodeInvalidRequest, Status: http.StatusBadRequest, Raw: json.RawMessage(notFound)}, true},
		"provider code on a 404":   {&llm.Error{Code: llm.CodeNotFound, Status: http.StatusNotFound, ProviderCode: openairesponses.CodePreviousResponseNotFound}, true},
		"another param":            {&llm.Error{Code: llm.CodeInvalidRequest, Status: http.StatusBadRequest, Raw: json.RawMessage(otherParam)}, false},
		"a server error naming it": {&llm.Error{Code: llm.CodeUnavailable, Status: http.StatusBadGateway, Raw: json.RawMessage(notFound)}, false},
	} {
		called, err := storedRun(t, keeps, "a", llm.FormatOpenAIResponses, continuation, c.err)
		if !called || err == nil {
			t.Fatalf("%s: handler called %v, error %+v", name, called, err)
		}
		retries := err.Code == llm.CodeUnsupported && err.Scope == llm.ScopeCredential && err.Retryable
		if retries != c.retries || err.Status != c.err.Status {
			t.Errorf("%s: error %+v; want retryable on another account %v with the upstream's status", name, err, c.retries)
		}
	}
}
