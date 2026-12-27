package link

import (
	"context"
	"encoding/json"
	"slices"
	"time"

	"github.com/stdotwork/pluxy/management"
)

const (
	msgComputers     = "computers"
	msgComputersAsk  = "computers.ask"
	computersEvery   = time.Second
	computersWithin  = 5 * time.Second
	maxComputers     = 200
	maxComputerUses  = 40
	maxComputerHours = 7 * 24
)

type computersMessage struct {
	Type string `json:"type"`
	management.HomeComputers
}

type computersAsk struct {
	done    chan struct{}
	retryAt time.Time
	waiters int
	reply   management.HomeComputers
}

type computersAnswer struct {
	home  string
	reply management.HomeComputers
	got   time.Time
}

func (h *Home) OnComputersAsk(f func() management.HomeComputers) {
	h.computersMu.Lock()
	defer h.computersMu.Unlock()
	h.onComputersAsk = f
	h.mapAt = time.Time{}
}

func (h *Home) mapFor(device string) management.HomeComputers {
	h.computersMu.Lock()
	defer h.computersMu.Unlock()
	if h.onComputersAsk == nil {
		return management.HomeComputers{Computers: []management.HomeComputer{}}
	}
	if time.Since(h.mapAt) >= computersEvery {
		h.sharedMap = boundComputers(h.onComputersAsk())
		h.mapAt = time.Now()
	}
	out := h.sharedMap
	out.Computers = slices.DeleteFunc(slices.Clone(out.Computers), func(c management.HomeComputer) bool { return c.ID == device })
	return out
}

func (h *Home) tellComputers(ctx context.Context, c *homeConn, device string) error {
	h.mu.Lock()
	now := time.Now()
	tooSoon := now.Sub(c.toldComputers) < computersEvery/2
	if !tooSoon {
		c.toldComputers = now
	}
	h.mu.Unlock()
	limit, linked := h.LimitOf(device)
	if !linked || tooSoon {
		return nil
	}
	out := management.HomeComputers{Computers: []management.HomeComputer{}, Why: management.HomeComputersLimited}
	if limit == nil {
		snapshot := h.mapFor(device)
		if latest, stillLinked := h.LimitOf(device); stillLinked && latest == nil {
			out = snapshot
		}
	}
	return c.send(ctx, computersMessage{Type: msgComputers, HomeComputers: out})
}

func boundComputers(in management.HomeComputers) management.HomeComputers {
	out := management.HomeComputers{Since: in.Since.UTC(), Hours: min(max(in.Hours, 0), maxComputerHours), Computers: []management.HomeComputer{}}
	if in.Why == management.HomeComputersLimited {
		out.Why = in.Why
		return out
	}
	for _, c := range in.Computers {
		if !ValidCoreID(c.ID) || clean(c.Name) == "" {
			continue
		}
		if len(out.Computers) == maxComputers {
			break
		}
		c.Name, c.OS, c.Version = clean(c.Name), clean(c.OS), clean(c.Version)
		t := management.ComputerTraffic{Computer: c.ID, Requests: max(c.Traffic.Requests, 0), Hourly: slices.Clone(c.Traffic.Hourly[:min(len(c.Traffic.Hourly), out.Hours)]),
			Uses: []management.ComputerUse{}, Running: []management.ComputerRequest{}}
		for _, u := range c.Traffic.Uses {
			u = management.ComputerUse{Provider: cleanTo(u.Provider, maxStatusField), Label: cleanTo(u.Label, maxStatusField), Requests: max(u.Requests, 0), Failed: max(u.Failed, 0)}
			same := slices.IndexFunc(t.Uses, func(o management.ComputerUse) bool { return o.Provider == u.Provider && o.Label == u.Label })
			switch {
			case same >= 0:
				t.Uses[same].Requests += u.Requests
				t.Uses[same].Failed += u.Failed
			case len(t.Uses) < maxComputerUses:
				t.Uses = append(t.Uses, u)
			}
		}
		for _, r := range boundRunning(c.Traffic.Running) {
			t.Running = append(t.Running, management.ComputerRequest{ID: r.ID, StartedAt: r.StartedAt, Provider: r.Provider, Label: r.Label})
		}
		c.Traffic = t
		out.Computers = append(out.Computers, c)
	}
	return out
}

func (n *Node) tookComputers(l *homeLink, m computersMessage) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.link != l {
		return
	}
	n.computers = computersAnswer{home: l.HomeID, reply: boundComputers(m.HomeComputers), got: n.now()}
	n.computers.reply.At = n.computers.got.UTC()
	if n.computersAsk != nil {
		n.computersAsk.reply = n.computers.reply
		n.finishComputers()
	}
}

func (n *Node) finishComputers() {
	if n.computersAsk != nil {
		close(n.computersAsk.done)
		n.computersAsk = nil
	}
}

func (n *Node) Computers(ctx context.Context) (management.HomeComputers, error) {
	n.mu.Lock()
	if n.link == nil {
		n.mu.Unlock()
		return management.HomeComputers{}, ErrNotLinked
	}
	p, last := n.online, n.computers
	if last.home != n.link.HomeID {
		last = computersAnswer{reply: management.HomeComputers{Computers: []management.HomeComputer{}}}
	}
	if p == nil {
		n.mu.Unlock()
		last.reply.Why = management.HomeComputersAway
		return last.reply, nil
	}
	if !p.tellsComputers {
		n.mu.Unlock()
		return management.HomeComputers{Computers: []management.HomeComputer{}, Why: management.HomeComputersOlder}, nil
	}
	if age := n.now().Sub(last.got); age >= 0 && age < computersEvery {
		n.mu.Unlock()
		return last.reply, nil
	}
	last.reply.Why = management.HomeComputersAway
	if ctx.Err() != nil {
		n.mu.Unlock()
		return last.reply, nil
	}
	ask := n.computersAsk
	if ask == nil {
		ask = &computersAsk{done: make(chan struct{}), reply: last.reply}
		n.computersAsk = ask
	}
	ask.waiters++
	if !p.computersQueued && !time.Now().Before(ask.retryAt) {
		p.computersQueued = true
		go n.sendComputersAsk(p)
	}
	n.mu.Unlock()

	ctx, cancel := context.WithTimeout(ctx, computersWithin)
	defer cancel()
	select {
	case <-ask.done:
		return ask.reply, nil
	case <-ctx.Done():
		n.mu.Lock()
		ask.waiters--
		if ask.waiters == 0 && n.computersAsk == ask {
			n.finishComputers()
		}
		n.mu.Unlock()
		return last.reply, nil
	}
}

func (n *Node) sendComputersAsk(p *peer) {
	p.writeMu.Lock()
	defer p.writeMu.Unlock()

	n.mu.Lock()
	p.computersQueued = false
	ask := n.computersAsk
	if n.online != p || ask == nil {
		n.mu.Unlock()
		return
	}
	ask.retryAt = time.Now().Add(computersWithin)
	ctx, cancel := context.WithDeadline(n.ctx, ask.retryAt)
	n.mu.Unlock()
	defer cancel()

	if err := p.sendLocked(ctx, message{Type: msgComputersAsk}); err != nil {
		n.mu.Lock()
		if n.computersAsk == ask {
			n.finishComputers()
		}
		n.mu.Unlock()
	}
}

func onComputersAsk(h *Home, c *homeConn, device string) handler {
	return func(ctx context.Context, _ json.RawMessage) error { return h.tellComputers(ctx, c, device) }
}
