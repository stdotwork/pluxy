package server

import (
	"container/list"
	"crypto/sha256"
	"log"
	"net/http"
	"net/netip"
	"slices"
	"sync"
	"time"
)

const (
	lockoutFailures      = 5
	lockoutProxyFailures = 50
	lockoutFor           = 30 * time.Minute
	lockoutLocalFor      = 10 * time.Second
	lockoutIdle          = 2 * time.Hour
	lockoutSweep         = 10 * time.Minute
	lockoutClients       = 10000
)

// Tailscale gives every device one address of its own in fd7a:115c:a1e0::/48, so a /64 there holds many devices.
// https://tailscale.com/kb/1033/ip-and-dns-addresses
var tailscaleIPv6 = netip.MustParsePrefix("fd7a:115c:a1e0::/48")

type lockout struct {
	mu       sync.Mutex
	clients  map[netip.Prefix]*attempts
	counting list.List
	blocking list.List
	failures int
	hold     time.Duration
	max      int
	keep     bool
	leak     time.Duration
	swept    time.Time
	now      func() time.Time
}

type attempts struct {
	key    netip.Prefix
	wrong  []sentKey
	last   time.Time
	leaked time.Time
	until  time.Time
	in     *list.List
	at     *list.Element
}

type sentKey struct {
	digest  [sha256.Size]byte
	against [sha256.Size]byte
}

func sent(token string) sentKey { return sentKey{digest: sha256.Sum256([]byte(token))} }

func newLockout(failures int) *lockout {
	return &lockout{clients: map[netip.Prefix]*attempts{}, failures: failures, hold: lockoutFor, max: lockoutClients, now: time.Now}
}

func lockoutKey(a netip.Addr) netip.Prefix {
	if !a.IsValid() {
		return netip.Prefix{}
	}
	if a.Is6() && !tailscaleIPv6.Contains(a) {
		p, _ := a.Prefix(64)
		return p
	}
	return netip.PrefixFrom(a, a.BitLen())
}

func (l *lockout) blocked(a netip.Addr) time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()
	if at := l.clients[lockoutKey(a)]; at != nil {
		return max(at.until.Sub(l.now()), 0)
	}
	return 0
}

func (l *lockout) refused(a netip.Addr, k sentKey) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	at := l.clients[lockoutKey(a)]
	return at != nil && slices.Contains(at.wrong, k)
}

func (l *lockout) attempt(a netip.Addr, k sentKey, right bool) (left time.Duration, blockedNow bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	l.sweep(now)
	key := lockoutKey(a)
	at := l.clients[key]
	if at != nil {
		if left := at.until.Sub(now); left > 0 {
			return left, false
		}
	}
	if right {
		if at != nil && !l.keep {
			l.forget(at)
		}
		return 0, false
	}
	if at == nil {
		if len(l.clients) >= l.max {
			l.dropOne(now)
		}
		at = &attempts{key: key}
		l.clients[key] = at
	} else if now.Sub(at.last) > lockoutIdle {
		at.wrong = nil
	} else if l.leak > 0 {
		n := max(int(now.Sub(at.leaked)/l.leak), 0)
		at.wrong = at.wrong[min(n, len(at.wrong)):]
		at.leaked = at.leaked.Add(time.Duration(n) * l.leak)
	}
	if len(at.wrong) == 0 {
		at.leaked = now
	}
	at.count(k)
	at.last = now
	if len(at.wrong) < l.failures {
		l.place(at, &l.counting)
		return 0, false
	}
	at.wrong, at.until = nil, now.Add(l.hold)
	l.place(at, &l.blocking)
	return 0, true
}

func (at *attempts) count(k sentKey) {
	i := slices.IndexFunc(at.wrong, func(w sentKey) bool { return w.digest == k.digest })
	switch {
	case i < 0:
		at.wrong = append(at.wrong, k)
	case k.against != sentKey{}.against:
		at.wrong[i].against = k.against
	}
}

func (l *lockout) place(at *attempts, in *list.List) {
	if at.in != nil {
		at.in.Remove(at.at)
	}
	at.in, at.at = in, in.PushBack(at)
}

func (l *lockout) forget(at *attempts) {
	at.in.Remove(at.at)
	at.in, at.at = nil, nil
	delete(l.clients, at.key)
}

func front(in *list.List) *attempts {
	if e := in.Front(); e != nil {
		return e.Value.(*attempts)
	}
	return nil
}

func (l *lockout) sweep(now time.Time) {
	if now.Sub(l.swept) < lockoutSweep {
		return
	}
	l.swept = now
	for _, in := range []*list.List{&l.counting, &l.blocking} {
		for at := front(in); at != nil && now.Sub(at.last) > lockoutIdle && !now.Before(at.until); at = front(in) {
			l.forget(at)
		}
	}
}

func (l *lockout) dropOne(now time.Time) {
	victim := front(&l.counting)
	if b := front(&l.blocking); b != nil && (victim == nil || !now.Before(b.until) && b.last.Before(victim.last)) {
		victim = b
	}
	if victim != nil {
		l.forget(victim)
	}
}

type throttle struct {
	name                   string
	direct, proxied, proxy *lockout
	local, codes           *lockout
	inAddress              *throttle
}

func newThrottle(name string) *throttle {
	t := newOneThrottle(name)
	t.inAddress = newOneThrottle(name)
	return t
}

func (t *throttle) forKeyOf(r *http.Request) *throttle {
	if clientToken(r, false) == "" && r.Header.Get("X-Goog-Api-Key") == "" {
		return t.inAddress
	}
	return t
}

func newOneThrottle(name string) *throttle {
	local, codes := newLockout(lockoutFailures), newLockout(lockoutFailures)
	local.hold, codes.hold = lockoutLocalFor, lockoutLocalFor
	proxy := newLockout(lockoutProxyFailures)
	proxy.keep, proxy.leak = true, lockoutFor/lockoutProxyFailures
	return &throttle{name: name, direct: newLockout(lockoutFailures), proxied: newLockout(lockoutFailures), proxy: proxy, local: local, codes: codes}
}

type gate struct {
	name                string
	client, proxy       netip.Addr
	counts, proxyCounts *lockout
}

func (t *throttle) gateFor(r *http.Request) gate {
	g := gate{name: t.name, client: ClientIP(r), counts: t.direct, proxyCounts: t.proxy}
	if a, ok := rootProxied(r); ok {
		g.client, g.proxy, g.counts = a, g.client, t.proxied
	}
	return g
}

func (t *throttle) tailscaleGate(r *http.Request) gate {
	return gate{name: t.name, client: ClientIP(r), counts: t.proxy}
}

var thisMachine = netip.MustParseAddr("127.0.0.1")

func (t *throttle) localGate() gate {
	return gate{name: t.name, client: thisMachine, counts: t.local}
}

func (t *throttle) codeGate() gate {
	return gate{name: t.name, client: thisMachine, counts: t.codes}
}

func (g gate) blocked() time.Duration {
	left := g.counts.blocked(g.client)
	if g.proxy.IsValid() {
		left = max(left, g.proxyCounts.blocked(g.proxy))
	}
	return left
}

func (g gate) refused(k sentKey) bool {
	return g.counts.refused(g.client, k) || g.proxy.IsValid() && g.proxyCounts.refused(g.proxy, k)
}

func (g gate) record(k sentKey, right bool, what string) time.Duration {
	left, blockedNow := g.counts.attempt(g.client, k, right)
	if left == 0 && g.proxy.IsValid() {
		var proxyBlockedNow bool
		left, proxyBlockedNow = g.proxyCounts.attempt(g.proxy, k, right)
		if proxyBlockedNow {
			log.Printf("%s: %d failed %s through the proxy at %s; refusing every call through it for %s", g.name, lockoutProxyFailures, what, g.proxy, lockoutFor)
		}
	}
	if left == 0 && !right && blockedNow {
		inARow := " in a row"
		if g.counts.keep {
			inARow = ""
		}
		log.Printf("%s: %d failed %s%s from %s; refusing it for %s", g.name, g.counts.failures, what, inARow, g.client, g.counts.hold)
	}
	return left
}
