package tailscale

import (
	"context"
	"encoding/json"
	"net/netip"
	"slices"
	"sync"
	"time"

	"github.com/stdotwork/pluxy/internal/keptfile"
	"github.com/stdotwork/pluxy/internal/network"
	"github.com/stdotwork/pluxy/management"
)

var (
	readLimit              = 10 * time.Second
	seesDevicesBehindServe = servedByRoot
)

type Method struct {
	getenv    func(string) string
	listen    func() (string, bool)
	dualStack bool
	file      *keptfile.File
	logf      func(string, ...any)
	ended     func()
	limit     time.Duration

	mu     sync.Mutex
	flight *flight
	last   reading
	lastAt time.Time

	change  sync.Mutex
	shareMu sync.Mutex
	current management.NetworkShare
	wake    chan struct{}
}

type Options struct {
	Getenv     func(string) string
	Listen     func() (listen string, tls bool)
	DualStack  bool
	ShareFile  string
	Logf       func(string, ...any)
	ShareEnded func()
}

type flight struct {
	done     chan struct{}
	deadline time.Time
	program  string
	got      reading
}

func NewMethod(o Options) *Method {
	m := &Method{getenv: o.Getenv, listen: o.Listen, dualStack: o.DualStack, file: keptfile.New(o.ShareFile, "sharing on the tailnet", "pluxy does not know whether it shared itself", checkRecord), logf: o.Logf, ended: o.ShareEnded, limit: readLimit, wake: make(chan struct{}, 1)}
	if m.logf == nil {
		m.logf = func(string, ...any) {}
	}
	if m.ended == nil {
		m.ended = func() {}
	}
	m.current = management.NetworkShare{State: management.ShareOff}
	if r, ok := m.load(); ok && !r.Off {
		if r.Next != nil {
			m.current = shareOf(r, management.ShareTrouble, &Problem{Code: management.TailscaleProblemFailed,
				Message: "pluxy has not finished moving the share.", Fix: "wait for pluxy to check both routes or run pluxy network share tailscale again"})
		} else {
			m.current = shareOf(r, management.ShareOn, nil)
		}
	}
	return m
}

func (*Method) ID() string { return management.NetworkTailscale }

func (*Method) Label() string { return "Tailscale" }

func (*Method) Direct() bool { return false }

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
			m.last, m.lastAt = got, time.Now()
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
	return troubled(program, noAnswer(m.seconds(), program))
}

func (m *Method) readRecent(ctx context.Context, within time.Duration) reading {
	m.mu.Lock()
	if !m.lastAt.IsZero() && time.Since(m.lastAt) < within {
		r := m.last
		m.mu.Unlock()
		return r
	}
	m.mu.Unlock()
	return m.read(ctx)
}

func (m *Method) readWith(ctx context.Context, c CLI, err error) reading {
	if err != nil {
		return troubled("", notInstalled(err))
	}
	return c.read(ctx, m.seconds())
}

func (m *Method) seconds() int { return int(m.limit.Seconds()) }

func (m *Method) Status(ctx context.Context) management.NetworkMethod {
	return m.statusOf(m.read(ctx))
}

func (m *Method) RecentStatus(ctx context.Context, within time.Duration) management.NetworkMethod {
	return m.statusOf(m.readRecent(ctx, within))
}

func (m *Method) statusOf(r reading) management.NetworkMethod {
	detail, _ := json.Marshal(r.detail)
	share := m.currentShare()
	s := management.NetworkMethod{State: r.state, Problem: r.problem, Notes: slices.Clone(r.notes), Addresses: m.addresses(r), Share: &share, Detail: detail}
	if r.state == management.TailscaleRunning && !r.tun {
		listen, tls := m.listen()
		s.Notes = append(s.Notes, userspaceNetworking(listen, handsOverTo(listen, tls, m.dualStack)))
	}
	if share.State == management.ShareOn && share.URL != "" && r.state == management.TailscaleRunning {
		s.Addresses = append([]management.NetworkAddress{{URL: share.URL, Kind: management.AddressTailnet}}, s.Addresses...)
		if r.devicesAtLoopback {
			s.Notes = append(s.Notes, devicesAtLoopback())
		}
	}
	for _, p := range r.peers {
		addrs := []string{}
		if p.DNSName != "" && r.detail.MagicDNS {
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
	if !r.tun && handsOverTo(listen, tls, m.dualStack) {
		listen = handedOverListen(listen)
	}
	var dns string
	if r.detail.MagicDNS {
		dns = self.DNSName
	}
	return network.ReachedAt(listen, tls, m.dualStack, parseIPs(self.IPs), dns)
}

func (m *Method) Encrypts(ctx context.Context, addr netip.Addr) bool {
	return m.EncryptsWithin(ctx, addr, network.EncryptsFresh)
}

func (m *Method) EncryptsWithin(ctx context.Context, addr netip.Addr, within time.Duration) bool {
	r := m.readRecent(ctx, within)
	if r.state != management.TailscaleRunning || !r.tun || !addr.IsValid() {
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
