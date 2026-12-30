package link

import (
	"context"
	"log"
	"slices"
	"time"

	"github.com/stdotwork/pluxy/management"
)

const (
	msgRunning   = "running"
	maxRunning   = 50
	runningEvery = time.Second
)

type runningMessage struct {
	Type     string                       `json:"type"`
	Requests []management.ComputerRequest `json:"requests"`
}

func boundRunning(in []management.ComputerRequest) []management.ComputerRequest {
	out := []management.ComputerRequest{}
	for _, r := range in {
		r = management.ComputerRequest{ID: cleanTo(r.ID, maxStatusField), StartedAt: r.StartedAt.UTC(), Model: cleanTo(r.Model, maxStatusField),
			Provider: cleanTo(r.Provider, maxStatusField), Account: cleanTo(r.Account, maxStatusField), KeyID: clean(r.KeyID), Label: cleanTo(r.Label, maxStatusField)}
		if r.ID != "" && len(out) < maxRunning {
			out = append(out, r)
		}
	}
	return out
}

func (n *Node) SetRunning(generation uint64, requests []management.ComputerRequest) {
	n.mu.Lock()
	if n.link == nil || generation != n.LinkGeneration() {
		n.mu.Unlock()
		return
	}
	n.running = boundRunning(requests)
	n.mu.Unlock()
	select {
	case n.runningOut <- struct{}{}:
	default:
	}
}

func (n *Node) sendRunning(ctx context.Context, p *peer) {
	var sent []management.ComputerRequest
	for {
		n.mu.Lock()
		if n.online != p {
			n.mu.Unlock()
			return
		}
		cur := n.running
		n.mu.Unlock()
		if !slices.Equal(cur, sent) {
			if err := p.send(ctx, runningMessage{Type: msgRunning, Requests: cur}); err != nil {
				log.Printf("link: telling your home which requests run here: %v", err)
				return
			}
			sent = cur
			select {
			case <-ctx.Done():
				return
			case <-time.After(runningEvery):
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-n.runningOut:
		}
	}
}

func (h *Home) OnRunning(f func(device string, requests []management.ComputerRequest)) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.onRunning = f
}

func (h *Home) takeRunning(c *homeConn, device string, m runningMessage) {
	requests := boundRunning(m.Requests)
	h.mu.Lock()
	if h.devices.index(device) < 0 || h.replacedLocked(device, c) {
		h.mu.Unlock()
		return
	}
	h.running[device] = requests
	f := h.onRunning
	h.mu.Unlock()
	if f != nil {
		f(device, requests)
	}
}

func (h *Home) Running() map[string][]management.ComputerRequest {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make(map[string][]management.ComputerRequest, len(h.running))
	for id := range h.conns {
		if r := h.running[id]; len(r) > 0 {
			out[id] = r
		}
	}
	return out
}
