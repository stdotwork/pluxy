package link

import (
	"context"
	"errors"

	"github.com/stdotwork/pluxy/management"
)

const (
	msgUpdate       = "core.update"
	msgUpdateStatus = "core.update.status"
)

var ErrUpdateUnavailable = errors.New("updates from this home are not available on that computer")

func (n *Node) OnUpdate(f func(func() bool)) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.onUpdate = f
}

func (n *Node) AllowUpdates(req management.UpdatePermission) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.link == nil || n.link.HomeID != req.HomeID {
		return ErrNotLinked
	}
	l := *n.link
	l.AllowUpdates = req.Allow
	if err := n.file.SaveJSON(l); err != nil {
		return err
	}
	n.link.AllowUpdates = req.Allow
	n.updateChanged()
	return nil
}

func (n *Node) updatesAllowed(l *homeLink) bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.link == l && l.AllowUpdates
}

func (n *Node) updateView() management.DeviceUpdate {
	u := n.update
	u.Allowed = n.link.AllowUpdates
	return u
}

func (n *Node) SetUpdate(state, latest string) {
	n.mu.Lock()
	defer n.mu.Unlock()
	next := management.DeviceUpdate{State: state, Latest: latest}
	if n.update != next {
		n.update = next
		n.updateChanged()
	}
}

func (n *Node) updateChanged() {
	select {
	case n.updateOut <- struct{}{}:
	default:
	}
	n.changed()
}

func canUpdate(u management.DeviceUpdate) bool {
	return u.Allowed && (u.State == "ready" || u.State == "failed" || u.State == "refused")
}

func (n *Node) requestUpdate(l *homeLink, p *peer) {
	n.mu.Lock()
	if n.link != l || n.online != p || n.onUpdate == nil || !canUpdate(n.updateView()) {
		n.mu.Unlock()
		return
	}
	f := n.onUpdate
	n.update.State = "checking"
	n.updateChanged()
	n.mu.Unlock()
	f(func() bool { return n.updatesAllowed(l) })
}

func (n *Node) sendUpdates(ctx context.Context, p *peer, l *homeLink) {
	var sent management.DeviceUpdate
	for {
		n.mu.Lock()
		if n.link != l || n.onUpdate == nil {
			n.mu.Unlock()
			return
		}
		u := n.updateView()
		n.mu.Unlock()
		if u != sent {
			if err := p.send(ctx, struct {
				Type string `json:"type"`
				management.DeviceUpdate
			}{msgUpdateStatus, u}); err != nil {
				return
			}
			sent = u
		}
		select {
		case <-ctx.Done():
			return
		case <-n.updateOut:
		}
	}
}

func (h *Home) takeUpdate(c *homeConn, device string, u management.DeviceUpdate) {
	u.State = clean(u.State)
	u.Latest = clean(u.Latest)
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.conns[device] != c || c.update != nil && *c.update == u {
		return
	}
	c.update = &u
	h.changed()
}

func (h *Home) AskToUpdate(ctx context.Context, id string) error {
	if h.devices.broken != nil {
		return h.devices.broken
	}
	h.mu.Lock()
	if h.devices.index(id) < 0 {
		h.mu.Unlock()
		return ErrNotFound
	}
	c := h.conns[id]
	able := c != nil && c.update != nil && canUpdate(*c.update)
	h.mu.Unlock()
	if c == nil {
		return ErrDeviceAway
	}
	if !able {
		return ErrUpdateUnavailable
	}
	if err := c.send(ctx, message{Type: msgUpdate}); err != nil {
		return ErrDeviceAway
	}
	return nil
}
