package llm

import (
	"errors"
	"strings"
)

// ProviderContextLengthExceeded is the provider code of an error that says the prompt does not
// fit the model's context window. It is OpenAI's code, and the one the Codex CLI compacts on, with
// status 400 or in a stream.
const ProviderContextLengthExceeded = "context_length_exceeded"

// ProviderConnectionLost is the provider code of an error that says the connection to the provider
// was lost before it answered a request it may have run. Core does not send the request again, and
// tells the client not to.
const ProviderConnectionLost = "connection_lost"

// ConnectionLostWhy begins the message of a ProviderConnectionLost error. The cause follows it.
const ConnectionLostWhy = "the connection to the provider was lost before it answered; the provider may have run the request, so pluxy did not try again, and trying again may be paid for twice: "

var contextOverflowMessages = []string{
	"exceed context limit",
	"this model's maximum context length is",
	"requested token count exceeds the model's maximum context length",
	"model's maximum context limit",
	"is longer than the model's context length",
	"input tokens exceed the configured limit",
	"`inputs` tokens + `max_new_tokens` must be",
	"exceeds the available context size",
	"exceeds the maximum number of tokens allowed",
	"prompt is too long",
	"input context is too long",
	"maximum prompt length is",
}

func isContextOverflow(message string) bool {
	m := strings.ToLower(message)
	if strings.Contains(m, "string_above_max_length") || (strings.Contains(m, "invalid 'user'") && strings.Contains(m, "string too long")) {
		return false
	}
	for _, s := range contextOverflowMessages {
		if strings.Contains(m, s) {
			return true
		}
	}
	return strings.Contains(m, "current length is") && strings.Contains(m, "while limit is") ||
		strings.Contains(m, "maximum input length is") && strings.Contains(m, "tokens") ||
		strings.Contains(m, "input too long:") && strings.Contains(m, "input tokens, limit is")
}

// MarkContextOverflow gives err, when it is an upstream's refusal of a prompt too long for the
// model, the code ProviderContextLengthExceeded, status 400 and ScopeRequest: it fails this request
// only, and is not tried on another account. Any other error comes back unchanged.
func MarkContextOverflow(err error) error {
	var e *Error
	if !errors.As(err, &e) || (e.Status != 0 && e.Status != 400) ||
		(e.Code != CodeInvalidRequest && e.Code != CodeUpstream) {
		return err
	}
	if e.ProviderCode != ProviderContextLengthExceeded {
		if e.Status == 0 && !invalidRequestCode(e.ProviderCode) {
			return err
		}
		if !isContextOverflow(e.Message) {
			return err
		}
	}
	e.Code, e.Scope, e.Status, e.Retryable = CodeInvalidRequest, ScopeRequest, 400, false
	e.ProviderCode = ProviderContextLengthExceeded
	return err
}

func invalidRequestCode(code string) bool {
	switch strings.ToLower(code) {
	case "", "invalid_request_error", "invalid_request", "invalid_argument":
		return true
	}
	return false
}
