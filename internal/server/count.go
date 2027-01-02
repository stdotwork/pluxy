package server

import (
	"cmp"
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"sync/atomic"
	"time"

	"github.com/stdotwork/pluxy/internal/contrib"
	"github.com/stdotwork/pluxy/internal/host"
	"github.com/stdotwork/pluxy/internal/resources"
	"github.com/stdotwork/pluxy/internal/route"
	"github.com/stdotwork/pluxy/internal/tokenest"
	"github.com/stdotwork/pluxy/sdk/format/anthropicmessages"
	"github.com/stdotwork/pluxy/sdk/format/geminigenerate"
	"github.com/stdotwork/pluxy/sdk/llm"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

type countFormat struct {
	clientFormat
	format string
	reply  func(tokens int64) []byte
}

var messagesCount = countFormat{
	clientFormat: clientFormat{
		format:    llm.FormatAnthropicMessages,
		parse:     bodyOnly(anthropicmessages.ParseRequest),
		errorBody: anthropicmessages.ErrorResponse,
		headers:   messagesFormat.headers,
	},
	format: llm.FormatAnthropicMessages,
	reply: func(n int64) []byte {
		b, _ := json.Marshal(map[string]int64{"input_tokens": n})
		return b
	},
}

var geminiCount = countFormat{
	clientFormat: clientFormat{
		parse: func(r *http.Request, body []byte) (llm.Request, error) {
			model, _ := splitAction(r.PathValue("action"))
			var wrapped struct {
				GenerateContentRequest json.RawMessage `json:"generateContentRequest"`
			}
			inner := body
			if json.Unmarshal(body, &wrapped) == nil && len(wrapped.GenerateContentRequest) > 0 {
				inner = wrapped.GenerateContentRequest
			}
			req, err := geminigenerate.ParseRequest(model, false, inner)
			if err != nil {
				return req, err
			}
			req.Native.Body = append(json.RawMessage(nil), body...)
			return req, nil
		},
		errorBody:  geminigenerate.ErrorResponse,
		googleKeys: true,
	},
	format: llm.FormatGeminiGenerate,
	reply: func(n int64) []byte {
		b, _ := json.Marshal(map[string]any{"totalTokens": n, "promptTokensDetails": []any{map[string]any{"modality": "TEXT", "tokenCount": n}}})
		return b
	},
}

func serveCount(w http.ResponseWriter, r *http.Request, g *Generation, f countFormat, bindings *resources.Store) {
	if g.Count == nil {
		f.writeError(w, &llm.Error{Code: llm.CodeNotFound, Status: http.StatusNotFound, Message: "token counting is not served"})
		return
	}
	body, e, ok := readRequestBody(w, r)
	if !ok {
		g.cancelledUnread(w, r, f.clientFormat, time.Time{}, false)
		return
	}
	if e != nil {
		f.writeError(w, e)
		return
	}
	keepBody(r, body)
	if g.Contributions != nil {
		if r, body, e = g.bodyPhase(r, contrib.EntryCount, f.format, body); e != nil {
			f.writeError(w, e)
			return
		}
	}
	req, err := f.parse(r, body)
	if err != nil {
		f.writeError(w, asLLMError(err))
		return
	}
	req.Stream = false
	req.DropPolicy = g.Config.DropPolicy
	TakeThinkingSuffix(&req)
	f.nativeHeaders(r, &req)
	if g.Contributions != nil {
		if e := g.requestPhase(r.Context(), r, contrib.EntryCount, f.format, &req); e != nil {
			f.writeError(w, e)
			return
		}
	}

	r, t := requestTrace(r)
	if cancelledBeforeRouting(w, r, f.clientFormat, nil) {
		return
	}
	rr := g.routeRequest(r, req, body, nil)
	rr.Count = true
	used := usedResources(f.format, body)
	if f.format == llm.FormatAnthropicMessages {
		named := namedResources(f.format, body)
		g.keepToKeys(&rr, f.format, named)
		used = append(used, named...)
	}
	g.keepToHolders(&rr, used)
	pinned := false
	if rr.Pin == "" {
		if owner, ok := soleOwner(bindings, used); ok {
			rr.Pin, pinned = owner.Account, true
		}
	}
	var cannot atomic.Bool
	rr.Attempt = func(ctx context.Context, ext string, a protocol.Account, req llm.Request) route.Stream {
		return &countWatch{Stream: g.Count(ctx, ext, a, req), cannot: &cannot}
	}
	var served atomic.Pointer[route.Attempt]
	rr.Attempting = func(a route.Attempt) {
		served.Store(&a)
		t.attempt(a)
	}
	ctx := host.WithPayloadClient(r.Context(), askedModel(req), r.Header)
	var stream Stream = g.Router.Generate(ctx, rr)
	if pinned {
		stream = &lookupStream{Stream: stream, attempted: func() bool { return served.Load() != nil }, router: g.Router, pin: rr.Pin, pastHeld: true, unpinned: func(forget bool) Stream {
			if forget {
				forgetAll(bindings, used)
			}
			rr.Pin = ""
			return g.Router.Generate(ctx, rr)
		}}
	}
	if g.Contributions != nil {
		stream = g.replyPhase(r.Context(), r, contrib.EntryCount, req.Model, stream)
	}
	defer stream.Close()
	ev := stream.Next()
	t.setHeaders(w, g.Config.Routing.ExplainOn())
	if a := served.Load(); a != nil && ev.Type != llm.EventError {
		bindAll(bindings, used, resources.Owner{Account: a.Public})
	}
	var format string
	var replyHeaders map[string]string
	for ; !ev.Terminal(); ev = stream.Next() {
		if ev.Type == llm.EventResponseStart && ev.Response != nil {
			format = ev.Response.Format
			replyHeaders = ev.Response.Headers
		}
	}
	if ev.Type == llm.EventError {
		if (cannot.Load() || isCannotCount(ev.Error)) && g.Config.TokenCountEstimateOn() {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write(f.reply(tokenest.Request(req)))
			return
		}
		logFailure(r, ev.Error)
		f.writeError(w, t.explained(ev.Error))
		return
	}
	u := ev.Usage
	if u == nil || u.InputTokens == nil {
		e := &llm.Error{Code: llm.CodeExtensionProtocol, Message: "the extension's count reply has no input_tokens"}
		logFailure(r, e)
		f.writeError(w, e)
		return
	}
	out := f.reply(*u.InputTokens)
	if format == f.format && json.Valid(u.Raw) && len(u.Raw) > 0 && u.Raw[0] == '{' {
		out = u.Raw
	}
	f.writeRateLimitHeaders(w, replyHeaders)
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(out)
}

func (f clientFormat) nativeHeaders(r *http.Request, req *llm.Request) {
	if req.Native == nil {
		return
	}
	for _, h := range f.headers {
		if v := r.Header.Values(h); len(v) > 0 {
			if req.Native.Headers == nil {
				req.Native.Headers = map[string]string{}
			}
			req.Native.Headers[h] = strings.Join(v, ",")
		}
	}
}

const (
	countMethod              = "countTokens"
	embedContentMethod       = "embedContent"
	batchEmbedContentsMethod = "batchEmbedContents"

	batchGenerateContentMethod   = "batchGenerateContent"
	asyncBatchEmbedContentMethod = "asyncBatchEmbedContent"
)

func splitAction(action string) (model, method string) {
	if i := strings.LastIndexByte(action, ':'); i >= 0 {
		return action[:i], action[i+1:]
	}
	return action, ""
}

func geminiAction(w http.ResponseWriter, r *http.Request, g *Generation, bindings *resources.Store) {
	withServedGeminiCLIModel(r, g)
	model, method := splitAction(r.PathValue("action"))
	switch method {
	case countMethod:
		serveCount(w, r, g, geminiCount, bindings)
		return
	case embedContentMethod, batchEmbedContentsMethod:
		if strings.TrimSpace(model) == "" {
			geminiFormat.writeError(w, &llm.Error{Code: llm.CodeInvalidRequest, Status: http.StatusBadRequest, Scope: llm.ScopeRequest,
				Message: "model is required in the request path"})
			return
		}
		ep := geminiEmbedContentEndpoint
		if method == batchEmbedContentsMethod {
			ep = geminiBatchEmbedContentsEndpoint
		}
		serveEndpointWithModel(w, r, g, ep, model)
		return
	case batchGenerateContentMethod, asyncBatchEmbedContentMethod:
		version, _, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/"), "/")
		serveGeminiREST(w, r, g, bindings, version, "models/"+r.PathValue("action"), strings.TrimPrefix(model, "models/"))
		return
	}
	f := geminiFormat
	if q := r.URL.Query(); cmp.Or(q.Get("alt"), q.Get("$alt")) != "sse" {
		f = geminiArrayFormat
	}
	serve(w, r, g, f, bindings)
}

func isCannotCount(e *llm.Error) bool {
	return e != nil && e.Code == llm.CodeUnsupported && e.Scope != llm.ScopeRequest && len(e.Dropped) == 0
}

type countWatch struct {
	route.Stream
	cannot  *atomic.Bool
	notHere *atomic.Pointer[llm.Error]
}

func (s *countWatch) Next() llm.Event {
	ev := s.Stream.Next()
	switch {
	case ev.Type != llm.EventError:
	case s.notHere != nil && s.notHere.Load() != nil:
		s.cannot.Store(false)
	case isCannotCount(ev.Error):
		s.cannot.Store(true)
	}
	return ev
}
