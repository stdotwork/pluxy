package geminigenerate

import (
	"encoding/json"
	"fmt"
	"testing"

	"github.com/stdotwork/pluxy/sdk/llm"
)

func TestErrorDetailsOnlyFromGoogle(t *testing.T) {
	const details = `[{"@type":"type.googleapis.com/google.rpc.ErrorInfo","reason":"X"}]`
	for _, c := range []struct{ name, raw, want string }{
		{"Google error", `{"error":{"code":400,"message":"m","status":"INVALID_ARGUMENT","details":` + details + `}}`, details},
		{"Messages error", `{"type":"error","error":{"type":"api_error","message":"m","details":{"error_code":"x"}}}`, ""},
		{"OpenAI-style error with a list", `{"error":{"code":"c","message":"m","details":[{"a":1}]}}`, ""},
	} {
		_, body := ErrorResponse(&llm.Error{Code: llm.CodeInvalidRequest, Status: 400, Message: "m", Raw: json.RawMessage(c.raw)})
		var got struct {
			Error struct {
				Details json.RawMessage `json:"details"`
			} `json:"error"`
		}
		if err := json.Unmarshal(body, &got); err != nil {
			t.Fatal(err)
		}
		if string(got.Error.Details) != c.want {
			t.Errorf("%s: body = %s, want details %q", c.name, body, c.want)
		}
	}
}

func TestOverflowStatusName(t *testing.T) {
	for raw, want := range map[string]string{
		`{"error":{"code":400,"message":"m","status":"FAILED_PRECONDITION"}}`:     "FAILED_PRECONDITION",
		`{"type":"error","error":{"type":"invalid_request_error","message":"m"}}`: "INVALID_ARGUMENT",
	} {
		_, body := ErrorResponse(&llm.Error{Code: llm.CodeInvalidRequest, Status: 400, ProviderCode: "context_length_exceeded", Message: "m", Raw: json.RawMessage(raw)})
		var got struct {
			Error struct{ Status string } `json:"error"`
		}
		if err := json.Unmarshal(body, &got); err != nil {
			t.Fatal(err)
		}
		if got.Error.Status != want {
			t.Errorf("%s: body = %s, want status %s", raw, body, want)
		}
	}
}

func TestAKnownWaitIsGooglesRetryInfo(t *testing.T) {
	const info = `[{"@type":"type.googleapis.com/google.rpc.RetryInfo","retryDelay":"%s"}]`
	google := `{"error":{"code":429,"message":"m","status":"RESOURCE_EXHAUSTED","details":[{"@type":"x"}]}}`
	for _, c := range []struct {
		name, want string
		err        *llm.Error
	}{
		{"a short wait", fmt.Sprintf(info, "3s"), &llm.Error{Code: llm.CodeRateLimit, Status: 429, Message: "m", RetryAfterMS: 2500}},
		{"Google's own details", `[{"@type":"x"}]`, &llm.Error{Code: llm.CodeRateLimit, Status: 429, Message: "m", RetryAfterMS: 2500, Raw: json.RawMessage(google)}},
		{"no known wait", "", &llm.Error{Code: llm.CodeRateLimit, Status: 429, Message: "m"}},
	} {
		_, body := ErrorResponse(c.err)
		var got struct {
			Error struct {
				Details json.RawMessage `json:"details"`
			} `json:"error"`
		}
		if err := json.Unmarshal(body, &got); err != nil {
			t.Fatal(err)
		}
		if string(got.Error.Details) != c.want {
			t.Errorf("%s: body = %s, want details %q", c.name, body, c.want)
		}
	}
}
