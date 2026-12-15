package tailscale

import (
	"context"
	"encoding/json"
	"net/netip"
	"sync"
	"time"

	"github.com/stdotwork/pluxy/next/internal/network"
	"github.com/stdotwork/pluxy/next/management"
)

var readLimit = 10 * time.Second

type Method struct {
	getenv    func(string) string
	listen    func() (string, bool)
	forward   func() (string, bool)
	dualStack bool
	shareFile string
	logf      func(string, ...any)
	limit     time.Duration

	mu     sync.Mutex
	flight *flight

	change  sync.Mutex
	shareMu sync.Mutex
	current management.NetworkShare
	wake    chan struct{}
}

type Options struct {
	Getenv    func(string) string
	Listen    func() (listen string, tls bool)
	Forward   func() (listen string, tls bool)
	DualStack bool
	ShareFile string
	Logf      func(string, ...any)
}

type flight struct {
	done     chan struct{}
	deadline time.Time
	program  string
	got      reading
}

func NewMethod(o Options) *Method {
	m := &Method{getenv: o.Getenv, listen: o.Listen, forward: o.Forward, dualStack: o.DualStack, shareFile: o.ShareFile, logf: o.Logf, limit: readLimit, wake: make(chan struct{}, 1)}
	if m.logf == nil {
		m.logf = func(string, ...any) {}
	}
	if m.forward == nil {
		m.forward = m.listen
	}
	m.current = management.NetworkShare{State: management.ShareOff}
	if r, ok := m.load(); ok && !r.Off {
		m.current = shareOf(r, management.ShareOn, nil)
	}
	return m
}

func (*Method) ID() string { return management.NetworkTailscale }

func (*Method) Label() string { return "Tailscale" }

func (m *Method) read(ctx context.Context) reading {
	m.mu.Lock()
	f := m.flight
	if f == nil {
		f = &flight{done: make(chan struct{}), deadline: time.Now().Add(m.limit)}
		m.flight = f
		rctx, cancel := context.WithDeadline(context.WithoutCancel(ctx), f.deadline)
		go func() {
			defer cancel()
			c, findErr := Find(m.getenv)
			m.mu.Lock()
			f.program = c.Program
			m.mu.Unlock()
			got := m.readWith(rctx, c, findErr)
			m.mu.Lock()
			f.got = got
			m.flight = nil
			m.mu.Unlock()
			close(f.done)
		}()
	}
	m.mu.Unlock()
	late := time.NewTimer(time.Until(f.deadline))
	defer late.Stop()
	select {
	case <-f.done:
		return f.got
	case <-late.C:
	case <-ctx.Done():
	}
	m.mu.Lock()
	program := f.program
	m.mu.Unlock()
	return troubled(program, noAnswer(m.seconds()))
}

func (m *Method) readWith(ctx context.Context, c CLI, err error) reading {
	if err != nil {
		return troubled("", notInstalled(err))
	}
	return c.read(ctx, m.seconds())
}

func (m *Method) seconds() int { return int(m.limit.Seconds()) }

func (m *Method) Status(ctx context.Context) management.NetworkMethod {
	r := m.read(ctx)
	detail, _ := json.Marshal(r.detail)
	share := m.currentShare()
	s := management.NetworkMethod{State: r.state, Problem: r.problem, Notes: r.notes, Addresses: m.addresses(r), Share: &share, Detail: detail}
	if share.State == management.ShareOn && share.URL != "" {
		s.Addresses = append([]management.NetworkAddress{{URL: share.URL, Kind: management.AddressTailnet}}, s.Addresses...)
	}
	for _, p := range r.peers {
		addrs := []string{}
		if p.DNSName != "" {
			addrs = append(addrs, p.DNSName)
		}
		s.Peers = append(s.Peers, management.NetworkPeer{Name: p.Name, Addresses: append(addrs, p.IPs...), Online: p.Online, OS: p.OS})
	}
	return s
}

func (m *Method) addresses(r reading) []management.NetworkAddress {
	self := r.detail.Self
	if r.state != management.TailscaleRunning || self == nil {
		return nil
	}
	listen, tls := m.listen()
	var dns string
	if r.detail.MagicDNS {
		dns = self.DNSName
	}
	return network.ReachedAt(listen, tls, m.dualStack, parseIPs(self.IPs), dns)
}

func (m *Method) Encrypts(ctx context.Context, addr netip.Addr) bool {
	r := m.read(ctx)
	if r.state != management.TailscaleRunning || !addr.IsValid() {
		return false
	}
	addr = addr.Unmap()
	nodes := r.peers
	if r.detail.Self != nil {
		nodes = append(nodes[:len(nodes):len(nodes)], *r.detail.Self)
	}
	for _, n := range nodes {
		for _, ip := range parseIPs(n.IPs) {
			if ip == addr {
				return true
			}
		}
	}
	return false
}

func parseIPs(ips []string) []netip.Addr {
	var out []netip.Addr
	for _, s := range ips {
		if a, err := netip.ParseAddr(s); err == nil {
			out = append(out, a.Unmap())
		}
	}
	return out
}
