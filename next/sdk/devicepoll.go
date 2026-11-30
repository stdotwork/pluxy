package sdk

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/stdotwork/pluxy/next/bounded"
	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
)

const (
	// DefaultPollInterval is how often PollDevice polls when the provider names no interval
	// (RFC 8628 section 3.2).
	DefaultPollInterval = 5 * time.Second
	// SlowDownStep is how much PollDevice adds to its interval after slow_down (RFC 8628
	// section 3.5).
	SlowDownStep = 5 * time.Second
	// DefaultDeviceWait is the longest PollDevice polls when DevicePoll.MaxWait is not set.
	DefaultDeviceWait = 15 * time.Minute
)

const maxPollReply = 1 << 20

var terminalGrantErrors = []string{"invalid_grant", "invalid_client", "unauthorized_client", "refresh_token_reused",
	"refresh_token_expired", "refresh_token_invalidated", "token_revoked"}

// DevicePoll describes the polling half of an OAuth device login (RFC 8628): the provider has
// given the user a code, and the extension asks the token endpoint, again and again, whether the
// user approved it.
type DevicePoll struct {
	// Request builds one poll request. It is called for every poll, and the request it returns is
	// sent with ctx, whatever context it was built with.
	Request func(ctx context.Context) (*http.Request, error)
	// Grant turns the body of the approving reply into the grant. The error it returns is
	// cleaned like any other. It may make further requests with ctx.
	Grant func(ctx context.Context, body []byte) (*protocol.Grant, error)
	// Client sends the polls. The default is a NewClient that follows no redirect.
	Client *http.Client
	// Interval is the provider's polling interval, already bounded; zero or less means
	// DefaultPollInterval. PollDevice never waits longer than MaxPollInterval.
	Interval time.Duration
	// MinInterval is a floor for the interval, for a provider that needs a slower pace than it
	// names.
	MinInterval time.Duration
	// ExpiresIn is how long the provider says the code lives; zero means it did not say.
	ExpiresIn time.Duration
	// MaxWait is the longest the login polls, DefaultDeviceWait when zero. A code that lives
	// less ends it sooner.
	MaxWait time.Duration
	// PollNow makes the first poll immediate instead of one interval after the prompt.
	PollNow bool
	// PendingStatuses are statuses that mean "not approved yet", for a provider that does not use
	// authorization_pending.
	PendingStatuses []int
	// Secrets are removed from every error: the device code, and anything else the login sends.
	Secrets []string
	// Service names the provider's login in error messages, as in "<Service> answered 400".
	// The default is "the provider's login".
	Service string
	// Failure builds the error for a reply that ends the poll. The default is StatusError's, with
	// the OAuth error code and description in the message, and code auth for a grant the provider
	// refused for good (invalid_grant and the like).
	Failure func(status int, header http.Header, body []byte) *llm.Error
	// Wait waits d or until ctx ends, and reports whether d passed. The default is a timer; a test
	// replaces it.
	Wait func(ctx context.Context, d time.Duration) bool
}

// PollDevice polls until the user approves the code, and returns Grant's result. Between polls it
// waits the interval, which slow_down raises by SlowDownStep up to MaxPollInterval.
//
// What a reply means, in order:
//   - the error code authorization_pending: poll again; slow_down: poll again, slower;
//   - the error code access_denied, or expired_token: end with code auth ("the sign-in was denied",
//     "the code expired before it was approved; start the login again");
//   - an error code that refuses the grant for good (invalid_grant, invalid_client,
//     unauthorized_client, refresh_token_reused, refresh_token_expired, refresh_token_invalidated,
//     token_revoked), whatever the status: end with Failure's error;
//   - status 429 or 5xx, whatever else its body says: poll again, after the interval or its
//     Retry-After if longer (at most MaxPollInterval);
//   - one of PendingStatuses: poll again;
//   - 2xx without an error code: call Grant;
//   - any other reply, an OAuth error object included: end with Failure's error.
//
// A request that failed before anything was sent is polled again; one that failed after it was
// sent ends the login, with code unavailable and not retryable. The login also ends when the
// code's lifetime (ExpiresIn, at most MaxWait) is over, as an expired code, and when ctx ends, with
// ctx's error. Every error has Secrets removed in all the forms core removes a credential in; the
// error Grant returns also has the approving reply's tokens removed (its top-level access_token,
// refresh_token and id_token strings), and the SDK removes those tokens from any later error of the
// handler. An *llm.Error is bounded as LoginText bounds it. Any other error is returned as it is
// when neither its text nor that of an error it wraps holds one of them; otherwise it is replaced by
// one with its text cleaned the same way, which matches it for errors.Is and wraps nothing. None of Failure's errors is retryable, because the provider answered.
func PollDevice(ctx context.Context, p DevicePoll) (*protocol.Grant, error) {
	parent := ctx
	Redact(ctx, p.Secrets...)
	cleaner := newLoginCleaner(p.Secrets...)
	service := p.Service
	if service == "" {
		service = "the provider's login"
	}
	client := p.Client
	if client == nil {
		client = keyClient()
	}
	wait := p.Wait
	if wait == nil {
		wait = sleepContext
	}
	interval := p.Interval
	if interval <= 0 {
		interval = DefaultPollInterval
	}
	interval = min(max(interval, p.MinInterval), MaxPollInterval)
	limit := p.MaxWait
	if limit <= 0 {
		limit = DefaultDeviceWait
	}
	if p.ExpiresIn > 0 && p.ExpiresIn < limit {
		limit = p.ExpiresIn
	}
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	ended := func() error {
		if parent.Err() != nil {
			return parent.Err()
		}
		return cleaner.clean(loginRefused(codeExpired), false)
	}
	fail := func(e *llm.Error) error { return cleaner.clean(e, false) }
	failure := p.Failure
	if failure == nil {
		failure = func(status int, header http.Header, body []byte) *llm.Error {
			return oauthFailure(service, p.Secrets, status, header, body)
		}
	}
	delay := interval
	if p.PollNow {
		delay = 0
	}
	for {
		if delay > 0 && !wait(ctx, delay) {
			return nil, ended()
		}
		delay = interval
		req, err := p.Request(ctx)
		if err != nil {
			return nil, fail(&llm.Error{Code: llm.CodeInvalidRequest, Message: "bad login endpoint: " + err.Error(), Scope: llm.ScopeCredential})
		}
		req, sent := TrackSend(req.WithContext(ctx))
		resp, err := client.Do(req)
		var body []byte
		if err == nil {
			body, err = bounded.ReadAll(resp.Body, maxPollReply)
			resp.Body.Close()
		}
		if errors.Is(err, bounded.ErrTooLarge) {
			return nil, fail(&llm.Error{Code: llm.CodeUnavailable, Message: service + "'s reply is " + err.Error(), Scope: llm.ScopeEndpoint})
		}
		if err != nil {
			if ctx.Err() != nil {
				return nil, ended()
			}
			if !sent() {
				continue
			}
			return nil, fail(&llm.Error{Code: llm.CodeUnavailable, Message: "could not reach " + service + ": " + err.Error(), Scope: llm.ScopeEndpoint})
		}
		code, _ := oauthErrorCode(body)
		switch {
		case code == "authorization_pending":
		case code == "slow_down":
			interval = min(interval+SlowDownStep, MaxPollInterval)
			delay = interval
		case code == "access_denied":
			return nil, fail(loginRefused("the sign-in was denied"))
		case code == "expired_token":
			return nil, fail(loginRefused(codeExpired))
		case slices.Contains(terminalGrantErrors, code):
			return nil, fail(failure(resp.StatusCode, resp.Header, body))
		case resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500:
			after := time.Duration(RetryAfter(resp.Header.Get("Retry-After"), time.Now())) * time.Millisecond
			delay = min(max(interval, after), MaxPollInterval)
		case slices.Contains(p.PendingStatuses, resp.StatusCode):
		case resp.StatusCode >= 200 && resp.StatusCode <= 299 && code == "":
			tokens := tokensIn(body)
			Redact(ctx, tokens...)
			g, err := p.Grant(ctx, body)
			if err != nil {
				var e *llm.Error
				retryable := errors.As(err, &e) && e.Retryable
				return nil, cleaner.with(tokens...).cleanError(err, retryable)
			}
			return g, nil
		default:
			return nil, fail(failure(resp.StatusCode, resp.Header, body))
		}
	}
}

const codeExpired = "the code expired before it was approved; start the login again"

func sleepContext(ctx context.Context, d time.Duration) bool {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

func oauthErrorCode(body []byte) (code, description string) {
	var b struct {
		Error       json.RawMessage `json:"error"`
		Description string          `json:"error_description"`
	}
	if json.Unmarshal(body, &b) != nil {
		return "", ""
	}
	var s string
	if json.Unmarshal(b.Error, &s) == nil {
		return s, b.Description
	}
	var o struct {
		Code string `json:"code"`
		Type string `json:"type"`
	}
	if json.Unmarshal(b.Error, &o) == nil {
		return firstNonEmpty(o.Code, o.Type), b.Description
	}
	return "", b.Description
}

func oauthFailure(service string, secrets []string, status int, header http.Header, body []byte) *llm.Error {
	return StatusError(status, header, body, StatusOptions{Secrets: secrets, Refine: func(e *llm.Error, b StatusBody) {
		code, description := oauthErrorCode(b.Raw)
		code = LoginCode(code)
		msg := fmt.Sprintf("%s answered %d", service, status)
		if code != "" {
			msg += " (" + code + ")"
		}
		if d := LoginText(description); d != "" {
			msg += ": " + d
		}
		e.Message, e.ProviderCode = msg, code
		terminal := slices.Contains(terminalGrantErrors, code)
		for _, t := range terminalGrantErrors {
			terminal = terminal || strings.Contains(description, t)
		}
		if terminal {
			e.Code, e.Scope = llm.CodeAuth, llm.ScopeCredential
		}
		if e.Code == llm.CodeAuth {
			e.Message += "; log in again"
		}
	}})
}
