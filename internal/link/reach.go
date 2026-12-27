package link

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"sync/atomic"
	"time"

	"github.com/stdotwork/pluxy/management"
	"github.com/stdotwork/pluxy/sdk/wirecase"
)

const (
	reachWithin = 15 * time.Second
	graceFor    = 300 * time.Millisecond
)

type way struct {
	address string
	plain   func(context.Context, netip.Addr) bool
	refused error
}

type route struct {
	way
	client *http.Client
	dialed atomic.Pointer[netip.Addr]
	name   string
}

func (n *Node) routeTo(w way) *route {
	r := &route{way: w}
	if !wirecase.HasScheme(w.address, "http") {
		r.plain = nil
		t := tlsClient.Transport.(*http.Transport).Clone()
		dial := t.DialContext
		t.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
			c, err := dial(ctx, network, sameMachine(r.dialed.Load(), address))
			if err == nil {
				if to, ok := c.RemoteAddr().(*net.TCPAddr); ok {
					a := to.AddrPort().Addr().Unmap()
					r.dialed.Store(&a)
				}
			}
			return c, err
		}
		r.client = &http.Client{Transport: t, CheckRedirect: tlsClient.CheckRedirect}
		return r
	}
	r.client = newPlainClient(func(ctx context.Context, network, address string) (net.Conn, error) {
		c, a, err := n.dialAllowed(ctx, w.plain, w.refused, network, sameMachine(r.dialed.Load(), address))
		if err == nil {
			r.dialed.Store(&a)
		}
		return c, err
	})
	r.client.Transport.(*http.Transport).DisableKeepAlives = false
	return r
}

func sameMachine(met *netip.Addr, address string) string {
	_, port, err := net.SplitHostPort(address)
	if met == nil || err != nil {
		return address
	}
	return net.JoinHostPort(met.String(), port)
}

func (r *route) close() { r.client.CloseIdleConnections() }

func (r *route) allowedStill(ctx context.Context) bool {
	a := r.dialed.Load()
	return r.plain == nil || a == nil || r.plain(ctx, *a)
}

type anotherPluxyError struct{ address, name string }

func (e *anotherPluxyError) Error() string {
	return fmt.Sprintf("the address %s now answers as another pluxy (%s), not your home this one linked to", e.address, e.name)
}

func (r *route) meet(ctx context.Context, homeID string) error {
	var d management.Descriptor
	err := callWith(ctx, r.client, http.MethodGet, r.address+WellKnown, "", nil, &d)
	var he *HomeError
	switch {
	case r.refused != nil && errors.Is(err, r.refused):
		return r.refused
	case errors.As(err, &he):
		return homeUnreachable(err)
	case err != nil:
		return err
	case !ValidCoreID(d.CoreID):
		return homeUnreachable(fmt.Errorf("%s did not answer as a pluxy home", r.address))
	case d.CoreID != homeID:
		return &anotherPluxyError{address: r.address, name: cmpOr(clean(d.Name), d.CoreID)}
	}
	r.name = clean(d.Name)
	return nil
}

type met struct {
	i     int
	route *route
	err   error
}

type search struct {
	ways    []way
	cancel  context.CancelFunc
	answers chan met
	pending map[int]bool
	ready   map[int]*route
	errs    map[string]error
	grace   <-chan time.Time
	over    bool
}

func (n *Node) search(ctx context.Context, homeID string, ways []way) *search {
	ctx, cancel := context.WithTimeout(ctx, reachWithin)
	s := &search{ways: ways, cancel: cancel, answers: make(chan met, len(ways)), pending: map[int]bool{}, ready: map[int]*route{}, errs: map[string]error{}}
	for i, w := range ways {
		s.pending[i] = true
		go func() {
			r := n.routeTo(w)
			err := r.meet(ctx, homeID)
			if err != nil {
				r.close()
			}
			s.answers <- met{i, r, err}
		}()
	}
	return s
}

func (s *search) next() *route { return s.nextPreferring("") }

func (s *search) nextPreferring(address string) *route {
	preferred := -1
	if address != "" {
		preferred = slices.IndexFunc(s.ways, func(w way) bool { return w.address == address })
	}
	for {
		if r := s.ready[preferred]; r != nil {
			delete(s.ready, preferred)
			return r
		}
		best, better := -1, false
		for i := range s.ways {
			if s.ready[i] != nil {
				best = i
				break
			}
			better = better || s.pending[i]
		}
		switch {
		case best >= 0 && !s.pending[preferred] && (!better || s.over):
			r := s.ready[best]
			delete(s.ready, best)
			return r
		case best < 0 && len(s.pending) == 0:
			return nil
		}
		select {
		case m := <-s.answers:
			delete(s.pending, m.i)
			if m.err != nil {
				s.errs[m.route.address] = m.err
				continue
			}
			s.ready[m.i] = m.route
			if s.grace == nil {
				s.grace = time.After(graceFor)
			}
		case <-s.grace:
			s.over = true
		}
	}
}

func (s *search) stop() {
	s.cancel()
	for _, r := range s.ready {
		r.close()
	}
	late := len(s.pending)
	s.ready, s.pending = nil, nil
	go func() {
		for range late {
			if m := <-s.answers; m.err == nil {
				m.route.close()
			}
		}
	}()
}

func (s *search) failed(first string) error {
	err := s.errs[first]
	for _, w := range s.ways {
		if err == nil {
			err = s.errs[w.address]
		}
	}
	if len(s.ways) > 1 {
		return fmt.Errorf("this pluxy knows %d addresses of its home and none worked (pluxy link status lists them); at the one it used last: %w", len(s.ways), err)
	}
	return err
}

type unreachableError struct {
	cause     error
	code, why string
}

func (e *unreachableError) Error() string {
	if e.why != "" {
		return e.why
	}
	return homeUnreachable(e.cause).Error()
}

func (e *unreachableError) Unwrap() []error { return []error{ErrUnreachable, e.cause} }

func connectError(err error) error {
	switch another := (*anotherPluxyError)(nil); {
	case refused(err):
		return errHomeRefused
	case errors.Is(err, errPlainRefused), errors.Is(err, errWeaker), errors.Is(err, ErrUnreachable), errors.As(err, &another):
		return err
	}
	return homeUnreachable(err)
}
