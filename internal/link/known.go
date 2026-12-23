package link

import (
	"cmp"
	"errors"
	"net/netip"
	"net/url"
	"slices"
	"time"

	"github.com/stdotwork/pluxy/internal/thismachine"
	"github.com/stdotwork/pluxy/management"
)

const (
	maxListed     = 12
	maxRemembered = 4
	notedAgain    = 24 * time.Hour
)

var errWeaker = errors.New("the home gives this address over plain http on the home network, and this pluxy linked at an address that protects the link's token better, so it does not use it by itself: pluxy link <address> makes it")

type knownAddress struct {
	URL      string     `json:"url"`
	Kind     string     `json:"kind,omitempty"`
	Given    bool       `json:"given,omitempty"`
	Listed   bool       `json:"listed,omitempty"`
	WorkedAt *time.Time `json:"worked_at,omitempty"`
}

func (a knownAddress) worked() time.Time {
	if a.WorkedAt == nil {
		return time.Time{}
	}
	return *a.WorkedAt
}

func (l *homeLink) index(address string) int {
	return slices.IndexFunc(l.Addresses, func(a knownAddress) bool { return a.URL == address })
}

func (l *homeLink) knowsItsAddress() {
	if l.index(l.Address) < 0 {
		l.Addresses = append([]knownAddress{{URL: l.Address, Given: true}}, l.Addresses...)
	}
}

func usable(address string) (string, bool) {
	address, err := NormalizeAddress(address)
	if err != nil {
		return "", false
	}
	u, err := url.Parse(address)
	if err != nil {
		return "", false
	}
	ip, err := netip.ParseAddr(u.Hostname())
	return address, u.Hostname() != "" && !thismachine.IsLoopback(u.Hostname()) && (err != nil || !ip.IsUnspecified() && !ip.IsMulticast())
}

func knownKind(kind string) string {
	if kind == management.AddressHome || kind == management.AddressTailnet {
		return kind
	}
	return management.AddressOther
}

func (l *homeLink) learn(listed []management.HomeAddress) bool {
	next := make([]knownAddress, 0, len(listed)+len(l.Addresses))
	for _, h := range listed {
		if len(next) == maxListed {
			break
		}
		address, ok := usable(h.URL)
		if !ok || slices.ContainsFunc(next, func(a knownAddress) bool { return a.URL == address }) {
			continue
		}
		a := knownAddress{URL: address}
		if i := l.index(address); i >= 0 {
			a = l.Addresses[i]
		}
		a.Kind, a.Listed = knownKind(h.Kind), true
		next = append(next, a)
	}
	others := slices.DeleteFunc(slices.Clone(l.Addresses), func(a knownAddress) bool {
		return slices.ContainsFunc(next, func(o knownAddress) bool { return o.URL == a.URL })
	})
	slices.SortStableFunc(others, func(a, b knownAddress) int { return b.worked().Compare(a.worked()) })
	remembered := 0
	for _, a := range others {
		a.Listed = false
		if a.URL != l.Address && !a.Given {
			if a.WorkedAt == nil || remembered == maxRemembered {
				continue
			}
			remembered++
		}
		next = append(next, a)
	}
	same := slices.EqualFunc(l.Addresses, next, func(a, b knownAddress) bool {
		return a.URL == b.URL && a.Kind == b.Kind && a.Given == b.Given && a.Listed == b.Listed
	})
	l.Addresses = next
	return !same
}

func (l *homeLink) used(address, kind string, at time.Time, onHomeNetwork bool) bool {
	l.knowsItsAddress()
	i := l.index(address)
	if i < 0 {
		return false
	}
	a := &l.Addresses[i]
	changed := l.Address != address || at.Sub(a.worked()) >= notedAgain || a.Kind == "" && kind != "" || a.Given && l.OnHomeNetwork != onHomeNetwork
	l.Address, a.WorkedAt = address, &at
	a.Kind = cmp.Or(a.Kind, kind)
	if a.Given {
		l.OnHomeNetwork = onHomeNetwork
	}
	return changed
}

func directness(kind string) int {
	switch kind {
	case "", management.AddressHome:
		return 0
	case management.AddressTailnet:
		return 1
	}
	return 2
}

func (l *homeLink) inOrder() []knownAddress {
	return slices.SortedStableFunc(slices.Values(l.Addresses), func(a, b knownAddress) int {
		return cmp.Or(directness(a.Kind)-directness(b.Kind), b.worked().Compare(a.worked()))
	})
}

func (n *Node) waysHome(l *homeLink) []way {
	n.mu.Lock()
	defer n.mu.Unlock()
	l.knowsItsAddress()
	onItsHomeNetwork := l.OnHomeNetwork
	var out []way
	for _, a := range l.inOrder() {
		w := way{address: a.URL, plain: n.plainAllowed, refused: errPlainRefused}
		if !a.Given && !onItsHomeNetwork {
			w.plain, w.refused = n.sealed, errWeaker
		}
		out = append(out, w)
	}
	return out
}

func (n *Node) keepAddresses(l *homeLink, listed []management.HomeAddress) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.link == l && l.learn(listed) {
		n.saveLink(l)
		n.changed()
	}
}

func (n *Node) arrived(l *homeLink, r *route) {
	kind, inClear := "", false
	if a := r.dialed.Load(); a != nil && !thismachine.IsLoopback(a.String()) {
		kind = addressKind(*a)
		inClear = r.plain != nil && onHomeNetwork(*a)
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.link == l && l.used(r.address, kind, second(n.now()), inClear) {
		n.saveLink(l)
	}
}

func (n *Node) lastAddress(l *homeLink) string {
	n.mu.Lock()
	defer n.mu.Unlock()
	return l.Address
}

func (n *Node) noteTried(l *homeLink, errs map[string]error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.link != l {
		return
	}
	n.trouble = map[string]string{}
	for address, err := range errs {
		n.trouble[address] = cleanTo(connectError(err).Error(), maxReason)
	}
}

func (n *Node) addressViews(l *homeLink) []management.LinkAddress {
	out := []management.LinkAddress{}
	for _, a := range l.inOrder() {
		inUse := a.URL == l.Address && n.connection == management.ConnectionOnline
		v := management.LinkAddress{URL: a.URL, Kind: a.Kind, Given: a.Given, InUse: inUse}
		if !inUse {
			v.Error = n.trouble[a.URL]
		}
		out = append(out, v)
	}
	return out
}
