package server

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/stdotwork/pluxy/internal/host"
	"github.com/stdotwork/pluxy/internal/resources"
	"github.com/stdotwork/pluxy/internal/route"
	"github.com/stdotwork/pluxy/sdk/llm"
	"github.com/stdotwork/pluxy/sdk/protocol"
	"github.com/stdotwork/pluxy/sdk/wirecase"
)

const (
	kindFile     = "file"
	kindUpload   = "upload"
	kindBatch    = "batch"
	kindResponse = "response"
	kindVideo    = "video"
	kindHome     = "home"

	geminiKindPrefix = "gemini."
	kindGeminiFile   = geminiKindPrefix + "files"

	geminiChannel = "gemini"
)

const (
	storedThirtyDays   = 30 * 24 * time.Hour
	googleFileLifetime = 48 * time.Hour
)

var resourceLifetimes = map[string]time.Duration{
	kindFile:       storedThirtyDays,
	kindUpload:     time.Hour,
	kindBatch:      storedThirtyDays,
	kindResponse:   storedThirtyDays,
	kindVideo:      videoJobLifetime,
	kindHome:       storedThirtyDays,
	kindGeminiFile: googleFileLifetime,
}

type binding struct {
	kind, id string
	expires  time.Time
}

const maxBoundReplyBytes = 4 << 20

func soleOwner(store *resources.Store, refs []binding) (resources.Owner, bool) {
	var owner resources.Owner
	found := false
	for _, ref := range refs {
		o, ok := store.Lookup(ref.kind, ref.id)
		switch {
		case !ok:
		case !found:
			owner, found = o, true
		case o.Account != owner.Account:
			return resources.Owner{}, false
		}
	}
	return owner, found
}

func (g *Generation) keepToKeys(rr *route.Request, format string, named []binding) {
	stored := map[string]string{llm.FormatAnthropicMessages: llm.FormatAnthropicREST, llm.FormatOpenAIChat: llm.FormatOpenAIREST, llm.FormatOpenAIResponses: llm.FormatOpenAIREST}[format]
	if stored == "" || !slices.ContainsFunc(named, func(b binding) bool { return b.kind == kindFile }) {
		return
	}
	also := rr.Serves
	keyOnly := func(extension, kind string) bool {
		return kind != "" && kind != protocol.CredentialAPIKey && slices.Contains(g.info(extension).KeyEndpointFormats, stored)
	}
	if !slices.ContainsFunc(g.Router.Accounts(), func(a route.Account) bool { return keyOnly(a.Extension, a.CredentialKind()) }) {
		return
	}
	rr.Serves = func(extension, kind string) bool {
		return (also == nil || also(extension, kind)) && !keyOnly(extension, kind)
	}
	rr.Only = cmp.Or(rr.Only, "it names an uploaded file, which only an API key account can read. Add an API key account in pluxy, or send the file in the request")
}

func (g *Generation) keepToHolders(rr *route.Request, refs []binding) {
	if i := slices.IndexFunc(refs, func(b binding) bool { return strings.HasPrefix(b.kind, geminiKindPrefix) }); i >= 0 {
		g.keepToGemini(rr, refs[i].id)
	}
}

func (g *Generation) keepToServers(rr *route.Request, format string) (onlyOthersServe bool) {
	also := rr.Serves
	serves := func(extension, kind string) bool {
		info := g.info(extension)
		return (len(info.EndpointFormats) == 0 || slices.Contains(info.EndpointFormats, format)) &&
			(kind == "" || kind == protocol.CredentialAPIKey || !slices.Contains(info.KeyEndpointFormats, format))
	}
	rr.Serves = func(extension, kind string) bool {
		return (also == nil || also(extension, kind)) && serves(extension, kind)
	}
	model := rr.LLM.Model
	mayServe := func(a route.Account) bool {
		return model == "" || len(a.Models) == 0 || slices.ContainsFunc(a.Models, func(m route.ModelEntry) bool { return m.Name == model || m.Alias == model })
	}
	if g.Router == nil {
		return false
	}
	accounts := g.Router.Accounts()
	others := slices.ContainsFunc(accounts, func(a route.Account) bool { return !serves(a.Extension, a.CredentialKind()) && mayServe(a) })
	if rr.Only == "" && others {
		rr.Only = "only an account whose extension serves " + format + " can serve it"
		if slices.ContainsFunc(accounts, func(a route.Account) bool {
			return !serves(a.Extension, a.CredentialKind()) && serves(a.Extension, protocol.CredentialAPIKey)
		}) {
			rr.Only = "a subscription does not include this, only an API key does. Add an API key account in pluxy"
		}
	}
	return others && !slices.ContainsFunc(accounts, func(a route.Account) bool { return serves(a.Extension, a.CredentialKind()) && mayServe(a) })
}

func (g *Generation) keepToGemini(rr *route.Request, uses string) {
	rr.Serves = func(extension, _ string) bool {
		return host.PayloadChannel(g.info(extension), extension) == geminiChannel
	}
	rr.Only = "only an account that serves the Gemini API can serve it"
	if uses != "" {
		rr.Only = "only an account that serves the Gemini API can use " + uses
	}
}

func bindAll(store *resources.Store, refs []binding, owner resources.Owner) {
	for _, ref := range refs {
		store.BindUntil(ref.kind, ref.id, owner, ref.expires)
	}
}

func forgetAll(store *resources.Store, refs []binding) {
	for _, ref := range refs {
		store.Forget(ref.kind, ref.id)
	}
}

func notIdempotent(method string) bool {
	return method == http.MethodPost || method == http.MethodPatch
}

func costsNothing(method string) bool {
	return method == http.MethodGet || method == http.MethodHead || method == http.MethodDelete
}

func notHereError(e *llm.Error) bool {
	return e != nil && e.Code == llm.CodeUnsupported && (e.Status == http.StatusNotFound || e.Status == http.StatusMethodNotAllowed)
}

func namedNotHere(e *llm.Error) bool {
	return e != nil && e.Code == llm.CodeUnsupported && e.Scope == llm.ScopeCredential && e.Retryable &&
		(e.Status == http.StatusNotFound || e.Status == http.StatusBadRequest)
}

func refusedByAccount(e *llm.Error) bool {
	return e != nil && e.Code == llm.CodeUnsupported && e.Status == 0 && e.Scope != llm.ScopeRequest
}

func continuesResponse(format string, body []byte) bool {
	return previousResponseID(format, body) != ""
}

type continuationMiss struct {
	extension string
	err       *llm.Error
}

func keepContinuationOnItsExtension(next route.AttemptFunc) route.AttemptFunc {
	var miss atomic.Pointer[continuationMiss]
	return func(ctx context.Context, extension string, a protocol.Account, req llm.Request) route.Stream {
		m := miss.Load()
		if m != nil && m.extension != extension {
			e := *m.err
			return failedTurn(&e)
		}
		if m != nil {
			req.DropPolicy = llm.DropReject
		}
		return &continuationWatch{Stream: next(ctx, extension, a, req), extension: extension, miss: &miss}
	}
}

type continuationWatch struct {
	route.Stream
	extension string
	miss      *atomic.Pointer[continuationMiss]
}

func (s *continuationWatch) Next() llm.Event {
	ev := s.Stream.Next()
	if ev.Type != llm.EventError {
		return ev
	}
	switch m := s.miss.Load(); {
	case m == nil && previousResponseNotHere(ev.Error):
		s.miss.Store(&continuationMiss{extension: s.extension, err: ev.Error})
	case m != nil && refusedByAccount(ev.Error):
		e := *m.err
		ev.Error = &e
	}
	return ev
}

func previousResponseNotHere(e *llm.Error) bool {
	if namedNotHere(e) {
		return true
	}
	var body struct {
		Error struct {
			Param string `json:"param"`
		} `json:"error"`
	}
	return e != nil && e.Status == http.StatusBadRequest && json.Unmarshal(e.Raw, &body) == nil && body.Error.Param == "previous_response_id"
}

type notHereWatch struct {
	Stream
	is      func(e *llm.Error) bool
	notHere *atomic.Pointer[llm.Error]
	refused *atomic.Pointer[llm.Error]
	failed  *atomic.Pointer[llm.Error]
}

func (s *notHereWatch) Next() llm.Event {
	ev := s.Stream.Next()
	switch {
	case ev.Type != llm.EventError:
	case s.is(ev.Error):
		s.notHere.Store(ev.Error)
	case refusedByAccount(ev.Error):
		s.refused.Store(ev.Error)
	case ev.Error.Code != llm.CodeUnsupported:
		s.failed.Store(ev.Error)
	}
	return ev
}

type lookupStream struct {
	Stream
	started   bool
	attempted func() bool
	router    *route.Router
	pin       string
	pastHeld  bool
	modelless func() Stream
	unpinned  func(forget bool) Stream
	notFound  func(e *llm.Error) *llm.Error
}

func (s *lookupStream) Next() llm.Event {
	ev := s.Stream.Next()
	if s.started {
		return ev
	}
	s.started = true
	if ev.Type == llm.EventError && s.modelless != nil && !s.attempted() && ev.Error.ProviderCode == "model_not_found" {
		s.Stream.Close()
		s.Stream = s.modelless()
		ev = s.Stream.Next()
	}
	if ev.Type == llm.EventError && s.unpinned != nil && !s.attempted() {
		reach := s.router.Reach(s.pin)
		if gone := reach == route.NeverRouted || pinnedAccountGone(ev.Error); gone || reach == route.RoutedOnceBack && s.pastHeld {
			s.Stream.Close()
			s.Stream = s.unpinned(gone)
			ev = s.Stream.Next()
		}
	}
	if ev.Type == llm.EventError && s.notFound != nil && nobodyHas(ev.Error) {
		ev.Error = s.notFound(ev.Error)
	}
	return ev
}

func pinnedAccountGone(e *llm.Error) bool {
	return e != nil && e.Code == llm.CodeNotFound && e.ProviderCode == route.ProviderAccountNotFound
}

func nobodyHas(e *llm.Error) bool {
	return e != nil && (e.ProviderCode == "auth_not_found" || notHereError(e))
}

func resourceNotFound(what string, from *llm.Error) *llm.Error {
	msg := fmt.Sprintf("no account has %s", what)
	if !xaiShaped(from.Raw) {
		msg = cmp.Or(from.Message, msg)
	}
	code := from.ProviderCode
	if code == "" && xaiShaped(from.Raw) {
		code = "not-found"
	}
	e := &llm.Error{Code: llm.CodeNotFound, Status: http.StatusNotFound, Scope: llm.ScopeRequest, ProviderCode: code, Message: msg, Raw: from.Raw}
	if from.Status == http.StatusMethodNotAllowed {
		e.Code, e.Status = llm.CodeInvalidRequest, from.Status
	}
	return e
}

type bindingStream struct {
	Stream
	collect bool
	sse     bool
	over    bool
	reply   []byte
	done    func(reply []byte)
}

func (s *bindingStream) Next() llm.Event {
	ev := s.Stream.Next()
	switch ev.Type {
	case llm.EventResponseStart:
		var start llm.EndpointReply
		if ev.Response != nil && json.Unmarshal(ev.Response.Raw, &start) == nil {
			s.collect = wirecase.IsJSON(start.ContentType)
			s.sse = wirecase.IsEventStream(start.ContentType)
		}
	case llm.EventNative:
		var chunk string
		if !s.collect && !s.sse || s.over || s.done == nil || json.Unmarshal(ev.Raw, &chunk) != nil {
			break
		}
		if len(s.reply)+len(chunk) > maxBoundReplyBytes {
			s.over, s.reply = true, nil
			break
		}
		s.reply = append(s.reply, chunk...)
		if s.sse {
			if data, ok := firstEventData(s.reply); ok {
				s.finish(data)
			}
		}
	case llm.EventFinish:
		if s.sse {
			s.reply = nil
		}
		s.finish(s.reply)
	}
	return ev
}

func (s *bindingStream) finish(reply []byte) {
	if s.done != nil {
		s.done(reply)
		s.done = nil
	}
	s.reply = nil
}

func firstEventData(stream []byte) ([]byte, bool) {
	var data [][]byte
	for {
		end := bytes.IndexAny(stream, "\r\n")
		if end < 0 {
			return nil, false
		}
		line := stream[:end]
		if stream[end] == '\r' && end+1 < len(stream) && stream[end+1] == '\n' {
			end++
		}
		stream = stream[end+1:]
		if len(line) == 0 && len(data) > 0 {
			return bytes.Join(data, []byte("\n")), true
		}
		if value, ok := bytes.CutPrefix(line, []byte("data:")); ok {
			data = append(data, bytes.TrimPrefix(value, []byte(" ")))
		}
	}
}

type jsonObject map[string]json.RawMessage

func readObject(reply []byte) jsonObject {
	var o jsonObject
	_ = json.Unmarshal(reply, &o)
	return o
}

func (o jsonObject) text(field string) string {
	var s string
	_ = json.Unmarshal(o[field], &s)
	return strings.TrimSpace(s)
}

func (o jsonObject) object(field string) jsonObject {
	return readObject(o[field])
}

func (o jsonObject) unixTime(field string) time.Time {
	var n int64
	if json.Unmarshal(o[field], &n) != nil || n <= 0 {
		return time.Time{}
	}
	return time.Unix(n, 0)
}

func (o jsonObject) list(field string) []jsonObject {
	var raw []json.RawMessage
	_ = json.Unmarshal(o[field], &raw)
	out := make([]jsonObject, 0, len(raw))
	for _, item := range raw {
		out = append(out, readObject(item))
	}
	return out
}

func bindStoredResponse(stream Stream, store *resources.Store, reply *llm.ResponseInfo, req llm.Request, a *route.Attempt) Stream {
	tr := reply.Translation
	if a == nil || reply.Format != llm.FormatOpenAIResponses || tr == nil || reply.ID == "" || notStored(req) {
		return stream
	}
	owner := resources.Owner{Account: a.Public, Model: req.Model}
	if tr.Passthrough {
		store.Bind(kindResponse, reply.ID, owner)
		return stream
	}
	if req.Options.ThinkingSuffix == "" || tr.From != reply.Format || tr.To != reply.Format || tr.Dropped() {
		return stream
	}
	return &storedResponseStream{Stream: stream, store: store, id: reply.ID, owner: owner}
}

type storedResponseStream struct {
	Stream
	store *resources.Store
	id    string
	owner resources.Owner
}

func (s *storedResponseStream) Next() llm.Event {
	ev := s.Stream.Next()
	if ev.Type == llm.EventFinish && confirmsStoredResponse(ev.Raw, s.id) {
		s.store.Bind(kindResponse, s.id, s.owner)
	}
	return ev
}

func confirmsStoredResponse(raw json.RawMessage, id string) bool {
	type response struct {
		ID, Object, Status string
		Store              *bool
	}
	var final struct {
		response
		Type     string
		Response response
	}
	if json.Unmarshal(raw, &final) != nil {
		return false
	}
	r := final.response
	switch final.Type {
	case "response.completed", "response.incomplete":
		r = final.Response
	case "":
	default:
		return false
	}
	return r.Object == "response" && r.ID == id && (r.Status == "completed" || r.Status == "incomplete") && (r.Store == nil || *r.Store)
}

func notStored(req llm.Request) bool {
	if req.Origin == nil || !bytes.Contains(req.Origin.Raw, []byte(`"store"`)) {
		return false
	}
	var fields struct {
		Store *bool `json:"store"`
	}
	return json.Unmarshal(req.Origin.Raw, &fields) == nil && fields.Store != nil && !*fields.Store
}

func bindField(kind, field string) func(reply []byte) []binding {
	return func(reply []byte) []binding {
		return []binding{{kind: kind, id: readObject(reply).text(field)}}
	}
}
