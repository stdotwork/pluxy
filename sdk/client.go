package sdk

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const maxRedirects = 5

var unackedLimit = 10 * time.Second

// ClientOption changes the client NewClient builds.
type ClientOption func(*clientConfig)

type clientConfig struct {
	tune        []func(*http.Transport)
	timeout     time.Duration
	noRedirects bool
}

// NoRedirects makes the client follow no redirect: the 3xx reply is returned as it is. Use it for
// a login or token request, whose body (an authorization code, a refresh token) a redirect
// would carry wherever it points.
func NoRedirects() ClientOption {
	return func(c *clientConfig) { c.noRedirects = true }
}

// WithTimeout sets the time limit of a whole request, body included, as http.Client.Timeout does.
// Without it a request has no limit after its connection is made: a long generation is not a
// failure, and cancellation comes from the call's context.
func WithTimeout(d time.Duration) ClientOption {
	return func(c *clientConfig) { c.timeout = d }
}

// TuneTransport changes the client's transport before Upstream wraps it, for an upstream that
// needs a setting the standard transport does not have (DisableCompression, for example). The
// transport is the client's own: nothing else shares it.
func TuneTransport(tune func(*http.Transport)) ClientOption {
	return func(c *clientConfig) { c.tune = append(c.tune, tune) }
}

// NewClient returns the HTTP client an extension makes every upstream request with, including
// login, refresh and WebSocket handshakes. Its transport is the standard one (30 second dial and
// TLS handshake limits, 30 second keep-alive, HTTP/2, at most 100 idle connections kept for 10
// minutes, no proxy from the environment) wrapped by Upstream, so the account's proxy, headers,
// payload rules and capture apply.
//
// On Linux a connection that was quiet for 2 seconds or more, and then gets no acknowledgement for
// the first data sent on it, is closed: after 10 seconds, or up to 20 when the path is so slow that
// the kernel has not yet sent the data again four times. So a request on a connection whose network
// path died does not wait for the HTTP/2 ping or a response timeout, while an upload or a stream
// that is under way, and an upstream that is only slow to answer, are not affected. On other
// systems, where the state of the socket cannot be read, and in a client whose TuneTransport
// replaces DialContext, connections go without this.
//
// On Linux the dialer sets TCP_NOTSENT_LOWAT to 16 KiB: the kernel asks for more data only once less
// than that is unsent. It is a threshold, not a strict cap.
//
// It follows a redirect only to the same origin as the first request: same scheme, host (compared
// without regard to case) and port (80 for http and 443 for https when the URL has none), at most
// 5 times, and for a request whose context carries a key's address (WithKeyAddress) only to a URL
// KeyRedirect allows. Go carries x-api-key, x-goog-api-key and a request body to another host, so a
// redirect there would send the account's credential away. A redirect it refuses is not an error: the
// 3xx reply is returned as it is, and StatusError reports it.
func NewClient(opts ...ClientOption) *http.Client {
	var cfg clientConfig
	for _, opt := range opts {
		opt(&cfg)
	}
	t := &http.Transport{
		DialContext:         dialUpstream,
		TLSHandshakeTimeout: 30 * time.Second,
		ForceAttemptHTTP2:   true,
		MaxIdleConns:        100,
		IdleConnTimeout:     10 * time.Minute,
	}
	for _, tune := range cfg.tune {
		tune(t)
	}
	c := &http.Client{Transport: Upstream(t), Timeout: cfg.timeout, CheckRedirect: sameOriginRedirects}
	if cfg.noRedirects {
		c.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	}
	return c
}

func dialUpstream(ctx context.Context, network, addr string) (net.Conn, error) {
	d := net.Dialer{Timeout: 30 * time.Second, KeepAlive: 30 * time.Second, Control: limitUnsent}
	c, err := d.DialContext(ctx, network, addr)
	if err != nil {
		return nil, err
	}
	return limitUnacked(c, unackedLimit), nil
}

func sameOriginRedirects(req *http.Request, via []*http.Request) error {
	if !sameOrigin(via[0].URL, req.URL) || !KeyRedirect(req) {
		return http.ErrUseLastResponse
	}
	if len(via) > maxRedirects {
		return fmt.Errorf("stopped after %d redirects", maxRedirects)
	}
	return nil
}

func sameOrigin(a, b *url.URL) bool {
	return strings.EqualFold(a.Scheme, b.Scheme) &&
		strings.EqualFold(a.Hostname(), b.Hostname()) &&
		originPort(a) == originPort(b)
}

func originPort(u *url.URL) string {
	if p := u.Port(); p != "" {
		return p
	}
	switch strings.ToLower(u.Scheme) {
	case "http":
		return "80"
	case "https":
		return "443"
	}
	return ""
}
