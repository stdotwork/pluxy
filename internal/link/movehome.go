package link

import (
	"context"
	"log"

	"github.com/stdotwork/pluxy/management"
)

func (n *Node) LookAtCode(ctx context.Context, text string) (home management.LinkHome, safe bool, err error) {
	code, err := parseJoinCode(text)
	if err != nil {
		return home, false, err
	}
	if code.home == n.self.CoreID {
		return home, false, &HomeError{Code: "conflict", Message: "this pluxy made that join code: make one on the computer that is to be your home"}
	}
	s := n.search(ctx, code.home, n.waysOf(code))
	defer s.stop()
	for r := s.next(); r != nil; r = s.next() {
		defer r.close()
		if home.CoreID == "" {
			home = management.LinkHome{CoreID: code.home, Name: r.name, Address: r.address}
		}
		if n.MoveSafe(ctx, r.address) == nil {
			return home, true, nil
		}
	}
	if home.CoreID == "" {
		return home, false, n.diagnosed(code.addresses, s.errs, s.noneReached())
	}
	return home, false, nil
}

func (n *Node) JoinAsOldHome(ctx context.Context, text string) (management.LinkStatus, error) {
	return n.join(ctx, text, n.self.Name, "")
}

func (h *Home) MovedTo(name string) ([]string, error) {
	h.Close()
	h.mu.Lock()
	for _, c := range h.conns {
		c.movedTo = name
	}
	h.mu.Unlock()
	l, err := h.List()
	if err != nil {
		return nil, err
	}
	unlinked := []string{}
	for _, d := range l.Devices {
		if _, err := h.Remove(d.ID); err != nil {
			return unlinked, err
		}
		unlinked = append(unlinked, d.Name)
	}
	log.Printf("link: your home moved to %s, and this pluxy let go of %d devices", name, len(unlinked))
	return unlinked, nil
}
