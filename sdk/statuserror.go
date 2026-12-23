package sdk

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/stdotwork/pluxy/sdk/limitkind"
	"github.com/stdotwork/pluxy/sdk/llm"
)

// StatusBody is what StatusError read from an upstream's error reply.
type StatusBody struct {
	// Message is the error's message, as the upstream wrote it: not cut or redacted.
	Message string
	// Type, Code and Status are the error's "type", "code" and "status" members, when each is text
	// (Code also when it is a number, as its digits).
	Type, Code, Status string
	// Raw is the reply body.
	Raw []byte
	// Header holds the reply's headers.
	Header http.Header
}

// StatusOptions tunes StatusError for one upstream.
type StatusOptions struct {
	// Model is the model the request asked for. A 404 whose message names it is retryable, and a
	// 429 is scoped to the model; without it a 429 is scoped to the credential.
	Model string
	// Format is the llm format whose documented rate-limit headers go in Error.Headers, as
	// llm.ExtractRateLimitHeaders reads them; empty carries none.
	Format string
	// Now is the time Retry-After dates are measured from; the zero value means time.Now().
	Now time.Time
	// Secrets are the credentials to remove from the error's message, as UpstreamText does.
	Secrets []string
	// Message replaces the message found in the body, for an upstream whose errors are not the JSON
	// shapes StatusError reads.
	Message string
	// Refine, when set, is called with the error StatusError built and the body it read, after the
	// status was classified and before a context overflow is marked. It adds what only this
	// upstream knows, such as a quota code or a reset time.
	Refine func(e *llm.Error, body StatusBody)
}

var accountClosedPhrases = []string{
	"organization has been disabled",
	"account has been disabled",
	"account has been deactivated",
	"this account is deactivated",
	"your account has been suspended",
	"credential has been disabled",
	"user has been disabled",
	"account_deactivated",
}

var modelRefusedPhrases = []string{
	"access to this model",
	"access to the model",
	"access to model ",
	"access to the requested model",
	"not allowed to sample from this model",
	"not allowed to use this model",
}

// RefusesModel reports whether a 403's message says the account may not use the requested model,
// as against the account itself being refused. Such a refusal is scoped to the model: the account
// keeps serving its other models.
func RefusesModel(message string) bool {
	m := strings.ToLower(message)
	for _, p := range modelRefusedPhrases {
		if strings.Contains(m, p) {
			return true
		}
	}
	return false
}

// NamesModel reports whether message names model by its whole name: "gpt-5" is named by
// "models/gpt-5:generate" and "openai/gpt-5", not by "gpt-5-codex", "gpt-5.1" or "file-gpt-5".
func NamesModel(message, model string) bool {
	if model == "" {
		return false
	}
	for end := 0; ; {
		i := strings.Index(message[end:], model)
		if i < 0 {
			return false
		}
		start := end + i
		end = start + len(model)
		before, _ := utf8.DecodeLastRuneInString(strings.TrimRight(message[:start], "-."))
		after, _ := utf8.DecodeRuneInString(strings.TrimLeft(message[end:], "-."))
		if !inName(before) && !inName(after) {
			return true
		}
	}
}

func inName(r rune) bool { return r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r) }

// StatusError builds the error for a non-2xx reply of an upstream, from its status, headers and
// body (already read, at most 1 MiB is meant). Each provider extension calls it instead of
// classifying statuses itself.
//
// The body's error may be an object, the first element of an array of them, or a string, in
// "error", in "response.error" or at the top of the body. Message is its message, cut and
// redacted as UpstreamText does, or "upstream returned <status>" when it has none. ProviderCode is
// the first non-empty of the error's "status", "code" and "type". Raw is the body when it is JSON.
//
// The status gives the code, scope and Retryable:
//   - 3xx: upstream, endpoint, status 502 (a redirect is never followed);
//   - an account closed, by one list of messages on a 400, 401 or 403, or by the code
//     "account_deactivated" on any status: account_closed, credential, retryable;
//   - 401: auth, credential, retryable; a 403 whose message RefusesModel: permission, model,
//     retryable; other 403 and 402: permission, credential, retryable;
//   - 404: not_found, model; retryable when the code is "model_not_found" or the message names
//     Options.Model, as NamesModel says;
//   - 429: rate_limit, model (credential without Options.Model), retryable, and quota for the code
//     "insufficient_quota" or when limitkind.Of says the error's text names a used-up quota;
//     RetryAfterMS from RateLimitRetryAfter: Retry-After, and for rate_limit the documented
//     reset headers when it is absent; without either, the retryDelay of a google.rpc.RetryInfo
//     in the error's "details";
//   - 503 and 529: unavailable, endpoint, retryable (an overloaded upstream did not run the
//     request), RetryAfterMS from Retry-After;
//   - other 5xx: upstream, endpoint;
//   - anything else: invalid_request, request.
//
// A reply that says the prompt does not fit the model's context (status 400, 413 or 500) is marked
// last with llm.MarkContextOverflow, so it fails the request without a retry on another account.
func StatusError(status int, header http.Header, raw []byte, opts StatusOptions) *llm.Error {
	now := opts.Now
	if now.IsZero() {
		now = time.Now()
	}
	body := parseStatusBody(raw)
	body.Raw, body.Header = raw, header
	if opts.Message != "" {
		body.Message = opts.Message
	}
	text := strings.TrimSpace(fmt.Sprintf("%d %s", status, http.StatusText(status)))
	e := &llm.Error{
		Status:       status,
		Message:      body.Message,
		ProviderCode: firstNonEmpty(body.Status, body.Code, body.Type),
		Headers:      llm.ExtractRateLimitHeaders(opts.Format, header),
	}
	if e.Message == "" {
		e.Message = "upstream returned " + text
	}
	if json.Valid(raw) {
		e.Raw = raw
	}
	switch {
	case status >= 300 && status < 400:
		e.Code, e.Scope, e.Status = llm.CodeUpstream, llm.ScopeEndpoint, http.StatusBadGateway
		e.Message = fmt.Sprintf("upstream redirected (%s) to another host; not followed", text)
	case accountClosed(status, body):
		e.Code, e.Scope, e.Retryable = llm.CodeAccountClosed, llm.ScopeCredential, true
	case status == http.StatusUnauthorized:
		e.Code, e.Scope, e.Retryable = llm.CodeAuth, llm.ScopeCredential, true
	case status == http.StatusForbidden && RefusesModel(e.Message):
		e.Code, e.Scope, e.Retryable = llm.CodePermission, llm.ScopeModel, true
	case status == http.StatusForbidden || status == http.StatusPaymentRequired:
		e.Code, e.Scope, e.Retryable = llm.CodePermission, llm.ScopeCredential, true
	case status == http.StatusNotFound:
		e.Code, e.Scope = llm.CodeNotFound, llm.ScopeModel
		e.Retryable = e.ProviderCode == "model_not_found" || NamesModel(e.Message, opts.Model)
	case status == http.StatusTooManyRequests:
		e.Code, e.Scope, e.Retryable = llm.CodeRateLimit, llm.ScopeModel, true
		if opts.Model == "" {
			e.Scope = llm.ScopeCredential
		}
		if body.Status == "insufficient_quota" || body.Code == "insufficient_quota" || body.Type == "insufficient_quota" {
			e.Code = llm.CodeQuota
		} else if k := limitkind.Of(body.Code, body.Type, body.Status, body.Message, string(raw)); k != "" {
			e.Code = k
		}
		e.RetryAfterMS = RateLimitRetryAfter(e.Code, header, now)
		if e.RetryAfterMS == 0 {
			e.RetryAfterMS = retryInfoDelay(raw)
		}
	case status == http.StatusServiceUnavailable || status == 529:
		e.Code, e.Scope, e.Retryable = llm.CodeUnavailable, llm.ScopeEndpoint, true
		e.RetryAfterMS = RetryAfter(header.Get("Retry-After"), now)
	case status >= 500:
		e.Code, e.Scope = llm.CodeUpstream, llm.ScopeEndpoint
	default:
		e.Code, e.Scope = llm.CodeInvalidRequest, llm.ScopeRequest
	}
	if opts.Refine != nil {
		opts.Refine(e, body)
	}
	markContextOverflow(e)
	e.Message = UpstreamText(e.Message, opts.Secrets...)
	return e
}

func accountClosed(status int, b StatusBody) bool {
	for _, v := range []string{b.Type, b.Code, b.Status} {
		if strings.EqualFold(strings.TrimSpace(v), "account_deactivated") {
			return true
		}
	}
	if status != http.StatusBadRequest && status != http.StatusUnauthorized && status != http.StatusForbidden {
		return false
	}
	m := strings.ToLower(b.Message)
	for _, p := range accountClosedPhrases {
		if strings.Contains(m, p) {
			return true
		}
	}
	return false
}

func markContextOverflow(e *llm.Error) {
	switch e.Status {
	case http.StatusBadRequest, http.StatusRequestEntityTooLarge, http.StatusInternalServerError:
	default:
		return
	}
	c := *e
	c.Status = http.StatusBadRequest
	_ = llm.MarkContextOverflow(&c)
	if c.ProviderCode == llm.ProviderContextLengthExceeded && c.Code == llm.CodeInvalidRequest && c.Scope == llm.ScopeRequest && !c.Retryable {
		*e = c
	}
}

type statusFields struct {
	Message json.RawMessage `json:"message"`
	Type    json.RawMessage `json:"type"`
	Code    json.RawMessage `json:"code"`
	Status  json.RawMessage `json:"status"`
}

func (f statusFields) body() StatusBody {
	return StatusBody{Message: jsonString(f.Message), Type: jsonString(f.Type), Code: jsonText(f.Code), Status: jsonString(f.Status)}
}

func jsonString(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) != nil {
		return ""
	}
	return s
}

func jsonText(raw json.RawMessage) string {
	var n json.Number
	if json.Unmarshal(raw, &n) == nil {
		return n.String()
	}
	return jsonString(raw)
}

// ReadStatusBody reads the error in an upstream's error reply the way StatusError does: an object,
// the first element of an array of them, or a string, in "error", in "response.error" or at the
// top of the body. Raw is the body; Header is left empty.
func ReadStatusBody(raw []byte) StatusBody {
	b := parseStatusBody(raw)
	b.Raw = raw
	return b
}

const retryInfoType = "type.googleapis.com/google.rpc.RetryInfo"

func retryInfoDelay(raw []byte) int64 {
	var body struct {
		Error struct {
			Details []struct {
				Type       string `json:"@type"`
				RetryDelay string `json:"retryDelay"`
			} `json:"details"`
		} `json:"error"`
	}
	if json.Unmarshal(firstElement(raw), &body) != nil {
		return 0
	}
	for _, d := range body.Error.Details {
		if d.Type != retryInfoType {
			continue
		}
		if dur, err := time.ParseDuration(strings.TrimSpace(d.RetryDelay)); err == nil && dur > 0 {
			return min(dur, MaxRetryAfter).Milliseconds()
		}
	}
	return 0
}

func firstElement(raw []byte) []byte {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || raw[0] != '[' {
		return raw
	}
	var list []json.RawMessage
	if json.Unmarshal(raw, &list) != nil || len(list) == 0 {
		return nil
	}
	return list[0]
}

func parseStatusBody(raw []byte) StatusBody {
	raw = firstElement(raw)
	if raw == nil {
		return StatusBody{}
	}
	var top struct {
		statusFields
		Error    json.RawMessage `json:"error"`
		Response struct {
			Error json.RawMessage `json:"error"`
		} `json:"response"`
	}
	if json.Unmarshal(raw, &top) != nil {
		return StatusBody{}
	}
	out := top.statusFields.body()
	for _, errMember := range []json.RawMessage{top.Error, top.Response.Error} {
		var f statusFields
		if json.Unmarshal(errMember, &f) == nil {
			nested := f.body()
			if nested.Message != "" || nested.Type != "" || nested.Code != "" || nested.Status != "" {
				return nested.fillFrom(out)
			}
			continue
		}
		var msg string
		if json.Unmarshal(errMember, &msg) == nil && msg != "" {
			return StatusBody{Message: msg}.fillFrom(out)
		}
	}
	return out
}

func (b StatusBody) fillFrom(top StatusBody) StatusBody {
	b.Message = firstNonEmpty(b.Message, top.Message)
	b.Type = firstNonEmpty(b.Type, top.Type)
	b.Code = firstNonEmpty(b.Code, top.Code)
	b.Status = firstNonEmpty(b.Status, top.Status)
	return b
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}
