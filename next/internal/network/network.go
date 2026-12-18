package network

import (
	"cmp"
	"context"
	"encoding/json"
	"net/netip"
	"slices"
	"sync"
	"time"

	"github.com/stdotwork/pluxy/next/internal/link"
	"github.com/stdotwork/pluxy/next/management"
)

type Method interface {
	ID() string
	Label() string
	Direct() bool
	Status(ctx context.Context) management.NetworkMethod
	Encrypts(ctx context.Context, addr netip.Addr) bool
}

type Sharer interface {
	Method
	Share(ctx context.Context, options json.RawMessage) error
	Unshare(ctx context.Context) error
	Shared() (Shared, bool)
}

type Shared struct {
	URL        string
	Adopted    bool
	OffCommand string
}

const EncryptsFresh = time.Second

type RecentEncrypter interface {
	EncryptsWithin(ctx context.Context, addr netip.Addr, within time.Duration) bool
}

type RecentStatuser interface {
	RecentStatus(ctx context.Context, within time.Duration) management.NetworkMethod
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

func (ms Methods) Encrypts(ctx context.Context, addr netip.Addr) bool {
	return slices.ContainsFunc(ms, func(m Method) bool { return m.Encrypts(ctx, addr) })
}

func (ms Methods) EncryptsWithin(ctx context.Context, addr netip.Addr, within time.Duration) bool {
	return slices.ContainsFunc(ms, func(m Method) bool {
		if r, ok := m.(RecentEncrypter); ok {
			return r.EncryptsWithin(ctx, addr, within)
		}
		return m.Encrypts(ctx, addr)
	})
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

func (ms Methods) recentStatus(ctx context.Context, within time.Duration) []management.NetworkMethod {
	out := make([]management.NetworkMethod, len(ms))
	var wg sync.WaitGroup
	for i, m := range ms {
		wg.Go(func() {
			if r, ok := m.(RecentStatuser); ok {
				out[i] = r.RecentStatus(ctx, within)
			} else {
				out[i] = m.Status(ctx)
			}
		})
	}
	wg.Wait()
	return out
}

func (ms Methods) ForDevices(ctx context.Context, within time.Duration) management.HomeAddresses {
	return ms.forDevices(ms.recentStatus(ctx, within))
}

func (ms Methods) forDevices(statuses []management.NetworkMethod) management.HomeAddresses {
	var shares, own, direct []management.NetworkAddress
	why := ""
	var userspace *management.NetworkProblem
	for i, m := range ms {
		s := statuses[i]
		for _, n := range s.Notes {
			if n.Code == management.TailscaleProblemUserspace && userspace == nil {
				userspace = &n
			}
		}
		if m.Direct() {
			direct = append(direct, s.Addresses...)
			if why == "" && s.Problem != nil {
				why = s.Problem.Code
			}
			continue
		}
		for _, a := range s.Addresses {
			if s.Share != nil && s.Share.State == management.ShareOn && a.URL == s.Share.URL {
				shares = append(shares, a)
			} else {
				own = append(own, a)
			}
		}
	}
	rest := append(own, direct...)
	slices.SortStableFunc(rest, func(a, b management.NetworkAddress) int { return link.KindRank(a.Kind) - link.KindRank(b.Kind) })
	out := management.HomeAddresses{Addresses: []management.HomeAddress{}}
	seen := map[string]bool{}
	for _, a := range append(shares, rest...) {
		if !seen[a.URL] {
			seen[a.URL] = true
			out.Addresses = append(out.Addresses, management.HomeAddress(a))
		}
	}
	out.Reachable = len(out.Addresses) > 0
	if !out.Reachable {
		out.Why = cmp.Or(why, management.WhyNoAddress)
		if out.Why == management.WhyNeedsHTTPS {
			out.Note = userspace
		}
	}
	return out
}
