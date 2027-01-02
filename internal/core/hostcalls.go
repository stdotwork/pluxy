package core

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"maps"
	"net/url"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/stdotwork/pluxy/internal/hooks"
	"github.com/stdotwork/pluxy/internal/host"
	"github.com/stdotwork/pluxy/internal/pkgstate"
	"github.com/stdotwork/pluxy/internal/route"
	"github.com/stdotwork/pluxy/internal/scrub"
	"github.com/stdotwork/pluxy/internal/server"
	"github.com/stdotwork/pluxy/internal/usage"
	"github.com/stdotwork/pluxy/management"
	"github.com/stdotwork/pluxy/sdk/format/anthropicmessages"
	"github.com/stdotwork/pluxy/sdk/format/openaichat"
	"github.com/stdotwork/pluxy/sdk/format/openairesponses"
	"github.com/stdotwork/pluxy/sdk/llm"
	"github.com/stdotwork/pluxy/sdk/protocol"
	"github.com/stdotwork/pluxy/sdk/protocol/nativeonly"
)

const (
	PackageEndpoint   = "package"
	keptNotifications = 100
	maxGenerateTried  = 16
)

type hostCalls struct {
	c      *Core
	state  *pkgstate.Store
	limits limiter
	notes  notifications

	viewsOnce sync.Once
	views     *server.Management

	removed sync.Map
	titles  sync.Map

	ready     chan struct{}
	readyOnce sync.Once
}

func newHostCalls(c *Core) *hostCalls {
	h := &hostCalls{c: c, limits: limiter{now: time.Now, buckets: map[limitKey]time.Time{}}, ready: make(chan struct{})}
	h.state = pkgstate.New(filepath.Join(c.pkgDir, ".state"), h.running)
	if err := h.state.Purge(); err != nil {
		log.Printf("deleting the state of removed packages: %v", err)
	}
	return h
}

func (h *hostCalls) running(pkg string) bool {
	_, gone := h.removed.Load(pkg)
	return !gone
}

func (h *hostCalls) forget(pkg string) error {
	h.removed.Store(pkg, struct{}{})
	h.titles.Delete(pkg)
	return h.state.Remove(pkg)
}

func (h *hostCalls) prepared(m *host.Manifest) {
	h.titles.Store(m.ID, m.Title)
}

func (h *hostCalls) published(s *snapshot) {
	h.readyOnce.Do(func() { close(h.ready) })
	for id := range s.exts {
		h.removed.Delete(id)
	}
}

func (h *hostCalls) Listen(pkg string, minor int, types []string) host.Feed {
	return newNamelessFeed(h.c.events.SubscribeKept(types), minor)
}

type namelessFeed struct {
	sub  host.Feed
	c    chan protocol.Event
	done chan struct{}
	once sync.Once
}

func newNamelessFeed(sub host.Feed, minor int) *namelessFeed {
	f := &namelessFeed{sub: sub, c: make(chan protocol.Event), done: make(chan struct{})}
	go func() {
		defer close(f.c)
		for {
			select {
			case ev, open := <-sub.Events():
				if !open {
					return
				}
				select {
				case f.c <- eventForProgram(ev, minor):
				case <-f.done:
					return
				}
			case <-f.done:
				return
			}
		}
	}()
	return f
}

func (f *namelessFeed) Events() <-chan protocol.Event { return f.c }

func (f *namelessFeed) Close() {
	f.once.Do(func() {
		close(f.done)
		f.sub.Close()
	})
}

func eventForProgram(ev protocol.Event, minor int) protocol.Event {
	switch ev.Type {
	case management.EventRequestFinished, management.EventAccountChanged, management.EventQuotaUpdated:
	default:
		return ev
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(ev.Data, &fields) != nil {
		ev.Data = nil
		return ev
	}
	delete(fields, "name")
	delete(fields, "account_name")
	delete(fields, "device_name")
	switch ev.Type {
	case management.EventAccountChanged:
		delete(fields, "reason")
	case management.EventRequestFinished:
		delete(fields, "error")
		if minor < protocol.UsageDetailsMinor {
			delete(fields, "chain_model")
			delete(fields, "reply_note")
			delete(fields, "pinned_account")
			delete(fields, "cost_estimated")
		}
	}
	ev.Data, _ = json.Marshal(fields)
	return ev
}

func (h *hostCalls) Call(ctx context.Context, pkg string, minor int, method string, params json.RawMessage) (json.RawMessage, *llm.Error) {
	select {
	case <-h.ready:
	case <-ctx.Done():
		return nil, &llm.Error{Code: llm.CodeUnavailable, Message: "core is still starting"}
	}
	if e := h.limits.take(pkg, method); e != nil {
		return nil, e
	}
	var result any
	var e *llm.Error
	switch method {
	case protocol.HostStateGet:
		result, e = h.stateGet(pkg, params)
	case protocol.HostStatePut:
		result, e = h.statePut(pkg, params)
	case protocol.HostStateDelete:
		result, e = h.stateDelete(pkg, params)
	case protocol.HostStateList:
		result, e = h.stateList(pkg, params)
	case protocol.HostAccountsList:
		result, e = h.accountsList(pkg, params)
	case protocol.HostQuotaGet:
		result, e = h.quotaGet(pkg, params)
	case protocol.HostQuotaRefresh:
		result, e = h.quotaRefresh(ctx, params)
	case protocol.HostQuotaHistory:
		result, e = h.quotaHistoryCall(params)
	case protocol.HostAccountsModels:
		result, e = h.accountModels(ctx, params)
	case protocol.HostUsageQuery:
		result, e = h.usageQuery(minor, params)
	case protocol.HostNotify:
		result, e = h.notify(pkg, params)
	case protocol.HostGenerate:
		result, e = h.generate(ctx, pkg, params)
	case protocol.HostRoutingReset:
		result, e = h.routingReset(pkg, params)
	case protocol.HostEventsEmit:
		result, e = h.emit(pkg, params)
	default:
		return nil, &llm.Error{Code: llm.CodeUnsupported, Message: fmt.Sprintf("this core has no host call %q", method)}
	}
	if e != nil {
		return nil, e
	}
	b, err := json.Marshal(result)
	if err != nil {
		return nil, &llm.Error{Code: llm.CodeInternal, Message: err.Error()}
	}
	return b, nil
}

func invalid(format string, a ...any) *llm.Error {
	return &llm.Error{Code: llm.CodeInvalidRequest, Message: fmt.Sprintf(format, a...)}
}

func notFound(account string) *llm.Error {
	return &llm.Error{Code: llm.CodeNotFound, Message: fmt.Sprintf("no account %q", account)}
}

func decodeParams(params json.RawMessage, v any) *llm.Error {
	if len(bytes.TrimSpace(params)) == 0 {
		params = json.RawMessage("{}")
	}
	err := json.Unmarshal(params, v)
	if err == nil {
		return nil
	}
	var te *json.UnmarshalTypeError
	if errors.As(err, &te) && te.Field != "" {
		return invalid("%s must be %s", te.Field, jsonKind(te.Type))
	}
	if errors.As(err, &te) {
		return invalid("params must be a JSON object")
	}
	return invalid("params: %v", err)
}

func jsonKind(t reflect.Type) string {
	switch t.Kind() {
	case reflect.String:
		return "a string"
	case reflect.Bool:
		return "true or false"
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64, reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return "a whole number"
	case reflect.Float32, reflect.Float64:
		return "a number"
	case reflect.Slice, reflect.Array:
		return "a list"
	}
	return "an object"
}

func stateError(pkg string, err error) *llm.Error {
	switch {
	case errors.Is(err, pkgstate.ErrTooLarge):
		return &llm.Error{Code: protocol.CodeTooLarge, Message: err.Error()}
	case errors.Is(err, pkgstate.ErrGone):
		return &llm.Error{Code: llm.CodeUnavailable, Message: fmt.Sprintf("%s does not run in this core now", pkg)}
	}
	log.Printf("state of package %s: %v", pkg, err)
	return &llm.Error{Code: llm.CodeInternal, Message: "core could not read or write the package's state"}
}

func keyedParams(params json.RawMessage, p any, key *string) *llm.Error {
	if e := decodeParams(params, p); e != nil {
		return e
	}
	return checkedKey(*key)
}

func checkedKey(key string) *llm.Error {
	if err := pkgstate.CheckKey(key); err != nil {
		return invalid("%v", err)
	}
	return nil
}

func (h *hostCalls) stateGet(pkg string, params json.RawMessage) (any, *llm.Error) {
	var p protocol.StateKey
	if e := keyedParams(params, &p, &p.Key); e != nil {
		return nil, e
	}
	v, found, err := h.state.Get(pkg, p.Key)
	if err != nil {
		return nil, stateError(pkg, err)
	}
	return protocol.StateValue{Found: found, Value: v}, nil
}

func (h *hostCalls) statePut(pkg string, params json.RawMessage) (any, *llm.Error) {
	var p protocol.StatePut
	if e := decodeParams(params, &p); e != nil {
		return nil, e
	}
	if e := checkedKey(p.Key); e != nil {
		return nil, e
	}
	if len(p.Value) == 0 {
		return nil, invalid("value is missing")
	}
	if len(p.Value) > protocol.MaxStateValue {
		return nil, &llm.Error{Code: protocol.CodeTooLarge, Message: fmt.Sprintf("the value is %d bytes, more than the %d a value may hold", len(p.Value), protocol.MaxStateValue)}
	}
	if err := h.state.Put(pkg, p.Key, p.Value); err != nil {
		return nil, stateError(pkg, err)
	}
	return struct{}{}, nil
}

func (h *hostCalls) stateDelete(pkg string, params json.RawMessage) (any, *llm.Error) {
	var p protocol.StateKey
	if e := keyedParams(params, &p, &p.Key); e != nil {
		return nil, e
	}
	found, err := h.state.Delete(pkg, p.Key)
	if err != nil {
		return nil, stateError(pkg, err)
	}
	return protocol.StateFound{Found: found}, nil
}

func (h *hostCalls) stateList(pkg string, params json.RawMessage) (any, *llm.Error) {
	var p protocol.StateList
	if e := decodeParams(params, &p); e != nil {
		return nil, e
	}
	keys, err := h.state.List(pkg, p.Prefix)
	if err != nil {
		return nil, stateError(pkg, err)
	}
	return protocol.StateKeys{Keys: keys}, nil
}

func (h *hostCalls) accountViews() []management.Account {
	h.viewsOnce.Do(func() { h.views = h.c.newManagement() })
	return h.views.Views()
}

func (h *hostCalls) accountView(id string) (management.Account, bool) {
	for _, v := range h.accountViews() {
		if v.ID == id {
			return v, true
		}
	}
	return management.Account{}, false
}

func (h *hostCalls) accountsList(pkg string, params json.RawMessage) (any, *llm.Error) {
	var p protocol.AccountsQuery
	if e := decodeParams(params, &p); e != nil {
		return nil, e
	}
	out := protocol.HostAccounts{Accounts: []protocol.HostAccount{}}
	for _, v := range h.accountViews() {
		if p.Provider != "" && v.Extension != p.Provider {
			continue
		}
		out.Accounts = append(out.Accounts, protocol.HostAccount{ID: v.ID, PublicID: v.PublicID, Label: v.Label, Provider: v.Extension, Kind: v.Kind,
			State: v.Health.State, Until: v.Health.Until, Reason: v.Health.Action, Disabled: v.Disabled, Priority: v.Priority, QuotaOnly: v.QuotaOnly})
	}
	return out, nil
}

func (h *hostCalls) quotaGet(pkg string, params json.RawMessage) (any, *llm.Error) {
	var p protocol.AccountRef
	if e := decodeParams(params, &p); e != nil {
		return nil, e
	}
	views := h.accountViews()
	if p.Account != "" {
		v, ok := h.accountView(p.Account)
		if !ok {
			return nil, notFound(p.Account)
		}
		views = []management.Account{v}
	}
	out := protocol.QuotaReadings{Readings: []protocol.QuotaReading{}}
	for _, v := range views {
		if q, ok := h.c.state.LastQuota(v.ID); ok {
			out.Readings = append(out.Readings, protocol.QuotaReading{Account: v.ID, PublicID: v.PublicID, Label: v.Label, Provider: v.Extension,
				FetchedAt: q.At.UTC(), Source: q.Source, Quota: q.Quota})
		}
	}
	return out, nil
}

func requiredAccount(params json.RawMessage) (string, *llm.Error) {
	var p protocol.AccountRef
	if e := decodeParams(params, &p); e != nil {
		return "", e
	}
	if p.Account == "" {
		return "", invalid("account is missing")
	}
	return p.Account, nil
}

func (h *hostCalls) quotaRefresh(ctx context.Context, params json.RawMessage) (any, *llm.Error) {
	id, e := requiredAccount(params)
	if e != nil {
		return nil, e
	}
	v, ok := h.accountView(id)
	if !ok {
		return nil, notFound(id)
	}
	s, release := h.c.acquire()
	defer release()
	a, ok := h.c.account(s, id)
	if !ok {
		return nil, notFound(id)
	}
	reply, e := h.c.readQuota(ctx, s, a)
	if e != nil {
		return nil, route.Brief(e)
	}
	return protocol.QuotaReading{Account: v.ID, PublicID: v.PublicID, Label: v.Label, Provider: v.Extension, FetchedAt: reply.FetchedAt.UTC(), Source: reply.Source, Quota: reply.Quota}, nil
}

func (h *hostCalls) accountModels(ctx context.Context, params json.RawMessage) (any, *llm.Error) {
	id, e := requiredAccount(params)
	if e != nil {
		return nil, e
	}
	s, release := h.c.acquire()
	defer release()
	reply, err := h.c.accountModels(ctx, s, id)
	var le *llm.Error
	switch {
	case errors.Is(err, errNoAccount):
		return nil, notFound(id)
	case errors.As(err, &le):
		return nil, route.Brief(le)
	case err != nil:
		return nil, &llm.Error{Code: llm.CodeInternal, Message: err.Error()}
	}
	out := protocol.AccountModels{Models: make([]protocol.AccountModel, len(reply.Models))}
	for i, m := range reply.Models {
		out.Models[i] = protocol.AccountModel{Model: m.Model, Names: m.Names, Excluded: m.Excluded}
	}
	return out, nil
}

func (h *hostCalls) usageQuery(minor int, params json.RawMessage) (any, *llm.Error) {
	var p protocol.UsageQuery
	if e := decodeParams(params, &p); e != nil {
		return nil, e
	}
	q := url.Values{}
	for name, v := range map[string]string{"since": p.Since, "until": p.Until, "model": p.Model, "provider": p.Provider, "account": p.Account, "key_id": p.KeyID} {
		if v != "" {
			q.Set(name, v)
		}
	}
	if p.Failed != nil {
		q.Set("failed", strconv.FormatBool(*p.Failed))
	}
	f, err := usageFilter(q)
	if err != nil {
		return nil, invalid("%v", err)
	}
	limit := cmp.Or(p.Limit, protocol.DefaultUsageLimit)
	if limit < 1 || limit > protocol.MaxUsageLimit {
		return nil, invalid("limit must be a number from 1 to %d", protocol.MaxUsageLimit)
	}
	if !h.c.Config().Usage.On() {
		return nil, &llm.Error{Code: llm.CodeUnavailable, Message: "usage statistics are off in core's config, so core keeps no usage records"}
	}
	page := h.c.usage.Events(f, p.After, limit)
	out := protocol.UsagePage{Events: make([]protocol.UsageRecord, len(page.Events)), Next: page.Next, More: page.More}
	for i, e := range page.Events {
		if minor < protocol.UsageDetailsMinor {
			e.ChainModel = ""
			e.ReplyNote = ""
			e.PinnedAccount = ""
			e.CostEstimated = false
		}
		out.Events[i] = usageRecord(e)
	}
	return out, nil
}

func usageRecord(e usage.Event) protocol.UsageRecord {
	return protocol.UsageRecord{ServiceTier: e.ServiceTier, CostReason: e.CostReason, PaidExtra: e.PaidExtra, Seq: e.Seq, ID: e.ID, Timestamp: e.Timestamp, Endpoint: e.Endpoint, Stream: e.Stream, Model: e.Model,
		UpstreamModel: e.UpstreamModel, ServedModel: e.ServedModel, Provider: e.Provider, Account: e.Account, ChainStep: e.ChainStep, ChainModel: e.ChainModel,
		ReplyNote: e.ReplyNote, Why: e.Why, PinnedAccount: e.PinnedAccount,
		Attempts: e.Attempts, Tried: e.Tried, LeftOut: e.LeftOut, KeyID: e.KeyID, Label: e.Label, Package: e.Package, Device: e.Device, ClientIP: e.ClientIP,
		Failed: e.Failed, Status: e.Status, ErrorCode: e.ErrorCode, RetryAt: e.RetryAt, LatencyMS: e.LatencyMS, TTFTMS: e.TTFTMS, AccountKind: e.AccountKind,
		Tokens: protocol.UsageTokens(e.Tokens), CostUSD: e.CostUSD, CostMissing: e.CostMissing, CostSource: e.CostSource, CostEstimated: e.CostEstimated, Price: usagePrice(e.Price)}
}

func usagePrice(p *usage.AppliedPrice) *protocol.UsagePrice {
	if p == nil {
		return nil
	}
	return &protocol.UsagePrice{Model: p.Model, Source: p.Source, Input: p.Input, Output: p.Output, CacheRead: p.CacheRead,
		CacheWrite: p.CacheWrite, CacheWrite1h: p.CacheWrite1h, Reasoning: p.Reasoning, Above: p.Above, Multiplier: p.Multiplier, ToolsUSD: p.ToolsUSD, MediaUSD: p.MediaUSD}
}

func oneLine(s string) bool {
	return !strings.ContainsFunc(s, func(r rune) bool { return unicode.IsControl(r) || r == '\u2028' || r == '\u2029' })
}

func (h *hostCalls) notify(pkg string, params json.RawMessage) (any, *llm.Error) {
	var p protocol.Notify
	if e := decodeParams(params, &p); e != nil {
		return nil, e
	}
	switch {
	case strings.TrimSpace(p.Title) == "" || utf8.RuneCountInString(p.Title) > protocol.MaxNotifyTitle || !oneLine(p.Title):
		return nil, invalid("title must be one line of 1 to %d characters", protocol.MaxNotifyTitle)
	case utf8.RuneCountInString(p.Body) > protocol.MaxNotifyBody:
		return nil, invalid("body must be at most %d characters", protocol.MaxNotifyBody)
	}
	tone := cmp.Or(p.Tone, protocol.ToneInfo)
	switch tone {
	case protocol.ToneInfo, protocol.ToneGood, protocol.ToneWarn, protocol.ToneBad:
	default:
		return nil, invalid("tone must be %s, %s, %s or %s", protocol.ToneInfo, protocol.ToneGood, protocol.ToneWarn, protocol.ToneBad)
	}
	if p.Account != "" {
		if _, ok := h.accountView(p.Account); !ok {
			return nil, notFound(p.Account)
		}
	}
	n := management.Notification{Package: pkg, Title: scrub.Text(p.Title), Body: scrub.Text(p.Body), Tone: tone, Account: p.Account, At: time.Now().UTC()}
	if title, ok := h.titles.Load(pkg); ok {
		n.PackageTitle = title.(string)
	}
	n = h.notes.add(n, func(n management.Notification) {
		if err := h.c.events.Publish(management.EventNotification, n); err != nil {
			log.Printf("events: %v", err)
		}
	})
	return protocol.Notified{ID: n.ID}, nil
}

func (h *hostCalls) routingReset(pkg string, params json.RawMessage) (any, *llm.Error) {
	var p protocol.AccountRef
	if e := decodeParams(params, &p); e != nil {
		return nil, e
	}
	if p.Account == "" {
		return nil, invalid("account is missing")
	}
	s, release := h.c.acquire()
	defer release()
	a, ok := h.c.account(s, p.Account)
	if !ok {
		return nil, notFound(p.Account)
	}
	return protocol.RoutingReset{Cleared: h.c.state.Reset(a, time.Now())}, nil
}

func (h *hostCalls) emit(pkg string, params json.RawMessage) (any, *llm.Error) {
	var p protocol.Emit
	if e := decodeParams(params, &p); e != nil {
		return nil, e
	}
	if !protocol.ValidExtEventName(p.Event) {
		return nil, invalid("event must be 1 to 64 characters from a-z, 0-9, _ and -, starting with a letter")
	}
	if len(p.Data) > protocol.MaxEmitData {
		return nil, &llm.Error{Code: protocol.CodeTooLarge, Message: fmt.Sprintf("data is %d bytes, more than the %d an event may hold", len(p.Data), protocol.MaxEmitData)}
	}
	var data any
	if len(p.Data) > 0 {
		data = p.Data
	}
	if err := h.c.events.Publish(protocol.ExtEvent(pkg, p.Event), data); err != nil {
		return nil, &llm.Error{Code: llm.CodeInternal, Message: err.Error()}
	}
	return struct{}{}, nil
}

func (h *hostCalls) generate(ctx context.Context, pkg string, params json.RawMessage) (any, *llm.Error) {
	origin := h.c.LinkGeneration()
	var p protocol.GenerateCall
	if e := decodeParams(params, &p); e != nil {
		return nil, e
	}
	req := p.Request
	if req.Native != nil {
		native := *req.Native
		native.Headers = allowedNativeHeaders(native.Format, native.Headers)
		req.Native = &native
		if len(req.Items) == 0 {
			var e *llm.Error
			if req, e = nativeRequest(req); e != nil {
				return nil, e
			}
		}
	}
	switch {
	case strings.TrimSpace(req.Model) == "":
		return nil, invalid("request.model is missing")
	case len(req.Items) == 0:
		return nil, invalid("request.items is empty")
	}
	s, release := h.c.acquire()
	defer release()
	if p.Account != "" {
		if _, ok := h.c.account(s, p.Account); !ok {
			return nil, notFound(p.Account)
		}
	}
	req.Caller = ""
	start := time.Now()
	g := generation{rec: usage.Event{LinkGeneration: origin, ServiceTier: req.Options.ServiceTier, Timestamp: start.UTC(), Endpoint: PackageEndpoint, Stream: req.Stream, Model: req.Model, Package: pkg}, start: start}
	var caller route.Caller
	if p.Account != "" {
		caller = route.Everyone
	}
	rr := route.Request{LLM: req, Caller: caller, Pin: p.Account, Attempting: g.attempt, AttemptFailed: g.failed}
	ctx = server.WithRequestLink(ctx, origin)
	stream := s.Router.Generate(hooks.MadeBy(ctx, pkg), rr)
	defer stream.Close()
	out, e := g.collect(stream)
	rec := g.record(start, out, e)
	rec.PriceWith(func(model string) (usage.Price, bool) {
		return h.c.catalogue.PriceFor(catalogueOf(s.exts, rec.Provider), g.settings, model)
	}, s.Config.Models.Prices)
	if s.Usage != nil {
		rec.Seq = s.Usage.Add(rec)
	}
	h.c.requestFinished(rec)
	if e != nil {
		return nil, route.Brief(e)
	}
	return out, nil
}

func nativeRequest(req llm.Request) (llm.Request, *llm.Error) {
	format := req.Native.Format
	switch {
	case !slices.Contains(nativeonly.Formats(), format):
		return req, invalid("request.native.format must be %s for a request without items", strings.Join(nativeonly.Formats(), ", "))
	case format == llm.FormatGeminiGenerate && strings.TrimSpace(req.Model) == "":
		return req, invalid("request.model is missing: a %s body does not hold its model", format)
	}
	parsed, err := parseNativeBody(req)
	if err != nil {
		var le *llm.Error
		if errors.As(err, &le) {
			return req, invalid("request.native.body: %s", le.Message)
		}
		return req, invalid("request.native.body: %v", err)
	}
	parsed.Native.Headers = req.Native.Headers
	parsed.Native.Parsed = parsed.Native.Body
	if format != llm.FormatGeminiGenerate {
		parsed = route.Renamed(parsed, strings.TrimSpace(req.Model))
	}
	server.TakeThinkingSuffix(&parsed)
	parsed.DropPolicy = req.DropPolicy
	return parsed, nil
}

func parseNativeBody(req llm.Request) (llm.Request, error) {
	if req.Native.Format == llm.FormatOpenAIChat {
		var m map[string]json.RawMessage
		if json.Unmarshal(req.Native.Body, &m) == nil {
			_, messages := m["messages"]
			_, prompt := m["prompt"]
			if prompt && !messages {
				return openaichat.ParseCompletionsRequest(req.Native.Body)
			}
		}
	}
	return nativeonly.ParseBody(req)
}

var nativeHeaderNames = map[string][]string{
	llm.FormatOpenAIChat:        openaichat.Headers,
	llm.FormatAnthropicMessages: slices.Concat(anthropicmessages.Headers, anthropicmessages.ClientHeaders, anthropicmessages.ClaudeCodeHeaders),
	llm.FormatOpenAIResponses:   openairesponses.Headers,
}

func allowedNativeHeaders(format string, given map[string]string) map[string]string {
	var out map[string]string
	for _, k := range slices.Sorted(maps.Keys(given)) {
		v := given[k]
		i := slices.IndexFunc(nativeHeaderNames[format], func(n string) bool { return strings.EqualFold(n, k) })
		if i < 0 || strings.ContainsFunc(v, isControl) {
			continue
		}
		name := strings.ToLower(nativeHeaderNames[format][i])
		if _, kept := out[name]; kept {
			continue
		}
		if out == nil {
			out = map[string]string{}
		}
		out[name] = v
	}
	return out
}

func isControl(r rune) bool { return (r < 0x20 && r != '\t') || r == 0x7f }

type generation struct {
	rec      usage.Event
	start    time.Time
	settings json.RawMessage
	model    string
	attempts int
	open     bool
	begun    time.Time
	cur      llm.Tried
	tried    []llm.Tried
}

func (g *generation) attempt(a route.Attempt) {
	g.rec.Provider, g.rec.Account, g.rec.ChainStep, g.rec.Why = a.Extension, a.Account, a.Step, a.Why
	g.rec.ChainModel = a.ChainModel
	g.rec.PublicID, g.rec.AccountKind, g.settings = a.Public, a.Kind, a.Settings
	g.model = a.Model
	g.rec.SpendID = a.SpendID
	g.rec.PaidExtra = a.PaidExtra
	g.rec.UpstreamModel = ""
	if a.Model != g.rec.Model {
		g.rec.UpstreamModel = a.Model
	}
	g.attempts++
	g.open, g.begun, g.cur = true, time.Now(), llm.Tried{Account: a.Public, Provider: a.Extension, Model: a.Model}
}

func (g *generation) failed(t llm.Tried) {
	g.open = false
	g.addTried(usage.TimedAttempt(t, g.start, g.begun))
}

func (g *generation) addTried(t llm.Tried) {
	if len(g.tried) < maxGenerateTried {
		g.tried = append(g.tried, t)
		return
	}
	g.tried[maxGenerateTried-1] = t
}

func (g *generation) collect(stream route.Stream) (protocol.Generated, *llm.Error) {
	var text strings.Builder
	var out protocol.Generated
	for {
		ev := stream.Next()
		if g.rec.TTFTMS == nil && usage.FirstOutput(ev.Type) {
			ms := time.Since(g.start).Milliseconds()
			g.rec.TTFTMS = &ms
		}
		switch ev.Type {
		case llm.EventResponseStart:
			g.rec.NoteResponse(ev.Response)
			if ev.Response != nil && ev.Response.Model != "" {
				g.rec.ServedModel = ev.Response.Model
			}
		case llm.EventTextDelta:
			text.WriteString(ev.Delta)
			if text.Len() > server.MaxResponseBody {
				return out, &llm.Error{Code: llm.CodeUpstream, Message: fmt.Sprintf("the reply's text is larger than %d MiB, the most a generate call returns", server.MaxResponseBody>>20)}
			}
		case llm.EventFinish:
			if ev.Finish != nil {
				out.Finish = ev.Finish.Reason
			}
			out.Usage = ev.Usage
			g.rec.NoteCharges(ev.Usage, ev.Raw)
		case llm.EventError:
			if ev.Error == nil {
				return out, &llm.Error{Code: llm.CodeInternal, Message: "the request failed without an error"}
			}
			return out, ev.Error
		}
		if ev.Terminal() {
			break
		}
	}
	out.Account, out.Provider, out.Model, out.Text = g.rec.Account, g.rec.Provider, cmp.Or(g.rec.ServedModel, g.model, g.rec.Model), text.String()
	return out, nil
}

func (g *generation) record(start time.Time, out protocol.Generated, e *llm.Error) usage.Event {
	rec := g.rec
	result := "ok"
	if e != nil {
		result = route.ResultCode(e)
		rec.Provider = cmp.Or(rec.Provider, e.Paused)
	}
	if g.open {
		g.cur.Result = result
		if result != "ok" || g.attempts > 1 {
			g.addTried(usage.TimedAttempt(g.cur, g.start, g.begun))
		}
	}
	rec.Attempts, rec.Tried, rec.LatencyMS = g.attempts, g.tried, time.Since(start).Milliseconds()
	if rec.ServedModel == rec.Model {
		rec.ServedModel = ""
	}
	if e != nil {
		rec.Failed, rec.ErrorCode, rec.Status, rec.Tokens, rec.Reported = true, route.UsageCode(e), e.Status, usage.TokensOf(e.Usage), usage.ReportedCost(e.Usage)
		rec.PinnedAccount = e.PinnedAccount
		rec.Error, rec.RetryAt = usage.ErrorText(e.Message), server.RetryAt(e, e.Status, false, time.Now())
		return rec
	}
	rec.Status, rec.Tokens, rec.Reported = 200, usage.TokensOf(out.Usage), usage.ReportedCost(out.Usage)
	return rec
}

type notifications struct {
	mu   sync.Mutex
	seq  uint64
	kept []management.Notification
}

func (n *notifications) add(note management.Notification, publish func(management.Notification)) management.Notification {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.seq++
	note.ID = "n-" + strconv.FormatUint(n.seq, 10)
	n.kept = append(n.kept, note)
	if len(n.kept) > keptNotifications {
		n.kept = n.kept[len(n.kept)-keptNotifications:]
	}
	publish(note)
	return note
}

func (n *notifications) newestFirst() []management.Notification {
	n.mu.Lock()
	defer n.mu.Unlock()
	out := make([]management.Notification, len(n.kept))
	for i, note := range n.kept {
		out[len(n.kept)-1-i] = note
	}
	return out
}

func (c *Core) Notifications() []management.Notification { return c.calls.notes.newestFirst() }

type hostRate struct{ perMinute, burst int }

var hostRates = map[string]hostRate{
	protocol.HostStateGet:       {6000, 200},
	protocol.HostStatePut:       {6000, 200},
	protocol.HostStateDelete:    {6000, 200},
	protocol.HostStateList:      {6000, 200},
	protocol.HostAccountsList:   {600, 20},
	protocol.HostQuotaGet:       {600, 20},
	protocol.HostUsageQuery:     {600, 20},
	protocol.HostNotify:         {10, 10},
	protocol.HostGenerate:       {30, 5},
	protocol.HostRoutingReset:   {6, 5},
	protocol.HostEventsEmit:     {3000, 100},
	protocol.HostQuotaRefresh:   {60, 10},
	protocol.HostAccountsModels: {600, 20},
	protocol.HostQuotaHistory:   {60, 10},
}

type limitKey struct{ pkg, method string }

type limiter struct {
	mu      sync.Mutex
	now     func() time.Time
	buckets map[limitKey]time.Time
}

func (l *limiter) take(pkg, method string) *llm.Error {
	r, ok := hostRates[method]
	if !ok {
		return nil
	}
	every := time.Minute / time.Duration(r.perMinute)
	burst := every * time.Duration(r.burst-1)
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	k := limitKey{pkg, method}
	due := l.buckets[k]
	if due.Before(now) {
		due = now
	}
	if wait := due.Sub(now) - burst; wait > 0 {
		ms := int64((wait + time.Millisecond - 1) / time.Millisecond)
		return &llm.Error{Code: llm.CodeRateLimit, RetryAfterMS: ms,
			Message: fmt.Sprintf("%s may call %s %d times a minute, in bursts of %d; try again in %d ms", pkg, method, r.perMinute, r.burst, ms)}
	}
	l.buckets[k] = due.Add(every)
	return nil
}
