package server

import (
	"bytes"
	"cmp"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync/atomic"
	"time"

	"github.com/stdotwork/pluxy/next/internal/resources"
	"github.com/stdotwork/pluxy/next/internal/route"
	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/wirecase"
)

const (
	kindFile     = "file"
	kindUpload   = "upload"
	kindBatch    = "batch"
	kindResponse = "response"
	kindVideo    = "video"

	geminiKindPrefix = "gemini."
	kindGeminiFile   = geminiKindPrefix + "files"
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
	unpinned  func(forget bool) Stream
	notFound  func(e *llm.Error) *llm.Error
}

func (s *lookupStream) Next() llm.Event {
	ev := s.Stream.Next()
	if s.started {
		return ev
	}
	s.started = true
	if ev.Type == llm.EventError && s.unpinned != nil && !s.attempted() {
		if reach := s.router.Reach(s.pin); reach == route.NeverRouted || reach == route.RoutedOnceBack && s.pastHeld {
			s.Stream.Close()
			s.Stream = s.unpinned(reach == route.NeverRouted)
			ev = s.Stream.Next()
		}
	}
	if ev.Type == llm.EventError && s.notFound != nil && nobodyHas(ev.Error) {
		ev.Error = s.notFound(ev.Error)
	}
	return ev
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

func bindStoredResponse(store *resources.Store, reply *llm.ResponseInfo, req llm.Request, a *route.Attempt) {
	if a == nil || reply.Format != llm.FormatOpenAIResponses || reply.Translation == nil || !reply.Translation.Passthrough || notStored(req) {
		return
	}
	store.Bind(kindResponse, reply.ID, resources.Owner{Account: a.Account, Model: req.Model})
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
