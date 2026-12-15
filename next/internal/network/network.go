package network

import (
	"context"
	"net/netip"
	"slices"
	"sync"

	"github.com/stdotwork/pluxy/next/management"
)

type Method interface {
	ID() string
	Label() string
	Status(ctx context.Context) management.NetworkMethod
	Encrypts(ctx context.Context, addr netip.Addr) bool
}

type Sharer interface {
	Method
	Share(ctx context.Context) error
	Unshare(ctx context.Context) error
}

type Refusal struct {
	Status  int
	Problem management.NetworkProblem
}

func (r *Refusal) Error() string { return r.Problem.Message }

type Methods []Method

func (ms Methods) Find(id string) (Method, bool) {
	for _, m := range ms {
		if m.ID() == id {
			return m, true
		}
	}
	return nil, false
}

func (ms Methods) Status(ctx context.Context) management.NetworkStatus {
	out := make([]management.NetworkMethod, len(ms))
	var wg sync.WaitGroup
	for i, m := range ms {
		wg.Go(func() { out[i] = StatusOf(ctx, m) })
	}
	wg.Wait()
	return management.NetworkStatus{Methods: out}
}

func StatusOf(ctx context.Context, m Method) management.NetworkMethod {
	s := m.Status(ctx)
	s.ID, s.Label = m.ID(), m.Label()
	if s.Notes == nil {
		s.Notes = []management.NetworkProblem{}
	}
	if s.Addresses == nil {
		s.Addresses = []management.NetworkAddress{}
	}
	if s.Peers == nil {
		s.Peers = []management.NetworkPeer{}
	}
	return s
}

func kindRank(kind string) int {
	switch kind {
	case management.AddressTailnet:
		return 0
	case management.AddressHome:
		return 1
	}
	return 2
}

func ForDevices(st management.NetworkStatus) management.HomeAddresses {
	var ordered []management.NetworkAddress
	var local *management.NetworkMethod
	for i, m := range st.Methods {
		if m.ID == management.NetworkLocal {
			local = &st.Methods[i]
			continue
		}
		ordered = append(ordered, m.Addresses...)
	}
	if local != nil {
		ordered = append(ordered, local.Addresses...)
	}
	slices.SortStableFunc(ordered, func(a, b management.NetworkAddress) int { return kindRank(a.Kind) - kindRank(b.Kind) })
	out := management.HomeAddresses{Addresses: []management.HomeAddress{}}
	seen := map[string]bool{}
	for _, a := range ordered {
		if !seen[a.URL] {
			seen[a.URL] = true
			out.Addresses = append(out.Addresses, management.HomeAddress(a))
		}
	}
	out.Reachable = len(out.Addresses) > 0
	if !out.Reachable {
		out.Why = management.WhyNoAddress
		if local != nil && local.Problem != nil {
			out.Why = local.Problem.Code
		}
	}
	return out
}
