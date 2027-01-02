package conformance

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/internal/host"
	"github.com/stdotwork/pluxy/sdk/llm"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

// HostCall is one host call a program made, as it reached core after core's own permission check.
type HostCall struct {
	Method string
	Params json.RawMessage
}

// Core is a recording fake of core's side of the attach connection since protocol minor version
// 42, for a package that listens to events or makes host calls: the real host starts the program
// and checks each call's id, method and permission, and Core stands where core's event bus and
// host methods are. It sends the events given to Send and answers the calls that pass the check:
// the state.* methods from a store of its own, which lives as long as the Core, so a program
// started again finds what it stored; every other method with Answer's result, or an empty
// object without Answer.
type Core struct {
	// Answer answers each call besides state.*. Set it before Start.
	Answer func(method string, params json.RawMessage) (json.RawMessage, *llm.Error)

	mu    sync.Mutex
	state map[string]json.RawMessage
	calls []HostCall
	feed  *coreFeed
	deny  bool
	woke  chan struct{}
}

// NewCore returns a Core with no state and no calls.
func NewCore() *Core {
	return &Core{state: map[string]json.RawMessage{}, woke: make(chan struct{})}
}

type coreFeed struct {
	events chan protocol.Event
	done   chan struct{}
	once   sync.Once
}

func (f *coreFeed) Events() <-chan protocol.Event { return f.events }

func (f *coreFeed) Close() { f.once.Do(func() { close(f.done) }) }

type programHost struct{ *Core }

func (h programHost) Listen(pkg string, _ int, types []string) host.Feed {
	return h.Core.Listen(pkg, types)
}

func (h programHost) Call(ctx context.Context, pkg string, _ int, method string, params json.RawMessage) (json.RawMessage, *llm.Error) {
	return h.Core.Call(ctx, pkg, method, params)
}

// Listen starts the feed Send writes to.
func (c *Core) Listen(string, []string) host.Feed {
	f := &coreFeed{events: make(chan protocol.Event), done: make(chan struct{})}
	c.mu.Lock()
	c.feed = f
	c.mu.Unlock()
	return f
}

// Call records a host call and returns its result.
func (c *Core) Call(_ context.Context, _ string, method string, params json.RawMessage) (json.RawMessage, *llm.Error) {
	c.mu.Lock()
	c.calls = append(c.calls, HostCall{Method: method, Params: slices.Clone(params)})
	close(c.woke)
	c.woke = make(chan struct{})
	deny, answer := c.deny, c.Answer
	c.mu.Unlock()
	if deny {
		return nil, &llm.Error{Code: protocol.CodePermissionDenied, Message: method + " is not allowed"}
	}
	if strings.HasPrefix(method, "state.") {
		return c.stateCall(method, params)
	}
	if answer == nil {
		return json.RawMessage(`{}`), nil
	}
	return answer(method, params)
}

func (c *Core) stateCall(method string, params json.RawMessage) (json.RawMessage, *llm.Error) {
	var p struct {
		protocol.StatePut
		protocol.StateList
	}
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, &llm.Error{Code: llm.CodeInvalidRequest, Message: err.Error()}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	var out any
	switch method {
	case protocol.HostStateGet:
		v, found := c.state[p.Key]
		out = protocol.StateValue{Found: found, Value: v}
	case protocol.HostStatePut:
		c.state[p.Key] = slices.Clone(p.Value)
		out = struct{}{}
	case protocol.HostStateDelete:
		_, found := c.state[p.Key]
		delete(c.state, p.Key)
		out = protocol.StateFound{Found: found}
	case protocol.HostStateList:
		keys := []string{}
		for k := range c.state {
			if strings.HasPrefix(k, p.Prefix) {
				keys = append(keys, k)
			}
		}
		slices.Sort(keys)
		out = protocol.StateKeys{Keys: keys}
	default:
		return nil, &llm.Error{Code: llm.CodeUnsupported, Message: method}
	}
	b, err := json.Marshal(out)
	if err != nil {
		return nil, &llm.Error{Code: llm.CodeInternal, Message: err.Error()}
	}
	return b, nil
}

// Deny makes Core answer every call, state.* included, with code permission_denied while on.
func (c *Core) Deny(on bool) {
	c.mu.Lock()
	c.deny = on
	c.mu.Unlock()
}

// State returns the value the program stored at key, and whether it stored one.
func (c *Core) State(key string) (json.RawMessage, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	v, ok := c.state[key]
	return slices.Clone(v), ok
}

// Start starts the program of the manifest with the real host, as core does, with Core as its
// host calls and settings as its package settings (empty: none). It stops the program when the
// test ends.
func (c *Core) Start(t testing.TB, manifest string, settings json.RawMessage) *host.Extension {
	t.Helper()
	ext, err := host.Start(manifest, c.options(t, settings))
	if err != nil {
		t.Fatalf("starting the extension: %v", err)
	}
	t.Cleanup(ext.Stop)
	return ext
}

func (c *Core) options(t testing.TB, settings json.RawMessage) host.Options {
	return host.Options{Log: logWriter{t}, Host: programHost{c}, Settings: func(*host.Manifest) (host.Settings, error) {
		return host.Settings{Values: settings}, nil
	}}
}

var errFeedGone = errors.New("the program is no longer listening")

// Send gives the program's feed one event, and returns when core's host has taken it. It fails
// when the program is not listening, or does not take the event within ten seconds.
func (c *Core) Send(ev protocol.Event) error {
	c.mu.Lock()
	f := c.feed
	c.mu.Unlock()
	if f == nil {
		return errors.New("the program did not ask to listen to events")
	}
	select {
	case f.events <- ev:
		return nil
	case <-f.done:
		return errFeedGone
	case <-time.After(wait):
		return fmt.Errorf("core could not hand event %d to the program within %s", ev.ID, wait)
	}
}

// Calls returns the calls the program has made, in order.
func (c *Core) Calls() []HostCall {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Clone(c.calls)
}

// CallsOf returns the calls the program has made to method, in order.
func (c *Core) CallsOf(method string) []HostCall {
	return slices.DeleteFunc(c.Calls(), func(h HostCall) bool { return h.Method != method })
}

// WaitCalls waits up to ten seconds until the program has made n calls to method, and returns
// them. It returns what it has, and false, when they do not come.
func (c *Core) WaitCalls(method string, n int) ([]HostCall, bool) {
	deadline := time.After(wait)
	for {
		c.mu.Lock()
		woke := c.woke
		c.mu.Unlock()
		got := c.CallsOf(method)
		if len(got) >= n {
			return got, true
		}
		select {
		case <-woke:
		case <-deadline:
			return got, false
		}
	}
}
