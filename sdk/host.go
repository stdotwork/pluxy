package sdk

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"strconv"
	"sync"
	"time"

	"github.com/stdotwork/pluxy/sdk/llm"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

type hostKey struct{}

// Host makes host calls into core over the extension's attach connection (protocol minor
// version 42): its state, accounts, quota, usage, notifications, generation, routing and events.
// Each method needs the permission the manifest's permissions list (see protocol.HostPermission),
// and fails with an *llm.Error whose code is protocol.CodePermissionDenied without it. Core's
// other errors come back as *llm.Error too.
//
// A call made before core has the attach.ready frame (as in the first call of Configure), or after
// the connection closed, fails at once with code llm.CodeUnavailable. A call whose context ends
// stops waiting and returns the context's error; core's late answer is dropped. A nil *Host fails
// every call with llm.CodeUnavailable. Methods are safe for concurrent use.
type Host struct {
	conn net.Conn

	wmu sync.Mutex

	mu      sync.Mutex
	ready   bool
	closed  bool
	next    uint64
	waiting map[string]chan hostReply
}

type hostReply struct {
	result json.RawMessage
	err    *llm.Error
}

func newHost(conn net.Conn) *Host {
	return &Host{conn: conn, waiting: map[string]chan hostReply{}}
}

// HostFrom returns the Host of the attach connection that ctx belongs to: the ctx that Configure,
// Events, piece handlers and Attached get. It returns nil for any other ctx, and a nil Host's calls fail with
// code llm.CodeUnavailable.
func HostFrom(ctx context.Context) *Host {
	h, _ := ctx.Value(hostKey{}).(*Host)
	return h
}

func withHost(ctx context.Context, h *Host) context.Context {
	return context.WithValue(ctx, hostKey{}, h)
}

func unavailable(why string) *llm.Error {
	return &llm.Error{Code: llm.CodeUnavailable, Message: why}
}

func (h *Host) write(f protocol.AttachFrame) error {
	h.wmu.Lock()
	defer h.wmu.Unlock()
	return protocol.WriteFrame(h.conn, f)
}

func (h *Host) markReady() error {
	h.wmu.Lock()
	defer h.wmu.Unlock()
	h.mu.Lock()
	h.ready = true
	h.mu.Unlock()
	return protocol.WriteFrame(h.conn, protocol.AttachFrame{Type: protocol.TypeAttachReady})
}

func (h *Host) close() {
	h.mu.Lock()
	h.closed = true
	waiting := h.waiting
	h.waiting = map[string]chan hostReply{}
	h.mu.Unlock()
	for _, ch := range waiting {
		ch <- hostReply{err: unavailable("the attach connection closed")}
	}
}

func (h *Host) deliver(f protocol.AttachFrame) {
	h.mu.Lock()
	ch, ok := h.waiting[f.ID]
	delete(h.waiting, f.ID)
	h.mu.Unlock()
	if ok {
		ch <- hostReply{result: f.Result, err: f.Error}
	}
}

func (h *Host) abandon(id string) {
	h.mu.Lock()
	delete(h.waiting, id)
	h.mu.Unlock()
}

// Call makes one host call and waits for its result, which it decodes into result unless result
// is nil. params is encoded as JSON (nil sends none). It is what the typed methods use, and the
// way to call a method a newer core adds. An error from core is an *llm.Error.
func (h *Host) Call(ctx context.Context, method string, params, result any) error {
	if h == nil {
		return unavailable("this extension has no attach connection")
	}
	var raw json.RawMessage
	if params != nil {
		b, err := json.Marshal(params)
		if err != nil {
			return &llm.Error{Code: llm.CodeInvalidRequest, Message: fmt.Sprintf("%s: encoding params: %v", method, err)}
		}
		raw = b
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	ch := make(chan hostReply, 1)
	h.mu.Lock()
	if h.closed || !h.ready {
		h.mu.Unlock()
		return unavailable("the attach connection is not ready or has closed")
	}
	h.next++
	id := "h-" + strconv.FormatUint(h.next, 10)
	h.waiting[id] = ch
	h.mu.Unlock()
	err := h.write(protocol.AttachFrame{Type: protocol.TypeHost, ID: id, Method: method, Params: raw})
	switch {
	case errors.Is(err, protocol.ErrFrameTooLarge):
		h.abandon(id)
		return &llm.Error{Code: protocol.CodeTooLarge, Message: fmt.Sprintf("%s: the call is larger than a frame may be", method)}
	case err != nil:
		h.abandon(id)
		h.conn.Close()
		return unavailable("the attach connection closed: " + err.Error())
	}
	select {
	case <-ctx.Done():
		h.abandon(id)
		return ctx.Err()
	case r := <-ch:
		if r.err != nil {
			return r.err
		}
		if result == nil || len(r.result) == 0 {
			return nil
		}
		if err := json.Unmarshal(r.result, result); err != nil {
			return &llm.Error{Code: llm.CodeInternal, Message: fmt.Sprintf("%s: core's result is not what the method returns: %v", method, err)}
		}
		return nil
	}
}

// StateGet reads the package's state at key. found is false, with a nil value, when there is none.
func (h *Host) StateGet(ctx context.Context, key string) (value json.RawMessage, found bool, err error) {
	var v protocol.StateValue
	if err := h.Call(ctx, protocol.HostStateGet, protocol.StateKey{Key: key}, &v); err != nil {
		return nil, false, err
	}
	return v.Value, v.Found, nil
}

// StatePut stores value, encoded as JSON, in the package's state at key.
func (h *Host) StatePut(ctx context.Context, key string, value any) error {
	b, err := json.Marshal(value)
	if err != nil {
		return &llm.Error{Code: llm.CodeInvalidRequest, Message: fmt.Sprintf("state.put: encoding the value: %v", err)}
	}
	return h.Call(ctx, protocol.HostStatePut, protocol.StatePut{Key: key, Value: b}, nil)
}

// StateDelete removes the state at key and reports whether there was any.
func (h *Host) StateDelete(ctx context.Context, key string) (found bool, err error) {
	var v protocol.StateFound
	if err := h.Call(ctx, protocol.HostStateDelete, protocol.StateKey{Key: key}, &v); err != nil {
		return false, err
	}
	return v.Found, nil
}

// StateList returns the keys of the package's state that start with prefix, sorted.
func (h *Host) StateList(ctx context.Context, prefix string) ([]string, error) {
	var v protocol.StateKeys
	if err := h.Call(ctx, protocol.HostStateList, protocol.StateList{Prefix: prefix}, &v); err != nil {
		return nil, err
	}
	return v.Keys, nil
}

// Accounts lists core's accounts, those of the provider package named by provider when it is not
// empty. It needs the permission accounts.read.
func (h *Host) Accounts(ctx context.Context, provider string) ([]protocol.HostAccount, error) {
	var v protocol.HostAccounts
	if err := h.Call(ctx, protocol.HostAccountsList, protocol.AccountsQuery{Provider: provider}, &v); err != nil {
		return nil, err
	}
	return v.Accounts, nil
}

// Quota returns the last quota reading core holds of the account named by account, or of each
// account when it is empty. Core reads nothing new for the call. It needs the permission
// quota.read.
func (h *Host) Quota(ctx context.Context, account string) ([]protocol.QuotaReading, error) {
	var v protocol.QuotaReadings
	if err := h.Call(ctx, protocol.HostQuotaGet, protocol.AccountRef{Account: account}, &v); err != nil {
		return nil, err
	}
	return v.Readings, nil
}

// RefreshQuota reads the quota of the account named by account from its provider now, as a person
// asking for it in the panel does: core records the reading and publishes it as quota.updated.
// It needs the permission quota.read (protocol minor version 46).
func (h *Host) RefreshQuota(ctx context.Context, account string) (protocol.QuotaReading, error) {
	var v protocol.QuotaReading
	err := h.Call(ctx, protocol.HostQuotaRefresh, protocol.AccountRef{Account: account}, &v)
	return v, err
}

// QuotaHistory returns the readings core kept of the account named by account, oldest first:
// those taken at since or later and, unless until is zero, at until or earlier. Core keeps
// at most one reading every few minutes of each account, and every one that saw a window reset or
// run out, for 30 days. It needs the permission quota.read (protocol minor version 51).
func (h *Host) QuotaHistory(ctx context.Context, account string, since, until time.Time) ([]protocol.QuotaReading, error) {
	q := protocol.QuotaHistoryQuery{Account: account}
	if !since.IsZero() {
		q.Since = since.Unix()
	}
	if !until.IsZero() {
		q.Until = until.Unix()
	}
	var v protocol.QuotaReadings
	if err := h.Call(ctx, protocol.HostQuotaHistory, q, &v); err != nil {
		return nil, err
	}
	return v.Readings, nil
}

// AccountModels lists the models of the account named by account, as its provider lists them,
// with the names core serves each under and whether the account leaves it out. It needs the
// permission accounts.read (protocol minor version 46).
func (h *Host) AccountModels(ctx context.Context, account string) ([]protocol.AccountModel, error) {
	var v protocol.AccountModels
	if err := h.Call(ctx, protocol.HostAccountsModels, protocol.AccountRef{Account: account}, &v); err != nil {
		return nil, err
	}
	return v.Models, nil
}

// Usage returns one page of usage records. It needs the permission usage.read.
func (h *Host) Usage(ctx context.Context, q protocol.UsageQuery) (protocol.UsagePage, error) {
	var v protocol.UsagePage
	err := h.Call(ctx, protocol.HostUsageQuery, q, &v)
	return v, err
}

// Notify raises a notification in the panel and the app, and returns its ID. It needs the
// permission notify.
func (h *Host) Notify(ctx context.Context, n protocol.Notify) (id string, err error) {
	var v protocol.Notified
	if err := h.Call(ctx, protocol.HostNotify, n, &v); err != nil {
		return "", err
	}
	return v.ID, nil
}

// Generate sends a request through core's routing and returns the reply's text. It needs the
// permission generate.
func (h *Host) Generate(ctx context.Context, c protocol.GenerateCall) (protocol.Generated, error) {
	var v protocol.Generated
	err := h.Call(ctx, protocol.HostGenerate, c, &v)
	return v, err
}

// ResetRouting lifts the cooldowns of the account named by account and returns how many it
// lifted. It needs the permission routing.write.
func (h *Host) ResetRouting(ctx context.Context, account string) (cleared int, err error) {
	var v protocol.RoutingReset
	if err := h.Call(ctx, protocol.HostRoutingReset, protocol.AccountRef{Account: account}, &v); err != nil {
		return 0, err
	}
	return v.Cleared, nil
}

// Emit publishes the package's own event named event (see protocol.ValidExtEventName), with data
// encoded as JSON when it is not nil, as protocol.ExtEvent(id, event).
func (h *Host) Emit(ctx context.Context, event string, data any) error {
	em := protocol.Emit{Event: event}
	if data != nil {
		b, err := json.Marshal(data)
		if err != nil {
			return &llm.Error{Code: llm.CodeInvalidRequest, Message: fmt.Sprintf("events.emit: encoding the data: %v", err)}
		}
		em.Data = b
	}
	return h.Call(ctx, protocol.HostEventsEmit, em, nil)
}

// WalkUsage visits matching records in sequence order until a page has no successor.
// Limit sets the page size. Give Until a fixed time to bound a busy stream.
func (h *Host) WalkUsage(ctx context.Context, q protocol.UsageQuery, visit func(protocol.UsageRecord)) error {
	for {
		page, err := h.Usage(ctx, q)
		if err != nil {
			return err
		}
		for _, event := range page.Events {
			visit(event)
		}
		if !page.More {
			return nil
		}
		if page.Next <= q.After {
			return errors.New("usage.query did not advance the cursor")
		}
		q.After = page.Next
	}
}
