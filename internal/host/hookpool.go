package host

import (
	"context"
	"errors"
	"fmt"
	"net"
	"slices"
	"sync"
	"syscall"
	"time"

	"github.com/stdotwork/pluxy/internal/hooks"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

const HookMinor = 41

const (
	HookConnections = 32
	HookQueue       = 256
)

func ServesHooks(info protocol.Info) bool {
	return info.ProtocolMinor >= HookMinor && slices.Contains(info.Operations, protocol.OpHook)
}

func ServesRoutes(info protocol.Info) bool {
	return info.ProtocolMinor >= protocol.RouteMinor && slices.Contains(info.Operations, protocol.OpHook) &&
		slices.Contains(info.Operations, protocol.OpRoute)
}

type hookConn struct {
	conn net.Conn
}

func (c *hookConn) setCallDeadline(ctx context.Context, budget time.Duration) func() {
	_ = c.conn.SetDeadline(time.Now().Add(budget))
	expired := make(chan struct{})
	stop := context.AfterFunc(ctx, func() {
		_ = c.conn.SetDeadline(time.Unix(1, 0))
		close(expired)
	})
	return func() {
		if !stop() {
			<-expired
		}
		_ = c.conn.SetDeadline(time.Time{})
	}
}

func (c *hookConn) quiet() bool {
	sc, ok := c.conn.(syscall.Conn)
	if !ok {
		return true
	}
	rc, err := sc.SyscallConn()
	if err != nil {
		return false
	}
	quiet := false
	if err := rc.Control(func(fd uintptr) { quiet = socketQuiet(fd) }); err != nil {
		return false
	}
	return quiet
}

type unsent struct{ err error }

func (u unsent) Error() string { return u.err.Error() }

func (u unsent) Unwrap() error { return u.err }

type grant struct {
	c    *hookConn
	dial bool
}

type hookPool struct {
	ext     *Extension
	mu      sync.Mutex
	idle    []*hookConn
	open    int
	waiters []chan grant
	closed  bool
}

func newHookPool(e *Extension) *hookPool {
	return &hookPool{ext: e}
}

func (p *hookPool) warm() {
	p.mu.Lock()
	if p.closed || p.open > 0 {
		p.mu.Unlock()
		return
	}
	p.open++
	p.mu.Unlock()
	c, err := p.dial(time.Now().Add(time.Second))
	p.put(c, err == nil)
}

func (p *hookPool) dial(deadline time.Time) (*hookConn, error) {
	ctx, cancel := context.WithDeadline(context.Background(), deadline)
	defer cancel()
	conn, err := p.ext.connect(ctx)
	if err != nil {
		return nil, err
	}
	_ = conn.SetWriteDeadline(deadline)
	if err := protocol.WriteFrame(conn, protocol.Call{Type: protocol.TypeCall, ID: p.ext.nextID(), Op: protocol.OpHook}); err != nil {
		conn.Close()
		return nil, err
	}
	_ = conn.SetWriteDeadline(time.Time{})
	return &hookConn{conn: conn}, nil
}

func (p *hookPool) get(ctx context.Context, wait time.Duration) (*hookConn, *hooks.Error) {
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return nil, hooks.Errorf(hooks.Failed, "the program stopped")
	}
	if n := len(p.idle); n > 0 {
		c := p.idle[n-1]
		p.idle = p.idle[:n-1]
		p.mu.Unlock()
		return p.reuse(c, wait)
	}
	if p.open < HookConnections {
		p.open++
		p.mu.Unlock()
		return p.dialFor(time.Now().Add(wait))
	}
	if len(p.waiters) >= HookQueue {
		p.mu.Unlock()
		return nil, hooks.Errorf(hooks.Overloaded, "%d hook calls already wait for one of the package's %d connections", HookQueue, HookConnections)
	}
	ch := make(chan grant, 1)
	p.waiters = append(p.waiters, ch)
	p.mu.Unlock()
	t := time.NewTimer(wait)
	defer t.Stop()
	select {
	case g := <-ch:
		return p.take(g, wait)
	case <-t.C:
	case <-ctx.Done():
	}
	p.mu.Lock()
	if i := slices.Index(p.waiters, ch); i >= 0 {
		p.waiters = slices.Delete(p.waiters, i, i+1)
		p.mu.Unlock()
		if ctx.Err() != nil {
			return nil, hooks.Errorf(hooks.Failed, "the request ended")
		}
		return nil, hooks.Errorf(hooks.Overloaded, "no connection to the program came free within %v", wait)
	}
	p.mu.Unlock()
	g := <-ch
	c, err := p.take(g, wait)
	if err == nil {
		p.put(c, true)
	}
	if ctx.Err() != nil {
		return nil, hooks.Errorf(hooks.Failed, "the request ended")
	}
	return nil, hooks.Errorf(hooks.Overloaded, "no connection to the program came free within %v", wait)
}

func (p *hookPool) take(g grant, wait time.Duration) (*hookConn, *hooks.Error) {
	if g.c != nil {
		return p.reuse(g.c, wait)
	}
	if !g.dial {
		return nil, hooks.Errorf(hooks.Failed, "the program stopped")
	}
	return p.dialFor(time.Now().Add(wait))
}

func (p *hookPool) reuse(c *hookConn, wait time.Duration) (*hookConn, *hooks.Error) {
	if c.quiet() {
		return c, nil
	}
	c.conn.Close()
	return p.dialFor(time.Now().Add(wait))
}

func (p *hookPool) dialFor(deadline time.Time) (*hookConn, *hooks.Error) {
	c, err := p.dial(deadline)
	if err != nil {
		p.put(nil, false)
		return nil, hooks.Errorf(hooks.Failed, "could not open a hook connection: %v", err)
	}
	return c, nil
}

func (p *hookPool) put(c *hookConn, ok bool) {
	p.mu.Lock()
	if !ok || p.closed {
		if c != nil {
			c.conn.Close()
		}
		if p.closed {
			p.open--
			p.mu.Unlock()
			return
		}
		if len(p.waiters) > 0 {
			ch := p.waiters[0]
			p.waiters = p.waiters[1:]
			p.mu.Unlock()
			ch <- grant{dial: true}
			return
		}
		p.open--
		p.mu.Unlock()
		return
	}
	if len(p.waiters) > 0 {
		ch := p.waiters[0]
		p.waiters = p.waiters[1:]
		p.mu.Unlock()
		ch <- grant{c: c}
		return
	}
	p.idle = append(p.idle, c)
	p.mu.Unlock()
}

func (p *hookPool) close() {
	p.mu.Lock()
	p.closed = true
	idle, waiters := p.idle, p.waiters
	p.idle, p.waiters = nil, nil
	p.open -= len(idle)
	p.mu.Unlock()
	for _, c := range idle {
		c.conn.Close()
	}
	for _, ch := range waiters {
		ch <- grant{}
	}
}

func (p *hookPool) stats() (open, idle, waiting int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.open, len(p.idle), len(p.waiters)
}

func (e *Extension) Hook(ctx context.Context, budget time.Duration, call protocol.HookCall, body []byte) (protocol.HookResult, []byte, *hooks.Error) {
	if e.hooks == nil {
		return protocol.HookResult{}, nil, hooks.Errorf(hooks.Failed, "extension %s serves no hooks", e.manifest.ID)
	}
	var (
		res  protocol.HookResult
		out  []byte
		err  error
		sent time.Time
	)
	for try := 0; try < 2; try++ {
		c, herr := e.hooks.get(ctx, budget)
		if herr != nil {
			return protocol.HookResult{}, nil, herr
		}
		sent = time.Now()
		res, out, err = e.hookOn(ctx, c, budget, call, body)
		e.hooks.put(c, err == nil)
		if !errors.As(err, new(unsent)) {
			break
		}
	}
	if err == nil {
		return res, out, nil
	}
	var ne net.Error
	if ctx.Err() == nil && (errors.As(err, &ne) && ne.Timeout() || time.Since(sent) >= budget) {
		return protocol.HookResult{}, nil, hooks.Errorf(hooks.TimedOut, "the hook did not answer within %v", budget)
	}
	if ctx.Err() != nil {
		return protocol.HookResult{}, nil, hooks.Errorf(hooks.Failed, "the request ended")
	}
	return protocol.HookResult{}, nil, hooks.Errorf(hooks.Failed, "%s", e.held.String(err.Error()))
}

func (e *Extension) hookOn(ctx context.Context, c *hookConn, budget time.Duration, call protocol.HookCall, body []byte) (protocol.HookResult, []byte, error) {
	defer c.setCallDeadline(ctx, budget)()
	call.Type, call.ID, call.BodyBytes, call.BudgetMS = protocol.TypeHookCall, e.nextID(), len(body), budget.Milliseconds()
	if err := protocol.WriteFrame(c.conn, call); err != nil {
		return protocol.HookResult{}, nil, unsent{err}
	}
	if len(body) > 0 {
		if err := protocol.WriteRaw(c.conn, body); err != nil {
			return protocol.HookResult{}, nil, err
		}
	}
	var res protocol.HookResult
	if err := protocol.ReadFrame(c.conn, &res); err != nil {
		return res, nil, err
	}
	if res.Type != protocol.TypeHookResult || res.ID != call.ID {
		return res, nil, fmt.Errorf("the program answered a hook call with a %q frame for call %q", res.Type, res.ID)
	}
	var out []byte
	if res.BodyBytes < 0 {
		return res, nil, errors.New("the program answered with a negative body_bytes")
	}
	if res.BodyBytes > 0 {
		b, err := protocol.ReadRaw(c.conn, res.BodyBytes)
		if err != nil {
			return res, nil, err
		}
		out = b
	}
	res.Message = e.held.String(res.Message)
	return res, out, nil
}

func (e *Extension) Route(ctx context.Context, budget time.Duration, call protocol.RouteCall) (protocol.RouteResult, *hooks.Error) {
	if e.hooks == nil {
		return protocol.RouteResult{}, hooks.Errorf(hooks.Failed, "extension %s serves no routing", e.manifest.ID)
	}
	var (
		res  protocol.RouteResult
		err  error
		sent time.Time
	)
	for try := 0; try < 2; try++ {
		c, herr := e.hooks.get(ctx, budget)
		if herr != nil {
			return protocol.RouteResult{}, herr
		}
		sent = time.Now()
		res, err = e.routeOn(ctx, c, budget, call)
		e.hooks.put(c, err == nil)
		if !errors.As(err, new(unsent)) {
			break
		}
	}
	if err == nil {
		return res, nil
	}
	var ne net.Error
	if ctx.Err() == nil && (errors.As(err, &ne) && ne.Timeout() || time.Since(sent) >= budget) {
		return protocol.RouteResult{}, hooks.Errorf(hooks.TimedOut, "it did not answer within %v", budget)
	}
	if ctx.Err() != nil {
		return protocol.RouteResult{}, hooks.Errorf(hooks.Failed, "the request ended")
	}
	return protocol.RouteResult{}, hooks.Errorf(hooks.Failed, "%s", e.held.String(err.Error()))
}

func (e *Extension) routeOn(ctx context.Context, c *hookConn, budget time.Duration, call protocol.RouteCall) (protocol.RouteResult, error) {
	defer c.setCallDeadline(ctx, budget)()
	call.Type, call.ID, call.BudgetMS = protocol.TypeRouteCall, e.nextID(), budget.Milliseconds()
	if err := protocol.WriteFrame(c.conn, call); err != nil {
		return protocol.RouteResult{}, unsent{err}
	}
	var res protocol.RouteResult
	if err := protocol.ReadFrameLimit(c.conn, &res, protocol.MaxRouteResult); err != nil {
		return res, err
	}
	if res.Type != protocol.TypeRouteResult || res.ID != call.ID {
		return res, fmt.Errorf("the program answered a route call with a %q frame for call %q", res.Type, res.ID)
	}
	res.Error = e.held.String(res.Error)
	return res, nil
}
