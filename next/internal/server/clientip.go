package server

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"sync"
)

var forwardingHeaders = map[string]bool{
	"Forwarded":                true,
	"Via":                      true,
	"Cdn-Loop":                 true,
	"X-Real-Ip":                true,
	"X-Client-Ip":              true,
	"X-Cluster-Client-Ip":      true,
	"True-Client-Ip":           true,
	"Cf-Connecting-Ip":         true,
	"Cf-Connecting-Ipv6":       true,
	"Fastly-Client-Ip":         true,
	"X-Azure-Clientip":         true,
	"X-Azure-Socketip":         true,
	"X-Envoy-External-Address": true,
	"Tailscale-Funnel-Request": true,
}

func isForwardingHeader(name string) bool {
	return forwardingHeaders[name] || strings.HasPrefix(name, "X-Forwarded-") || strings.HasPrefix(name, "X-Original-")
}

func carriesForwarding(h http.Header) bool {
	for name, vals := range h {
		if isForwardingHeader(http.CanonicalHeaderKey(name)) && strings.TrimSpace(strings.Join(vals, "")) != "" {
			return true
		}
	}
	return false
}

func parseTrustedProxies(list []string) ([]netip.Prefix, error) {
	var out []netip.Prefix
	for i, s := range list {
		s = strings.TrimSpace(s)
		p, err := netip.ParsePrefix(s)
		if err != nil {
			a, aerr := netip.ParseAddr(s)
			if aerr != nil || a.Zone() != "" {
				return nil, fmt.Errorf("config: trusted_proxies[%d] %q is not an IP address or a CIDR range", i, s)
			}
			p = netip.PrefixFrom(a, a.BitLen())
		}
		if p.Addr().Is4In6() {
			p = netip.PrefixFrom(p.Addr().Unmap(), max(p.Bits()-96, 0))
		}
		out = append(out, p.Masked())
	}
	return out, nil
}

func trustedProxy(trusted []netip.Prefix, a netip.Addr) bool {
	for _, p := range trusted {
		if p.Contains(a) {
			return true
		}
	}
	return false
}

func forwardedClient(trusted []netip.Prefix, r *http.Request) (netip.Addr, bool) {
	peer := remoteAddr(r)
	if !peer.IsValid() || !trustedProxy(trusted, peer) {
		return netip.Addr{}, false
	}
	if vals := r.Header.Values("X-Forwarded-For"); len(vals) > 0 {
		items := strings.Split(strings.Join(vals, ","), ",")
		for i := len(items) - 1; i >= 0; i-- {
			a, ok := parseClient(items[i])
			if !ok {
				break
			}
			if i == 0 || !trustedProxy(trusted, a) {
				return a, true
			}
		}
	}
	return parseClient(r.Header.Get("X-Real-IP"))
}

func parseClient(s string) (netip.Addr, bool) {
	a, err := netip.ParseAddr(strings.TrimSpace(s))
	if err != nil || a.Zone() != "" {
		return netip.Addr{}, false
	}
	return a.Unmap(), true
}

func remoteAddr(r *http.Request) netip.Addr { return remoteAddrPort(r).Addr() }

func remoteAddrPort(r *http.Request) netip.AddrPort {
	ap, err := netip.ParseAddrPort(r.RemoteAddr)
	if err != nil {
		return netip.AddrPort{}
	}
	return netip.AddrPortFrom(ap.Addr().Unmap(), ap.Port())
}

func localAddrPort(r *http.Request) netip.AddrPort {
	a, ok := r.Context().Value(http.LocalAddrContextKey).(net.Addr)
	if !ok || a == nil {
		return netip.AddrPort{}
	}
	ap, err := netip.ParseAddrPort(a.String())
	if err != nil {
		return netip.AddrPort{}
	}
	return netip.AddrPortFrom(ap.Addr().Unmap(), ap.Port())
}

func localAddr(r *http.Request) netip.Addr { return localAddrPort(r).Addr() }

type client struct {
	addr       netip.Addr
	forwarded  bool
	ownAddress bool
	proxied    bool
}

type clientKey struct{}

func WithClientIP(cfg func() *Config, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c := clientOf(cfg().trusted, r)
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), clientKey{}, c)))
	})
}

func clientOf(trusted []netip.Prefix, r *http.Request) client {
	c := client{addr: remoteAddr(r)}
	if local := localAddr(r); c.addr.IsValid() && local == c.addr {
		c.ownAddress = true
	}
	if a, ok := forwardedClient(trusted, r); ok && !(c.thisMachine() && passedOnByTailscale(r)) {
		return client{addr: a, proxied: true}
	}
	if carriesForwarding(r.Header) {
		c.forwarded = true
		return c
	}
	if !c.thisMachine() {
		return c
	}
	h := handOverFor(r)
	if a, ok := tailnetDevice(r, h); ok {
		return client{addr: a}
	}
	c.forwarded = h.passedOn
	return c
}

type handOver struct {
	passedOn bool
	namePeer func() (netip.Addr, naming)
}

type naming int

const (
	named naming = iota
	notNamed
	askAgainLater
)

var tailscaleHandedOver = handOverOf

type connFacts struct {
	once     sync.Once
	handOver handOver
	naming   sync.Mutex
	settled  bool
	device   netip.Addr
	asking   *question
}

type question struct {
	answered chan struct{}
	device   netip.Addr
}

type connFactsKey struct{}

func ConnContext(ctx context.Context, _ net.Conn) context.Context {
	return context.WithValue(ctx, connFactsKey{}, &connFacts{})
}

func handOverFor(r *http.Request) handOver {
	peer, local := remoteAddrPort(r), localAddrPort(r)
	f, ok := r.Context().Value(connFactsKey{}).(*connFacts)
	if !ok {
		return tailscaleHandedOver(peer, local)
	}
	f.once.Do(func() { f.handOver = tailscaleHandedOver(peer, local) })
	return f.handOver
}

func passedOnByTailscale(r *http.Request) bool { return handOverFor(r).passedOn }

func tailnetDevice(r *http.Request, h handOver) (netip.Addr, bool) {
	if h.namePeer == nil {
		return netip.Addr{}, false
	}
	f, ok := r.Context().Value(connFactsKey{}).(*connFacts)
	if !ok {
		a, n := h.namePeer()
		return a, n == named
	}
	f.naming.Lock()
	if f.settled {
		f.naming.Unlock()
		return f.device, f.device.IsValid()
	}
	if q := f.asking; q != nil {
		f.naming.Unlock()
		<-q.answered
		return q.device, q.device.IsValid()
	}
	q := &question{answered: make(chan struct{})}
	f.asking = q
	f.naming.Unlock()

	n := askAgainLater
	defer func() {
		f.naming.Lock()
		f.device, f.settled, f.asking = q.device, n != askAgainLater, nil
		f.naming.Unlock()
		close(q.answered)
	}()
	var a netip.Addr
	a, n = h.namePeer()
	if n == named {
		q.device = a
	}
	return q.device, q.device.IsValid()
}

func clientFor(r *http.Request) client {
	if c, ok := r.Context().Value(clientKey{}).(client); ok {
		return c
	}
	return clientOf(nil, r)
}

func ClientIP(r *http.Request) netip.Addr { return clientFor(r).addr }

func ClientIPBehindRootProxy(r *http.Request) netip.Addr {
	if a, ok := rootProxied(r); ok {
		return a
	}
	return ClientIP(r)
}

func (c client) thisMachine() bool { return c.addr.IsLoopback() || c.ownAddress }

func FromThisMachine(r *http.Request) bool {
	c := clientFor(r)
	return c.thisMachine() && !c.forwarded
}

func ThroughLocalProxy(r *http.Request) bool {
	c := clientOf(nil, r)
	return c.thisMachine() && c.forwarded
}

func throughUnknownLocalProxy(r *http.Request) bool {
	c := clientFor(r)
	return c.thisMachine() && c.forwarded
}

var socketOwner = openedByRoot

type SocketOwner func(peer, local netip.AddrPort) (root bool)

type socketOwnerKey struct{}

func WithSocketOwner(owner SocketOwner, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), socketOwnerKey{}, owner)))
	})
}

func ownerOf(r *http.Request) SocketOwner {
	if o, ok := r.Context().Value(socketOwnerKey{}).(SocketOwner); ok {
		return o
	}
	return socketOwner
}

func rootProxied(r *http.Request) (netip.Addr, bool) {
	c := clientFor(r)
	if !c.forwarded || !c.thisMachine() {
		return netip.Addr{}, false
	}
	vals := r.Header.Values("X-Forwarded-For")
	if len(vals) == 0 {
		return netip.Addr{}, false
	}
	items := strings.Split(vals[len(vals)-1], ",")
	a, ok := parseClient(items[len(items)-1])
	if !ok {
		return netip.Addr{}, false
	}
	peer := remoteAddrPort(r)
	if !peer.IsValid() {
		return netip.Addr{}, false
	}
	if !ownerOf(r)(peer, localAddrPort(r)) {
		return netip.Addr{}, false
	}
	return a, true
}

func clientScheme(r *http.Request) string {
	if r.TLS != nil {
		return "https"
	}
	if strings.EqualFold(strings.TrimSpace(firstValue(r.Header.Get("X-Forwarded-Proto"))), "https") {
		return "https"
	}
	return "http"
}
