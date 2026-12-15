package link

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/netip"
	"net/url"

	"github.com/stdotwork/pluxy/next/internal/manage/respond"
	"github.com/stdotwork/pluxy/next/internal/thismachine"
)

const (
	movesPath      = Prefix + "moves"
	msgLeasesAgain = "leases.again"
)

var ErrMoveUnsafe = errors.New("a sign-in's refresh token goes only over https, or to this computer or a tailnet's address, as a plain http address on another network would send it in clear: give the home's https:// address")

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

func MoveSafe(address string) bool {
	u, err := url.Parse(address)
	if err != nil {
		return false
	}
	switch u.Scheme {
	case "https":
		return true
	case "http":
	default:
		return false
	}
	if thismachine.IsLoopback(u.Hostname()) {
		return true
	}
	ip, err := netip.ParseAddr(u.Hostname())
	if err != nil {
		return false
	}
	ip = ip.Unmap()
	return tailnetV4.Contains(ip) || tailnetV6.Contains(ip)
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

func (n *Node) MoveAccount(ctx context.Context, id, move string, account json.RawMessage) (string, error) {
	n.mu.Lock()
	l := n.link
	n.mu.Unlock()
	if l == nil {
		return "", ErrNotLinked
	}
	if !MoveSafe(l.Address) {
		return "", ErrMoveUnsafe
	}
	var reply struct {
		Account string `json:"account"`
	}
	if err := call(ctx, http.MethodPost, l.Address+movesPath, l.Token, moveMessage{Move: move, Account: account}, &reply); err != nil {
		return "", err
	}
	if reply.Account != id {
		return "", &HomeError{Code: "unexpected", Status: http.StatusOK,
			Message: fmt.Sprintf("%s did not answer as a pluxy home: its reply names account %q, not %q", l.Address, cleanTo(reply.Account, maxName), id)}
	}
	return reply.Account, nil
}

func MoveRefused(err error) bool {
	if errors.Is(err, ErrNotLinked) || errors.Is(err, ErrMoveUnsafe) {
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
			log.Printf("link: asking the home for the accounts it lends again: %v", err)
		}
	}()
}
