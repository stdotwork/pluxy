package link

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/stdotwork/pluxy/management"
	"github.com/stdotwork/pluxy/sdk/wirecase"
)

const reachWithin = 15 * time.Second

type route struct {
	address string
	client  *http.Client
	plainTo atomic.Pointer[netip.Addr]
}

func (n *Node) routeTo(address string, plain func(context.Context, netip.Addr) bool, refused error) *route {
	r := &route{address: address}
	if !wirecase.HasScheme(address, "http") {
		r.client = &http.Client{Transport: tlsClient.Transport.(*http.Transport).Clone(), CheckRedirect: tlsClient.CheckRedirect}
		return r
	}
	r.client = newPlainClient(func(ctx context.Context, network, address string) (net.Conn, error) {
		c, a, err := n.dialAllowed(ctx, plain, refused, network, sameMachine(r.plainTo.Load(), address))
		if err == nil {
			r.plainTo.Store(&a)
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

type anotherPluxyError struct{ address, name string }

func (e *anotherPluxyError) Error() string {
	return fmt.Sprintf("the address %s now answers as another pluxy (%s), not the home this one linked to", e.address, e.name)
}

func (r *route) meet(ctx context.Context, homeID string) error {
	var d management.Descriptor
	err := callWith(ctx, r.client, http.MethodGet, r.address+WellKnown, "", nil, &d)
	var he *HomeError
	switch {
	case errors.Is(err, errPlainRefused):
		return errPlainRefused
	case errors.As(err, &he):
		return homeUnreachable(err)
	case err != nil:
		return err
	case !ValidCoreID(d.CoreID):
		return homeUnreachable(fmt.Errorf("%s did not answer as a pluxy home", r.address))
	case d.CoreID != homeID:
		return &anotherPluxyError{address: r.address, name: cmpOr(clean(d.Name), d.CoreID)}
	}
	return nil
}

func (n *Node) reach(ctx context.Context, l *homeLink, plain func(context.Context, netip.Addr) bool, refused error) (*route, error) {
	ctx, cancel := context.WithTimeout(ctx, reachWithin)
	defer cancel()
	r := n.routeTo(l.Address, plain, refused)
	if err := r.meet(ctx, l.HomeID); err != nil {
		r.close()
		return nil, err
	}
	return r, nil
}

type unreachableError struct{ cause error }

func (e *unreachableError) Error() string { return homeUnreachable(e.cause).Error() }

func (e *unreachableError) Unwrap() []error { return []error{ErrUnreachable, e.cause} }

func connectError(err error) error {
	switch {
	case errors.Is(err, errPlainRefused):
		return errPlainRefused
	case errors.Is(err, syscall.ECONNREFUSED):
		return errHomeRefused
	case errors.Is(err, ErrUnreachable):
		return err
	}
	if another := (*anotherPluxyError)(nil); errors.As(err, &another) {
		return err
	}
	return homeUnreachable(err)
}
