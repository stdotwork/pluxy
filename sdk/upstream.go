package sdk

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/stdotwork/pluxy/internal/httptransport"
	"github.com/stdotwork/pluxy/internal/upheader"
	"github.com/stdotwork/pluxy/sdk/llm"
	"github.com/stdotwork/pluxy/sdk/payload"
	"github.com/stdotwork/pluxy/sdk/protocol"
	"github.com/stdotwork/pluxy/sdk/wirecase"
)

// Upstream wraps an extension's upstream transport. Without a proxy it delegates to base,
// preserving its connection pool, HTTP versions and timeout settings, except for a tracked
// request (see below) and an HTTP/2 origin on which uploads are stuck: when 2 of them have each taken
// over 500 ms, longer on a high-latency link, new requests may go through one of up to 5 copies of
// base, so that they do not all share one connection. A copy that cannot connect is left for base,
// and copies close idle connections after 90 seconds, or base's IdleConnTimeout when that is
// shorter. A base with DisableKeepAlives or MaxConnsPerHost is not copied for this. Before first use, Upstream defaults unset HTTP/2 SendPingTimeout and
// PingTimeout to 20 and 10 seconds respectively. When base sets
// MaxIdleConns above 0 and leaves MaxIdleConnsPerHost at 0, Upstream sets MaxIdleConnsPerHost to
// MaxIdleConns. A base that sets MaxIdleConnsPerHost keeps its value, and a base with MaxIdleConns
// 0 keeps net/http's default per-host limit. The per-proxy and tracked copies below inherit the
// setting. When the machine slept since the last request, which Upstream can tell on Linux and
// macOS, new requests go through a fresh copy of base from then on, so none uses a connection from
// before the sleep; protocols registered on base for http and https do not reach that copy.
// A call whose account has a proxy (Info.ProxyURL) goes through a copy of base that sends
// every request through that proxy, one copy per proxy, kept for reuse. A call whose account has
// headers (Info.Headers) sends each of them on every request, in place of any value the extension
// set for the same name, and sends none for a header whose value is empty (protocol minor version
// 40). A call with payload rules (Info.Payload, protocol minor version 14) has
// them applied to each request whose body is JSON, after everything else changed it (see
// WithPayloadRoot); a session turn's upstream message is not such a request, so the extension
// passes it to ApplyPayload (protocol minor version 15). A call core asks to capture (protocol
// minor version 13) records each request and what came back, without its secrets, and the SDK
// reports them to core before the call's terminal event; a response body is recorded as it is
// read, its start and end only.
//
// A model request that took an idle connection which then failed before any reply byte is sent
// once more, on a connection of its own made as for a tracked request: the server or something on
// the way had usually dropped the idle connection. A reset or a closed connection counts only
// within 2 seconds, silence (an HTTP/2 ping that goes unanswered, a TCP timeout) within 45. Having
// seen no reply byte does not prove that the provider did not run the request, so it may run it,
// and bill it, twice. This covers a POST with GetBody in a generate, count or session turn call
// and in an endpoint call that compacts, counts input tokens or embeds. It never covers a request
// that joined others on a busy HTTP/2 connection, a tracked request, one that one of the call's
// timeouts ended, one that was cancelled, one whose body could not be read or did not match its
// ContentLength, or an HTTP/2 request whose stream the server reset or whose connection it closed
// after a GOAWAY that covers the request. GetBody must return a new reader of the whole body each
// time. Both sends share one entry in the call's capture and its timeouts, except that the header
// timeout starts anew once a request sent again for missing acknowledgements has its second
// connection. The second one has 5 seconds to connect and 10 more for the TLS handshake; when it
// gets no connection the request fails, naming both failures. Once the first send failed, no error
// and no timeout of the request is retryable, since the first send may have run. The one exception
// is a connection closed because the peer acknowledged nothing sent after a quiet spell (see
// NewClient): a request of which no byte was acknowledged since it took the connection is sent
// once more in the same way, whether or not the connection was idle. The peer may still have
// received and run it, when only its replies were lost, so its failure stays retryable only until
// the second send has a connection. This adds at most one send per attempt on an account.
//
// Use the handler's context on requests so the transport can
// access UpstreamInfo and core's cancellation: a request without it uses no proxy, no headers
// and no payload rules and is not recorded. A request tracked with TrackSend or TrackSendContext
// goes through a copy of base made for it alone, through the account's proxy if it has one, with
// keep-alives off: it dials its own connection, which no other request uses, and the copy closes
// what it opened once the request failed or its response body is closed. The copies use
// base.Clone, which does not carry protocols registered on base with RegisterProtocol: proxied
// and tracked requests go without them.
// base must be non-nil and must not be changed after use.
func Upstream(base *http.Transport) http.RoundTripper {
	upstreamUsed.Store(true)
	httptransport.WithHealthChecks(base)
	if base.MaxIdleConnsPerHost == 0 && base.MaxIdleConns > 0 {
		base.MaxIdleConnsPerHost = base.MaxIdleConns
	}
	return upstreamTransport{base: base, proxies: &proxyPool{direct: &spreadTransport{base: base}}, codingAnswers: &sync.Map{}}
}

var upstreamUsed atomic.Bool

const defaultIdleConnTimeout = 90 * time.Second

func refuseUpstream(call protocol.Call) *llm.Error {
	if upstreamUsed.Load() {
		return nil
	}
	a := call.Account
	if a == nil {
		a = &protocol.Account{}
	}
	what := ""
	switch {
	case a.ProxyURL != "":
		what = "the proxy of"
	case len(a.Headers) > 0:
		what = "the headers of"
	case call.Payload != nil:
		what = "the payload rules for"
	default:
		return nil
	}
	return &llm.Error{Code: llm.CodeUnsupported, Scope: llm.ScopeCredential, Retryable: true,
		Message: fmt.Sprintf("this extension sends no request through sdk.Upstream, so it cannot use %s the account; the call was not sent", what)}
}

type upstreamTransport struct {
	base          *http.Transport
	proxies       *proxyPool
	codingAnswers *sync.Map
}

func (t upstreamTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	info, inCall := UpstreamInfo(req.Context())
	var rt http.RoundTripper
	var err error
	if wantsNewConn(req.Context()) {
		rt, err = t.oneShot(info.ProxyURL)
	} else {
		rt, err = t.reusing(info, req.URL)
	}
	if err != nil {
		if req.Body != nil {
			req.Body.Close()
		}
		return nil, err
	}
	if inCall {
		rt = neverSentTransport{next: rt}
	}
	if sink := aliveFrom(req.Context()); sink != nil {
		rt = aliveTransport{next: rt, sink: sink}
	}
	if len(info.Headers) > 0 {
		req = withHeaders(req, info.Headers)
	}
	if info.Payload != nil {
		if req, err = withPayload(req); err != nil {
			return nil, err
		}
	}
	if hasTimeouts(info) {
		rt = unackedTransport{next: timeoutTransport{next: rt, info: info}, account: info.AccountID}
	}
	if coding := codingFor(req); coding != nil {
		rt = compressingTransport{next: rt, coding: coding, answers: t.codingAnswers}
	}
	if info.capture != nil {
		return info.capture.roundTrip(rt, req)
	}
	return rt.RoundTrip(req)
}

func withHeaders(req *http.Request, headers map[string]string) *http.Request {
	r := req.Clone(req.Context())
	if r.Header == nil {
		r.Header = http.Header{}
	}
	away := redirectedAway(req)
	for name, value := range headers {
		for k := range r.Header {
			if strings.EqualFold(k, name) {
				delete(r.Header, k)
			}
		}
		if value == "" || (away && upheader.Secret(name)) {
			continue
		}
		r.Header.Set(name, value)
	}
	return r
}

func redirectedAway(req *http.Request) bool {
	if req.Response == nil || req.URL == nil {
		return false
	}
	first := req.Response
	for first.Request != nil && first.Request.Response != nil {
		first = first.Request.Response
	}
	if first.Request == nil || first.Request.URL == nil {
		return true
	}
	return !sameOrigin(first.Request.URL, req.URL)
}

func withPayload(req *http.Request) (*http.Request, error) {
	if req.Body == nil || req.Body == http.NoBody || !jsonBody(req.Header) {
		return req, nil
	}
	body, err := io.ReadAll(req.Body)
	req.Body.Close()
	if err != nil {
		return nil, fmt.Errorf("reading the request body for payload rules: %w", err)
	}
	out := ApplyPayload(req.Context(), body)
	r := req.Clone(req.Context())
	r.Body = io.NopCloser(bytes.NewReader(out))
	r.GetBody = func() (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(out)), nil }
	r.ContentLength = int64(len(out))
	return r, nil
}

// ApplyPayload returns body with the payload rules of the call ctx belongs to (Info.Payload)
// applied, for an extension that sends a request upstream by a way that is not an HTTP request
// through Upstream: the message that carries a session turn on an upstream WebSocket. Call it
// once, on the final message, after everything else the extension does to it. Without rules, or
// when body is not a JSON object or array, it returns body as it is. Rule paths are relative to
// the body, or to the member WithPayloadRoot names. ctx must be the context of the turn or call.
func ApplyPayload(ctx context.Context, body []byte) []byte {
	info, _ := UpstreamInfo(ctx)
	if info.Payload == nil {
		return body
	}
	out, _ := payload.Apply(info.Payload, body, payload.Input{Root: payloadRoot(ctx), Selected: true})
	return out
}

func jsonBody(h http.Header) bool {
	if e := strings.TrimSpace(h.Get("Content-Encoding")); e != "" && !strings.EqualFold(e, "identity") {
		return false
	}
	return wirecase.IsJSON(h.Get("Content-Type"))
}

type payloadRootKey struct{}

// WithPayloadRoot returns ctx saying that requests made with it carry the model request inside
// the body's member root (for example "request" for a body {"project": ..., "request": {...}}):
// payload rule paths are then relative to it. Without it they are relative to the body itself.
func WithPayloadRoot(ctx context.Context, root string) context.Context {
	return context.WithValue(ctx, payloadRootKey{}, root)
}

func payloadRoot(ctx context.Context) string {
	root, _ := ctx.Value(payloadRootKey{}).(string)
	return root
}

func (t upstreamTransport) transport(proxy string, to *url.URL) (http.RoundTripper, error) {
	if proxy == "" && to != nil && to.Scheme != "http" && to.Scheme != "https" {
		return t.base, nil
	}
	return t.proxies.get(t.base, proxy)
}

func (t upstreamTransport) oneShot(proxy string) (http.RoundTripper, error) {
	c := t.base.Clone()
	if proxy != "" {
		u, err := parseProxy(proxy)
		if err != nil {
			return nil, err
		}
		c.Proxy = http.ProxyURL(u)
	}
	c.DisableKeepAlives = true
	keepHTTP2(c, t.base)
	conns := &dialedConns{}
	dial := c.DialContext
	if dial == nil {
		//lint:ignore SA1019 the transport is the caller's: it may set only the deprecated hook, and a copy must keep honouring it
		if d := c.Dial; d != nil {
			dial = func(_ context.Context, network, addr string) (net.Conn, error) { return d(network, addr) }
		} else {
			dial = (&net.Dialer{}).DialContext
		}
	}
	//lint:ignore SA1019 the transport is the caller's: it may set only the deprecated hook, and a copy must keep honouring it
	c.Dial, c.DialContext = nil, conns.wrap(dial)
	//lint:ignore SA1019 the transport is the caller's: it may set only the deprecated hook, and a copy must keep honouring it
	if d := c.DialTLS; d != nil && c.DialTLSContext == nil {
		c.DialTLSContext = func(_ context.Context, network, addr string) (net.Conn, error) { return d(network, addr) }
	}
	if c.DialTLSContext != nil {
		//lint:ignore SA1019 the transport is the caller's: it may set only the deprecated hook, and a copy must keep honouring it
		c.DialTLS, c.DialTLSContext = nil, conns.wrap(c.DialTLSContext)
	}
	return oneShotTransport{c, conns}, nil
}

type oneShotTransport struct {
	t     *http.Transport
	conns *dialedConns
}

func (o oneShotTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	resp, err := o.t.RoundTrip(req)
	if err != nil {
		o.done()
		return nil, err
	}
	resp.Body = &closingBody{ReadCloser: resp.Body, done: o.done}
	return resp, nil
}

func (o oneShotTransport) done() {
	o.t.CloseIdleConnections()
	o.conns.closeAll()
}

type closingBody struct {
	io.ReadCloser
	done func()
}

func (b *closingBody) Close() error {
	err := b.ReadCloser.Close()
	b.done()
	return err
}

type dialedConns struct {
	mu     sync.Mutex
	closed bool
	conns  []net.Conn
}

func (d *dialedConns) wrap(dial func(context.Context, string, string) (net.Conn, error)) func(context.Context, string, string) (net.Conn, error) {
	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		c, err := dial(ctx, network, addr)
		if err != nil {
			return nil, err
		}
		d.mu.Lock()
		defer d.mu.Unlock()
		if d.closed {
			c.Close()
			return nil, net.ErrClosed
		}
		d.conns = append(d.conns, c)
		return c, nil
	}
}

func (d *dialedConns) closeAll() {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.closed = true
	for _, c := range d.conns {
		c.Close()
	}
	d.conns = nil
}

func (t upstreamTransport) CloseIdleConnections() {
	t.base.CloseIdleConnections()
	t.proxies.closeIdle()
}

const maxProxies = 32

type proxyPool struct {
	mu     sync.Mutex
	by     map[string]*http.Transport
	direct *spreadTransport
	sleep  sleepWatch
}

func (p *proxyPool) get(base *http.Transport, proxy string) (http.RoundTripper, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.sleep.slept() {
		p.startAfresh(base)
	}
	if proxy == "" {
		return p.direct, nil
	}
	if t := p.by[proxy]; t != nil {
		return t, nil
	}
	u, err := parseProxy(proxy)
	if err != nil {
		return nil, err
	}
	if len(p.by) >= maxProxies {
		for _, t := range p.by {
			t.CloseIdleConnections()
		}
		p.by = nil
	}
	if p.by == nil {
		p.by = map[string]*http.Transport{}
	}
	t := base.Clone()
	keepHTTP2(t, base)
	if t.IdleConnTimeout <= 0 {
		t.IdleConnTimeout = defaultIdleConnTimeout
	}
	t.Proxy = http.ProxyURL(u)
	p.by[proxy] = t
	return t, nil
}

func (p *proxyPool) startAfresh(base *http.Transport) {
	p.closeIdleLocked()
	p.by = nil
	fresh := base.Clone()
	keepHTTP2(fresh, base)
	p.direct = &spreadTransport{base: fresh}
}

func keepHTTP2(c, base *http.Transport) {
	if c.Protocols == nil && c.TLSNextProto == nil && !c.ForceAttemptHTTP2 && base.TLSNextProto["h2"] != nil {
		c.ForceAttemptHTTP2 = true
	}
}

func parseProxy(proxy string) (*url.URL, error) {
	u, err := protocol.ParseProxyURL(proxy)
	if err != nil {
		return nil, fmt.Errorf("the account's proxy_url %w", err)
	}
	return u, nil
}

func (p *proxyPool) closeIdle() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.closeIdleLocked()
}

func (p *proxyPool) closeIdleLocked() {
	p.direct.CloseIdleConnections()
	for _, t := range p.by {
		t.CloseIdleConnections()
	}
}

// Info describes the call making an upstream request. It contains only the account's ID,
// settings, proxy and headers and the call's payload rules, never its credential or the request
// body. Settings are read-only.
type Info struct {
	AccountID string
	Settings  json.RawMessage
	Model     string
	Format    string
	// Operation is the protocol operation; a session turn uses protocol.TypeSessionTurn.
	Operation string
	// ProxyURL is the proxy the call's upstream requests go through; empty for none. Its user
	// name and password are secret: never log or show it.
	ProxyURL string
	// Headers are the account's extra headers, which Upstream sets on each request; read-only.
	// Values of headers about authentication are secret: never log or show them.
	Headers map[string]string
	// Payload is the payload rules core matched to the call or session turn (protocol minor
	// version 14, 15 for a turn), which Upstream applies to each JSON request body and
	// ApplyPayload to a message; nil for none. Read-only.
	Payload *payload.Rules
	Stream  bool
	// Timeouts holds the upstream timeouts core resolved for the account (protocol minor version
	// 22). Nil uses the SDK defaults.
	Timeouts *protocol.Timeouts

	capture *captureLog
}

type upstreamInfoKey struct{}

// UpstreamInfo returns the upstream information attached by the SDK dispatcher. It is
// absent on contexts created outside dispatch. Model and Format are empty without a request.
func UpstreamInfo(ctx context.Context) (Info, bool) {
	info, ok := ctx.Value(upstreamInfoKey{}).(Info)
	return info, ok
}

// Uncaptured returns ctx without the call's upstream capture: a request made with it goes as the
// call's other requests go (through its proxy, with its headers) but is not recorded. Use it for
// credential traffic a call makes for itself, such as trading a key for an access token: core
// removes only the account's own secrets from a capture, so the token, and what was sent for it,
// would reach the request log.
func Uncaptured(ctx context.Context) context.Context {
	info, ok := UpstreamInfo(ctx)
	if !ok || info.capture == nil {
		return ctx
	}
	info.capture = nil
	return context.WithValue(ctx, upstreamInfoKey{}, info)
}

// WithoutAccountHeaders returns ctx without the account's headers: a request made with it goes
// through the call's proxy and timeouts but carries none of the headers the account sets. Use it
// for a request to a host other than the provider's API, such as a download URL a reply names.
func WithoutAccountHeaders(ctx context.Context) context.Context {
	info, ok := UpstreamInfo(ctx)
	if !ok || len(info.Headers) == 0 {
		return ctx
	}
	info.Headers = nil
	return context.WithValue(ctx, upstreamInfoKey{}, info)
}

func withUpstreamInfo(ctx context.Context, call protocol.Call) (context.Context, *captureLog) {
	info := Info{Operation: call.Op}
	switch {
	case !call.Capture:
	case call.Type == protocol.TypeSessionTurn, call.Op == protocol.OpGenerate, call.Op == protocol.OpCountTokens, call.Op == protocol.OpEndpoint:
		info.capture = &captureLog{}
	}
	if call.Type == protocol.TypeSessionTurn {
		info.Operation = protocol.TypeSessionTurn
	}
	if call.Account != nil {
		info.AccountID, info.Settings, info.ProxyURL = call.Account.ID, call.Account.Settings, call.Account.ProxyURL
		info.Headers = call.Account.Headers
		info.Timeouts = call.Account.Timeouts
	}
	info.Payload = call.Payload
	if call.Request != nil {
		info.Model = call.Request.Model
		info.Stream = call.Request.Stream
		if call.Request.Native != nil {
			info.Format = call.Request.Native.Format
		}
	}
	ctx = context.WithValue(ctx, timeoutRecordKey{}, &timeoutRecord{})
	return context.WithValue(ctx, upstreamInfoKey{}, info), info.capture
}
