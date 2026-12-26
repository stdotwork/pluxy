package link

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/stdotwork/pluxy/internal/manage/respond"
	"github.com/stdotwork/pluxy/internal/thismachine"
)

const (
	movesPath      = Prefix + "moves"
	msgLeasesAgain = "leases.again"
)

var ErrMoveUnsafe = errors.New("a move sends the account's secret (its refresh token or API key), so over plain http it goes only to this computer or to an address a network such as Tailscale encrypts: on a tailnet without HTTPS certificates, link to your home at its Tailscale share or tailnet address, with Tailscale running here on its own network interface, not in userspace networking; elsewhere, link to your home's https:// address")

type Refusal struct {
	Status  int
	Code    string
	Message string
}

func (e *Refusal) Error() string { return e.Message }

type moveMessage struct {
	Move    string          `json:"move"`
	Account json.RawMessage `json:"account"`
}

type leasesAgain struct {
	Type string `json:"type"`
}

func (n *Node) SetEncrypts(f func(ctx context.Context, addr netip.Addr) bool) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.encrypts = f
}

func (n *Node) MoveSafe(ctx context.Context, address string) error {
	u, err := url.Parse(address)
	if err != nil {
		return ErrMoveUnsafe
	}
	switch u.Scheme {
	case "https":
		return nil
	case "http":
	default:
		return ErrMoveUnsafe
	}
	addrs, err := n.lookup(ctx, u.Hostname())
	if err != nil {
		return markNotSent(homeUnreachable(err))
	}
	if slices.ContainsFunc(addrs, func(a netip.Addr) bool { return n.sealed(ctx, a) }) {
		return nil
	}
	return ErrMoveUnsafe
}

func (n *Node) sealed(ctx context.Context, a netip.Addr) bool {
	a = a.Unmap()
	if thismachine.IsLoopback(a.String()) {
		return true
	}
	n.mu.Lock()
	f := n.encrypts
	n.mu.Unlock()
	return f != nil && f(ctx, a)
}

func (n *Node) lookup(ctx context.Context, host string) ([]netip.Addr, error) {
	if host == "" {
		return []netip.Addr{netip.AddrFrom4([4]byte{127, 0, 0, 1})}, nil
	}
	if a, err := netip.ParseAddr(host); err == nil {
		return []netip.Addr{a.Unmap()}, nil
	}
	addrs, err := n.resolve(ctx, host)
	for i, a := range addrs {
		addrs[i] = a.Unmap()
	}
	return addrs, err
}

func (n *Node) dialOnly(allowed func(context.Context, netip.Addr) bool, refused error) func(ctx context.Context, network, address string) (net.Conn, error) {
	return func(ctx context.Context, network, address string) (net.Conn, error) {
		c, _, err := n.dialAllowed(ctx, allowed, refused, network, address)
		return c, err
	}
}

func (n *Node) dialAllowed(ctx context.Context, allowed func(context.Context, netip.Addr) bool, refused error, network, address string) (net.Conn, netip.Addr, error) {
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return nil, netip.Addr{}, err
	}
	addrs, err := n.lookup(ctx, host)
	if err != nil {
		return nil, netip.Addr{}, markNotSent(err)
	}
	var failed []error
	for _, a := range addrs {
		if !allowed(ctx, a) {
			continue
		}
		c, err := n.dialIP(ctx, network, net.JoinHostPort(a.String(), port))
		if err == nil {
			return c, a, nil
		}
		failed = append(failed, err)
	}
	if len(failed) == 0 {
		return nil, netip.Addr{}, refused
	}
	return nil, netip.Addr{}, markNotSent(errors.Join(failed...))
}

type notSentError struct{ err error }

func (e *notSentError) Error() string { return e.err.Error() }

func (e *notSentError) Unwrap() error { return e.err }

func markNotSent(err error) error {
	if err == nil || NotSent(err) {
		return err
	}
	return &notSentError{err}
}

func NotSent(err error) bool {
	var ns *notSentError
	return errors.As(err, &ns)
}

func notSentDial(dial func(ctx context.Context, network, address string) (net.Conn, error)) func(ctx context.Context, network, address string) (net.Conn, error) {
	return func(ctx context.Context, network, address string) (net.Conn, error) {
		c, err := dial(ctx, network, address)
		if err != nil {
			return nil, markNotSent(err)
		}
		return c, nil
	}
}

func newPlainClient(dial func(ctx context.Context, network, address string) (net.Conn, error)) *http.Client {
	return &http.Client{
		Transport:     &http.Transport{Proxy: nil, DialContext: dial, DisableKeepAlives: true, ResponseHeaderTimeout: longPoll + 10*time.Second},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

func (h *Home) OnMove(f func(device, move string, account json.RawMessage) (string, error)) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.onMove = f
}

func (h *Home) acceptMove(device, move string, account json.RawMessage) (string, error) {
	h.mu.Lock()
	f := h.onMove
	h.mu.Unlock()
	if f == nil {
		return "", &Refusal{Status: http.StatusConflict, Code: "conflict", Message: "this home takes no accounts from its devices"}
	}
	return f(device, move, account)
}

func (h *Home) serveMove(w http.ResponseWriter, r *http.Request, gate Gate) {
	d, ok := h.deviceOf(w, r, gate)
	if !ok {
		return
	}
	raw, ok := respond.Body(w, r, maxMessage)
	if !ok {
		return
	}
	var m moveMessage
	if !respond.Decode(w, raw, &m) {
		return
	}
	if !wordy(m.Move, 128) || len(m.Account) == 0 {
		respond.Error(w, http.StatusBadRequest, "invalid_request", "a move needs its move ID and the account")
		return
	}
	id, err := h.acceptMove(d.ID, m.Move, m.Account)
	var rf *Refusal
	switch {
	case errors.As(err, &rf):
		respond.Error(w, rf.Status, rf.Code, rf.Message)
	case err != nil:
		log.Printf("error: link: taking an account from device %s: %v", d.Name, err)
		respond.Error(w, http.StatusInternalServerError, "internal", "this home could not keep the account")
	default:
		respond.JSON(w, http.StatusOK, map[string]string{"account": id})
	}
}

func (n *Node) waysForAMove(ctx context.Context, l *homeLink) ([]way, error) {
	addresses := []string{n.lastAddress(l)}
	for _, w := range n.waysHome(l) {
		if w.address != addresses[0] {
			addresses = append(addresses, w.address)
		}
	}
	var ways []way
	var why error
	for _, address := range addresses {
		if err := n.MoveSafe(ctx, address); err == nil {
			ways = append(ways, way{address: address, plain: n.sealed, refused: ErrMoveUnsafe})
		} else if why == nil {
			why = err
		}
	}
	if len(ways) == 0 {
		return nil, why
	}
	return ways, nil
}

func (n *Node) CanMove(ctx context.Context) error {
	n.mu.Lock()
	l := n.link
	n.mu.Unlock()
	if l == nil {
		return ErrNotLinked
	}
	_, err := n.waysForAMove(ctx, l)
	return err
}

func (n *Node) MoveAccount(ctx context.Context, home, move string, account json.RawMessage) (string, error) {
	n.mu.Lock()
	l := n.link
	n.mu.Unlock()
	if l == nil || l.HomeID != home {
		return "", ErrNotLinked
	}
	ways, err := n.waysForAMove(ctx, l)
	if err != nil {
		return "", err
	}
	s := n.search(ctx, l.HomeID, ways)
	defer s.stop()
	r := s.next()
	if r == nil {
		err := s.failed(ways[0].address)
		if errors.Is(err, ErrMoveUnsafe) {
			return "", ErrMoveUnsafe
		}
		return "", markNotSent(err)
	}
	defer r.close()
	var reply struct {
		Account string `json:"account"`
	}
	if err := callWith(ctx, r.client, http.MethodPost, r.address+movesPath, l.Token, moveMessage{Move: move, Account: account}, &reply); err != nil {
		return "", err
	}
	if !wordy(strings.ReplaceAll(reply.Account, ".", "_"), 128) {
		return "", &HomeError{Code: "unexpected", Status: http.StatusOK,
			Message: fmt.Sprintf("%s did not answer as a pluxy home: its reply names account %q", r.address, cleanTo(reply.Account, maxName))}
	}
	return reply.Account, nil
}

func MoveRefused(err error) bool {
	if errors.Is(err, ErrNotLinked) || errors.Is(err, ErrMoveUnsafe) || NotSent(err) {
		return true
	}
	var he *HomeError
	if !errors.As(err, &he) {
		return false
	}
	switch he.Status {
	case http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound, http.StatusRequestEntityTooLarge:
		return true
	}
	return he.Shaped && he.Status >= 400 && he.Status < 500
}

func HomeDeclinedMove(err error) bool {
	var he *HomeError
	if !errors.As(err, &he) || !he.Shaped {
		return false
	}
	return he.Status == http.StatusConflict && he.Code == "conflict" || he.Status == http.StatusBadRequest && he.Code == "invalid_request"
}

func (n *Node) LeasesAgain() {
	n.mu.Lock()
	p := n.online
	n.mu.Unlock()
	if p == nil {
		return
	}
	go func() {
		if err := p.send(n.ctx, leasesAgain{Type: msgLeasesAgain}); err != nil {
			log.Printf("link: asking your home for the accounts it lends again: %v", err)
		}
	}()
}
