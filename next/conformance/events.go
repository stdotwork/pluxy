package conformance

import (
	"encoding/json"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/next/internal/host"
	"github.com/stdotwork/pluxy/next/protocol"
)

const (
	firstEventID   uint64 = 1000
	eventBurst            = 3 * 1024
	unlistedEvent         = "conformance.unlisted"
	settleInterval        = 100 * time.Millisecond
)

func (k *kit) events(t *testing.T) {
	listens := k.manifest.Listens()
	if len(listens) == 0 {
		t.Skip("the manifest lists no events")
	}
	if len(k.target.Events) == 0 {
		t.Skip("the fixture gives no events to send (Target.Events)")
	}
	if k.target.Handled == nil && len(k.target.Calls) == 0 {
		t.Skip("the fixture says no way to see that the program handled an event (Target.Handled or Target.Calls)")
	}
	for i, ev := range k.target.Events {
		if !slices.Contains(listens, ev.Type) {
			t.Fatalf("Target.Events[%d] is a %s event; the manifest lists %v", i, ev.Type, listens)
		}
	}
	start := func(t *testing.T) *eventRun {
		t.Helper()
		r := &eventRun{k: k, t: t, core: NewCore(), next: firstEventID}
		r.core.Answer = k.target.Answer
		r.ext = r.core.Start(t, k.target.Manifest, k.settings())
		if info := r.ext.Info(); !host.ServesHostCalls(info) {
			t.Fatalf("the manifest lists events, so describe must list %q and report protocol 0.%d or later; it lists %v and reports 0.%d", protocol.OpAttach, protocol.HostMinor, info.Operations, info.ProtocolMinor)
		}
		r.settle()
		return r
	}
	t.Run("delivered", func(t *testing.T) {
		r := start(t)
		for _, ev := range k.target.Events {
			if err := r.deliver(ev, wait); err != nil {
				t.Errorf("%s event: %v", ev.Type, err)
			}
		}
	})
	t.Run("host_calls", func(t *testing.T) {
		r := start(t)
		for _, ev := range k.target.Events {
			if err := r.deliver(ev, wait); err != nil {
				t.Fatalf("%s event: %v", ev.Type, err)
			}
		}
		for _, err := range r.checkCalls() {
			t.Error(err)
		}
	})
	t.Run("burst", func(t *testing.T) {
		if err := start(t).burst(); err != nil {
			t.Error(err)
		}
	})
	t.Run("permission_denied", func(t *testing.T) {
		if err := start(t).denied(); err != nil {
			t.Error(err)
		}
	})
	t.Run("unlisted_event", func(t *testing.T) {
		if err := start(t).unlisted(); err != nil {
			t.Error(err)
		}
	})
}

func (k *kit) settings() json.RawMessage {
	if len(k.target.Settings) == 0 {
		return nil
	}
	return k.target.Settings[0]
}

type eventRun struct {
	k    *kit
	t    *testing.T
	core *Core
	ext  *host.Extension
	next uint64
}

func (r *eventRun) send(ev protocol.Event) (uint64, error) {
	ev.ID, ev.At, ev.Lost = r.next, time.Now().UTC(), 0
	r.next++
	return ev.ID, r.core.Send(ev)
}

func (r *eventRun) observed() int {
	n := 0
	for _, m := range r.k.target.Calls {
		n += len(r.core.CallsOf(m))
	}
	return n
}

func (r *eventRun) handled(id uint64, before int) bool {
	if r.k.target.Handled != nil {
		return slices.Contains(r.k.target.Handled(r.t), id)
	}
	return r.observed() > before
}

func (r *eventRun) settle() {
	deadline := time.Now().Add(wait)
	n := len(r.core.Calls())
	for time.Now().Before(deadline) {
		time.Sleep(settleInterval)
		now := len(r.core.Calls())
		if now == n {
			return
		}
		n = now
	}
}

func (r *eventRun) alive() error {
	select {
	case <-r.ext.Exited():
		return fmt.Errorf("the program exited (%v) %s", r.ext.ExitError(), r.ext.Failure())
	default:
	}
	if f := r.ext.Failure(); f != "" {
		return fmt.Errorf("core counted the program as crashed: %s", f)
	}
	return nil
}

func (r *eventRun) deliver(ev protocol.Event, within time.Duration) error {
	if r.k.target.Handled == nil {
		r.settle()
	}
	before := r.observed()
	id, err := r.send(ev)
	if err != nil {
		return err
	}
	deadline := time.Now().Add(within)
	for !r.handled(id, before) {
		if err := r.alive(); err != nil {
			return fmt.Errorf("while waiting for it to handle event %d: %w", id, err)
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("the program did not handle event %d within %s", id, within)
		}
		time.Sleep(10 * time.Millisecond)
	}
	return nil
}

func (r *eventRun) checkCalls() []error {
	var errs []error
	for _, m := range r.k.target.Calls {
		if _, ok := r.core.WaitCalls(m, 1); !ok {
			errs = append(errs, fmt.Errorf("the program did not call %s while it handled the events", m))
		}
	}
	for _, c := range r.core.Calls() {
		var params map[string]json.RawMessage
		if len(c.Params) > 0 && json.Unmarshal(c.Params, &params) != nil {
			errs = append(errs, fmt.Errorf("the program's %s call has params that are not a JSON object: %s", c.Method, c.Params))
		}
	}
	return errs
}

func (r *eventRun) burst() error {
	base := r.k.target.Events[0]
	for range eventBurst {
		if _, err := r.send(base); err != nil {
			return fmt.Errorf("sending a burst of %d events: %w", eventBurst, err)
		}
	}
	deadline := time.Now().Add(wait)
	for {
		if err := r.alive(); err != nil {
			return fmt.Errorf("after a burst of %d events: %w", eventBurst, err)
		}
		err := r.deliver(base, time.Second)
		if err == nil {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("after a burst of %d events, no later event was handled: %w", eventBurst, err)
		}
	}
}

func (r *eventRun) denied() error {
	r.core.Deny(true)
	for _, ev := range r.k.target.Events {
		if err := r.deliver(ev, wait); err != nil {
			return fmt.Errorf("with every host call answered permission_denied, the %s event: %w", ev.Type, err)
		}
	}
	r.core.Deny(false)
	for _, ev := range r.k.target.Events {
		if err := r.deliver(ev, wait); err != nil {
			return fmt.Errorf("after a permission_denied answer, the %s event: %w", ev.Type, err)
		}
	}
	return nil
}

func (r *eventRun) unlisted() error {
	if _, err := r.send(protocol.Event{Type: unlistedEvent, Data: json.RawMessage(`{}`)}); err != nil {
		return err
	}
	if err := r.deliver(r.k.target.Events[0], wait); err != nil {
		return fmt.Errorf("after an event of a type the package does not list: %w", err)
	}
	return nil
}
