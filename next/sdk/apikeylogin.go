package sdk

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/stdotwork/pluxy/next/bounded"
	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
)

// KeyTimeoutDefault is how long APIKeyLogin waits for the provider to answer its probe.
const KeyTimeoutDefault = 30 * time.Second

const maxKeyReply = 1 << 20

// KeyProbe builds the request that shows whether the provider accepts key, such as a read of its
// model list. APIKeyLogin sends it once, with the key as the only credential.
type KeyProbe func(ctx context.Context, key string) (*http.Request, error)

// KeyReply is the provider's answer to the probe.
type KeyReply struct {
	Status int
	Header http.Header
	// Body is at most 1 MiB of the reply.
	Body []byte
}

// KeyClassify decides what the provider's answer means: nil accepts the key, and an error refuses
// it. APIKeyLogin cleans an *llm.Error it returns and makes it not retryable, because the
// provider did answer. KeyAccepted is what a nil KeyClassify does.
type KeyClassify func(r KeyReply) error

// KeyAccepted accepts a 2xx answer, and turns any other into StatusError's error for the reply.
func KeyAccepted(r KeyReply) error {
	if r.Status >= 200 && r.Status <= 299 {
		return nil
	}
	return StatusError(r.Status, r.Header, r.Body, StatusOptions{})
}

// KeyOption changes what APIKeyLogin does.
type KeyOption func(*keyConfig)

type keyConfig struct {
	input   string
	client  *http.Client
	timeout time.Duration
	service string
	refusal string
	screen  func(key string) (*protocol.Grant, error)
	grant   func(*protocol.Grant)
}

// KeyInput names the login input that holds the key. The default is "api_key".
func KeyInput(name string) KeyOption { return func(c *keyConfig) { c.input = name } }

// KeyClient sends the probe with client, which must come from NewClient. The default follows no
// redirect.
func KeyClient(client *http.Client) KeyOption { return func(c *keyConfig) { c.client = client } }

// KeyTimeout sets how long the probe may take, 30 seconds by default.
func KeyTimeout(d time.Duration) KeyOption { return func(c *keyConfig) { c.timeout = d } }

// KeyService names the provider in the error for a probe that failed to reach it:
// "could not reach <name>: ...". The default is "the provider".
func KeyService(name string) KeyOption { return func(c *keyConfig) { c.service = name } }

// RefusalMessage turns an error with code auth, permission or account_closed into an auth refusal
// (scope credential, not retryable) with this message, so the provider's own words about the
// refused key are not shown.
func RefusalMessage(msg string) KeyOption { return func(c *keyConfig) { c.refusal = msg } }

// KeyScreen runs on the trimmed key before the probe. An error ends the login with it, and a
// grant ends it with that grant, without a probe; nil and nil carry on.
func KeyScreen(screen func(key string) (*protocol.Grant, error)) KeyOption {
	return func(c *keyConfig) { c.screen = screen }
}

// KeyGrant changes the grant of an accepted key: its settings, label or identity.
func KeyGrant(change func(*protocol.Grant)) KeyOption { return func(c *keyConfig) { c.grant = change } }

var keyClient = sync.OnceValue(func() *http.Client { return NewClient(NoRedirects()) })

// APIKeyLogin signs in with an API key: it takes the key from call.Input, trims it, refuses an
// empty key and one with a control character, probes the provider with it, and returns a grant
// with an API key credential when the probe is accepted. With a nil probe the key is accepted
// without one.
//
// The probe is sent with ctx and within KeyTimeout (30 seconds by default), whatever context the
// request was built with, and through TrackSend. An error that shows it did not reach the provider
// is retryable; an error after the request was sent, and every error built from the provider's
// answer, is not. Every error, one that KeyScreen or KeyClassify returns included, has the key
// removed in all the forms core removes a credential in. An *llm.Error also has its message and
// provider code bounded as LoginText and LoginCode bound them. Any other error is returned as it is
// when neither its text nor that of an error it wraps holds the key; otherwise it is replaced by
// one with its text cleaned the same way, which matches it for errors.Is and wraps nothing. The key is registered with Redact, so the SDK removes it from any later error of the
// handler too.
func APIKeyLogin(ctx context.Context, call LoginCall, probe KeyProbe, classify KeyClassify, opts ...KeyOption) (*protocol.Grant, error) {
	cfg := keyConfig{input: "api_key", timeout: KeyTimeoutDefault, service: "the provider"}
	for _, opt := range opts {
		opt(&cfg)
	}
	if cfg.client == nil {
		cfg.client = keyClient()
	}
	if classify == nil {
		classify = KeyAccepted
	}
	key := strings.TrimSpace(call.Input[cfg.input])
	if key == "" {
		return nil, &llm.Error{Code: llm.CodeInvalidRequest, Message: "enter an API key", Scope: llm.ScopeRequest}
	}
	if strings.ContainsFunc(key, func(r rune) bool { return r < 0x20 || r == 0x7f }) {
		return nil, &llm.Error{Code: llm.CodeInvalidRequest, Message: "the API key has a line break or another control character in it; paste the key alone", Scope: llm.ScopeRequest}
	}
	Redact(ctx, key)
	cleaner := newLoginCleaner(key)
	fail := func(err error, retryable bool) error {
		var e *llm.Error
		if errors.As(err, &e) {
			e = cleaner.clean(e, retryable)
			if cfg.refusal != "" && (e.Code == llm.CodeAuth || e.Code == llm.CodePermission || e.Code == llm.CodeAccountClosed) {
				e = cleaner.clean(loginRefused(cfg.refusal), false)
			}
			return e
		}
		return cleaner.cleanError(err, retryable)
	}
	if cfg.screen != nil {
		g, err := cfg.screen(key)
		if err != nil {
			return nil, fail(err, false)
		}
		if g != nil {
			return g, nil
		}
	}
	grant := &protocol.Grant{Credential: &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: key}}
	if probe == nil {
		if cfg.grant != nil {
			cfg.grant(grant)
		}
		return grant, nil
	}
	parent := ctx
	ctx, cancel := context.WithTimeout(ctx, cfg.timeout)
	defer cancel()
	req, err := probe(ctx, key)
	if err != nil {
		if !errors.As(err, new(*llm.Error)) {
			err = &llm.Error{Code: llm.CodeInvalidRequest, Message: err.Error(), Scope: llm.ScopeCredential}
		}
		return nil, fail(err, false)
	}
	req, sent := TrackSend(req.WithContext(ctx))
	resp, err := cfg.client.Do(req)
	if err != nil {
		if parent.Err() != nil {
			return nil, parent.Err()
		}
		return nil, fail(&llm.Error{Code: llm.CodeUnavailable, Message: "could not reach " + cfg.service + ": " + err.Error(), Scope: llm.ScopeEndpoint}, !sent())
	}
	defer resp.Body.Close()
	body, err := bounded.ReadAll(resp.Body, maxKeyReply)
	if err != nil {
		if parent.Err() != nil {
			return nil, parent.Err()
		}
		return nil, fail(&llm.Error{Code: llm.CodeUnavailable, Message: "reading " + cfg.service + "'s reply: " + err.Error(), Scope: llm.ScopeEndpoint}, false)
	}
	if err := classify(KeyReply{Status: resp.StatusCode, Header: resp.Header, Body: body}); err != nil {
		return nil, fail(err, false)
	}
	if cfg.grant != nil {
		cfg.grant(grant)
	}
	return grant, nil
}
