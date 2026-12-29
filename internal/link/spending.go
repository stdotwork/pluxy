package link

import (
	"context"
	"time"
)

const msgSpend = "spend.reserve"
const msgSpendAnswer = "spend.answer"

type SpendRequest struct {
	Type    string  `json:"type"`
	ID      string  `json:"id"`
	Account string  `json:"account,omitempty"`
	Key     string  `json:"key,omitempty"`
	USD     float64 `json:"usd,omitempty"`
	Cancel  bool    `json:"cancel,omitempty"`
}

type spendAnswer struct {
	Type    string `json:"type"`
	ID      string `json:"id"`
	Allowed bool   `json:"allowed"`
}

func (h *Home) OnSpend(f func(string, SpendRequest) bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.onSpend = f
}

func (h *Home) answerSpend(ctx context.Context, c *homeConn, device string, m SpendRequest) error {
	h.mu.Lock()
	f := h.onSpend
	h.mu.Unlock()
	allowed := f != nil && len(m.ID) > 0 && len(m.ID) <= 64 && f(device, m)
	if m.Cancel {
		return nil
	}
	return c.send(ctx, spendAnswer{msgSpendAnswer, m.ID, allowed})
}

func (n *Node) ReserveSpend(ctx context.Context, generation uint64, r SpendRequest) bool {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	n.mu.Lock()
	p := n.online
	if p == nil || !p.spend || generation != n.LinkGeneration() {
		n.mu.Unlock()
		return false
	}
	ch := make(chan bool, 1)
	if n.spendReplies == nil {
		n.spendReplies = map[string]chan bool{}
	}
	if !r.Cancel {
		n.spendReplies[r.ID] = ch
	}
	n.mu.Unlock()
	defer func() { n.mu.Lock(); delete(n.spendReplies, r.ID); n.mu.Unlock() }()
	r.Type = msgSpend
	if p.send(ctx, r) != nil {
		return false
	}
	if r.Cancel {
		return true
	}
	select {
	case ok := <-ch:
		return ok
	case <-ctx.Done():
		return false
	}
}

func (n *Node) spendAnswer(p *peer, m spendAnswer) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.online == p {
		select {
		case n.spendReplies[m.ID] <- m.Allowed:
		default:
		}
	}
}
