package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync/atomic"
	"time"

	"github.com/stdotwork/pluxy/next/format/openaichat"
	"github.com/stdotwork/pluxy/next/internal/resources"
	"github.com/stdotwork/pluxy/next/internal/route"
	"github.com/stdotwork/pluxy/next/llm"
)

const defaultVideoModel = "grok-imagine-video"

const videoJobLifetime = 24 * time.Hour

type resource struct {
	kind    string
	idField string
}

const maxCreatedReplyBytes = 64 << 10

var xaiVideo = resource{kind: "xai.video", idField: "request_id"}

var videoCreateHeaders = []string{"x-idempotency-key"}

func videoCreateEndpoint(format string) endpoint {
	return endpoint{format: format, headers: videoCreateHeaders, defaultModel: defaultVideoModel, errorBody: xaiErrorBody, creates: &xaiVideo}
}

var videoRetrieveEndpoint = endpoint{format: llm.FormatXAIVideosRetrieve, modelOptional: true, errorBody: xaiErrorBody, retrieves: &xaiVideo}

const videoRetrievePattern = "GET /v1/videos/{request_id}"

func serveVideoRetrieve(w http.ResponseWriter, r *http.Request, g *Generation, ep endpoint) {
	arrived := time.Now()
	f := clientFormat{errorBody: ep.errorBody}
	if g.Endpoint == nil {
		f.writeError(w, &llm.Error{Code: llm.CodeNotFound, Status: http.StatusNotFound, Message: "this endpoint is not served"})
		return
	}
	id := strings.TrimSpace(r.PathValue("request_id"))
	if id == "" || len(id) > resources.MaxIDBytes {
		f.writeError(w, &llm.Error{Code: llm.CodeInvalidRequest, Status: http.StatusBadRequest, Scope: llm.ScopeRequest, Message: "the video request_id is empty or too long"})
		return
	}
	body, err := json.Marshal(map[string]string{"request_id": id})
	if err != nil {
		f.writeError(w, &llm.Error{Code: llm.CodeInternal, Message: err.Error()})
		return
	}
	keepBody(r, body)
	routeEndpoint(w, r, g, ep, endpointCall{arrived: arrived, body: body, resourceID: id})
}

func xaiErrorBody(e *llm.Error) (int, []byte) {
	status, body := openaichat.ErrorResponse(e)
	if e.UsageLimit == nil && xaiShaped(e.Raw) {
		return status, e.Raw
	}
	return status, body
}

func xaiShaped(raw json.RawMessage) bool {
	var b struct {
		Error json.RawMessage `json:"error"`
	}
	return len(raw) > 0 && json.Unmarshal(raw, &b) == nil && strings.HasPrefix(string(b.Error), `"`)
}

func notHereError(e *llm.Error) bool {
	return e != nil && e.Code == llm.CodeUnsupported && e.Status == http.StatusNotFound
}

type notHereWatch struct {
	Stream
	notHere *atomic.Pointer[llm.Error]
	failed  *atomic.Pointer[llm.Error]
}

func (s *notHereWatch) Next() llm.Event {
	ev := s.Stream.Next()
	switch {
	case ev.Type != llm.EventError:
	case notHereError(ev.Error):
		s.notHere.Store(ev.Error)
	case ev.Error.Code != llm.CodeUnsupported:
		s.failed.Store(ev.Error)
	}
	return ev
}

type createdStream struct {
	Stream
	idField string
	reply   []byte
	created func(id string)
}

func (s *createdStream) Next() llm.Event {
	ev := s.Stream.Next()
	switch ev.Type {
	case llm.EventNative:
		var chunk string
		if len(s.reply) <= maxCreatedReplyBytes && json.Unmarshal(ev.Raw, &chunk) == nil {
			s.reply = append(s.reply, chunk...)
		}
	case llm.EventFinish:
		var fields map[string]json.RawMessage
		var id string
		if json.Unmarshal(s.reply, &fields) == nil && json.Unmarshal(fields[s.idField], &id) == nil {
			s.created(strings.TrimSpace(id))
		}
	}
	return ev
}

type lookupStream struct {
	Stream
	id        string
	started   bool
	notHere   *atomic.Pointer[llm.Error]
	failed    *atomic.Pointer[llm.Error]
	attempted func() bool
	unpinned  func() Stream
	found     func()
}

func (s *lookupStream) Next() llm.Event {
	ev := s.Stream.Next()
	if !s.started {
		s.started = true
		if ev.Type == llm.EventError && s.unpinned != nil && !s.attempted() && pinnedAccountGone(ev.Error) {
			s.Stream.Close()
			s.Stream = s.unpinned()
			ev = s.Stream.Next()
		}
		if ev.Type == llm.EventError && nobodyHas(ev.Error) {
			if e := s.failed.Load(); e != nil {
				ev.Error = e
			} else if e := s.notHere.Load(); e != nil {
				ev.Error = videoNotFound(s.id, e)
			}
		}
	}
	if ev.Type == llm.EventFinish {
		s.found()
	}
	return ev
}

func pinnedAccountGone(e *llm.Error) bool {
	return e != nil && e.Code == llm.CodeNotFound && e.ProviderCode == route.ProviderAccountNotFound
}

func nobodyHas(e *llm.Error) bool {
	return e != nil && (e.ProviderCode == "auth_not_found" || notHereError(e))
}

func videoNotFound(id string, from *llm.Error) *llm.Error {
	msg := fmt.Sprintf("no account has video request %q", id)
	raw := from.Raw
	if !xaiShaped(raw) {
		raw, _ = json.Marshal(map[string]string{"code": "not-found", "error": msg})
	}
	code := from.ProviderCode
	if code == "" {
		code = "not-found"
	}
	return &llm.Error{Code: llm.CodeNotFound, Status: http.StatusNotFound, Scope: llm.ScopeRequest, ProviderCode: code, Message: msg, Raw: raw}
}
