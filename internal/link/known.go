package link

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log"
	"net/netip"
	"net/url"
	"slices"
	"time"

	"github.com/stdotwork/pluxy/internal/thismachine"
	"github.com/stdotwork/pluxy/management"
	"github.com/stdotwork/pluxy/sdk/wirecase"
)

const (
	maxListed     = 12
	maxRemembered = 4
	notedAgain    = 24 * time.Hour
)

var errWeaker = errors.New("your home gives this address over plain http on your local network, and this pluxy linked at an address that protects the link's token better, so it does not use it by itself: pluxy link <address> makes it")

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

func (l *homeLink) alsoAt(addresses []string) {
	for _, address := range addresses {
		if l.index(address) >= 0 {
			continue
		}
		a := knownAddress{URL: address, Given: !wirecase.HasScheme(address, "http"), Listed: true}
		if u, err := url.Parse(address); err == nil {
			if ip, err := netip.ParseAddr(u.Hostname()); err == nil {
				a.Kind = addressKind(ip)
			}
		}
		l.Addresses = append(l.Addresses, a)
	}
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

func (r *route) over() (kind string, inClearAtHome bool) {
	a := r.dialed.Load()
	if a == nil || thismachine.IsLoopback(a.String()) {
		return "", false
	}
	return addressKind(*a), r.plain != nil && onHomeNetwork(*a)
}

func (n *Node) arrived(l *homeLink, r *route) {
	kind, inClear := r.over()
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.link == l && l.used(r.address, kind, second(n.now()), inClear) {
		n.saveLink(l)
	}
}

func (n *Node) readdress(ctx context.Context, l *homeLink, address string) (management.LinkStatus, error) {
	r := n.routeTo(way{address: address, plain: n.plainAllowed, refused: errPlainRefused})
	defer r.close()
	mctx, cancel := context.WithTimeout(ctx, reachWithin)
	defer cancel()
	err := r.meet(mctx, l.HomeID)
	switch another := (*anotherPluxyError)(nil); {
	case errors.As(err, &another):
		return management.LinkStatus{}, &HomeError{Code: "conflict", Message: fmt.Sprintf(
			"this pluxy is linked to %s, and %s is another pluxy (%s): run pluxy unlink first to link to that one", l.HomeName, placeOf(address), another.name)}
	case errors.Is(err, errPlainRefused):
		return management.LinkStatus{}, &HomeError{Code: "invalid_request", Message: errPlainRefused.Error(), Cause: errPlainRefused}
	case err != nil:
		return management.LinkStatus{}, withoutName(address, err)
	}
	if err := n.give(l, r); err != nil {
		return management.LinkStatus{}, err
	}
	log.Printf("link: %s is at %s", l.HomeName, address)
	return n.Status(), nil
}

func (n *Node) give(l *homeLink, r *route) error {
	kind, inClear := r.over()
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.link != l {
		return ErrNotLinked
	}
	next := *l
	next.Addresses = slices.Clone(l.Addresses)
	next.giveAddress(r.address, kind, second(n.now()), inClear)
	online := n.connection == management.ConnectionOnline
	if online {
		next.Address = l.Address
	}
	if err := n.file.SaveJSON(next); err != nil {
		return err
	}
	changed := l.Address != next.Address
	l.Address, l.Addresses, l.OnHomeNetwork = next.Address, next.Addresses, next.OnHomeNetwork
	n.changed()
	if changed {
		n.tryFirst = next.Address
		if n.cancelSearch != nil {
			n.cancelSearch(errAddressChanged)
			return nil
		}
	}
	if !online {
		select {
		case n.nudge <- struct{}{}:
		default:
		}
	}
	return nil
}

func (l *homeLink) giveAddress(address, kind string, at time.Time, onHomeNetwork bool) {
	for i := range l.Addresses {
		l.Addresses[i].Given = false
	}
	if i := l.index(address); i >= 0 {
		l.Addresses[i].Given = true
	} else {
		l.Addresses = append(l.Addresses, knownAddress{URL: address, Given: true})
	}
	l.used(address, kind, at, onHomeNetwork)
}

func (n *Node) lastAddress(l *homeLink) string {
	n.mu.Lock()
	defer n.mu.Unlock()
	return l.Address
}

func (n *Node) finishSearch(ctx context.Context, l *homeLink, errs map[string]error) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.link == l {
		n.cancelSearch = nil
	}
	if n.link != l || ctx.Err() != nil {
		return context.Cause(ctx)
	}
	n.trouble = map[string]string{}
	for address, err := range errs {
		n.trouble[address] = cleanTo(connectError(err).Error(), maxReason)
	}
	return nil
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
