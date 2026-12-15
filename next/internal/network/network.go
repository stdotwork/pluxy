package network

import (
	"context"
	"net/netip"
	"sync"

	"github.com/stdotwork/pluxy/next/management"
)

type Method interface {
	ID() string
	Label() string
	Status(ctx context.Context) management.NetworkMethod
	Encrypts(ctx context.Context, addr netip.Addr) bool
}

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
