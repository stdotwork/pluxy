package server

import (
	"cmp"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/stdotwork/pluxy/internal/contrib"
	"github.com/stdotwork/pluxy/internal/host"
	"github.com/stdotwork/pluxy/internal/resources"
	"github.com/stdotwork/pluxy/internal/route"
	"github.com/stdotwork/pluxy/internal/tokenest"
	"github.com/stdotwork/pluxy/sdk/format/geminigenerate"
	"github.com/stdotwork/pluxy/sdk/format/openaichat"
	"github.com/stdotwork/pluxy/sdk/format/openairesponses"
	"github.com/stdotwork/pluxy/sdk/llm"
	"github.com/stdotwork/pluxy/sdk/protocol"
	"github.com/stdotwork/pluxy/sdk/wirecase"
)

type endpoint struct {
	format        string
	headers       []string
	modelOptional bool
	form          bool
	defaultModel  string
	check         func(body map[string]json.RawMessage, fromForm bool) *llm.Error
	notJSON       string
	modelPrefix   string
	googleKeys    bool
	errorBody     func(e *llm.Error) (int, []byte)
	estimate      func(body []byte) ([]byte, *llm.Error)
	tidy          func(body []byte) []byte
	lookup        string
	continues     bool
	binds         func(reply []byte) []binding
	bindings      *resources.Store
	geminiOnly    bool
	replyURLs     func(body []byte, base string) []byte
	creates       bool
	listed        bool
}

var compactEndpoint = endpoint{
	format:  llm.FormatOpenAIResponsesCompact,
	headers: openairesponses.Headers,
	tidy:    openairesponses.ReplayOwnItems,
	check: func(body map[string]json.RawMessage, _ bool) *llm.Error {
		if string(body["stream"]) == "true" {
			return &llm.Error{Code: llm.CodeInvalidRequest, Status: http.StatusBadRequest, Scope: llm.ScopeRequest,
				Message: "Streaming not supported for compact responses"}
		}
		return nil
	},
}

var embeddingsEndpoint = endpoint{format: llm.FormatOpenAIEmbeddings, headers: openaichat.Headers}

var geminiEmbedContentEndpoint = endpoint{
	format:      llm.FormatGeminiEmbedContent,
	modelPrefix: "models/",
	googleKeys:  true,
	errorBody:   geminigenerate.ErrorResponse,
}

var geminiBatchEmbedContentsEndpoint = endpoint{
	format:      llm.FormatGeminiBatchEmbedContents,
	modelPrefix: "models/",
	googleKeys:  true,
	errorBody:   geminigenerate.ErrorResponse,
}

var alphaSearchEndpoint = endpoint{
	format:        llm.FormatCodexAlphaSearch,
	headers:       []string{"version", "user-agent", "session_id", "x-client-request-id"},
	modelOptional: true,
}

var inputTokensEndpoint = endpoint{
	format:  llm.FormatOpenAIResponsesInputTokens,
	headers: openairesponses.Headers,
	tidy:    openairesponses.ReplayOwnItems,
	estimate: func(body []byte) ([]byte, *llm.Error) {
		req, err := openairesponses.ParseRequest(body)
		if err != nil {
			return nil, asLLMError(err)
		}
		n := tokenest.Request(req)
		reply, err := json.Marshal(map[string]any{
			"object":       "response.input_tokens",
			"input_tokens": n,
		})
		if err != nil {
			return nil, &llm.Error{Code: llm.CodeInternal, Message: err.Error()}
		}
		return reply, nil
	},
}

var interactionsEndpoint = endpoint{
	format:        llm.FormatGeminiInteractions,
	headers:       []string{"api-revision"},
	modelOptional: true,
	notJSON:       "invalid JSON body",
	modelPrefix:   "models/",
	googleKeys:    true,
	errorBody:     interactionsError,
	binds:         madeInteraction,
	geminiOnly:    true,
	check: func(body map[string]json.RawMessage, _ bool) *llm.Error {
		bad := func(msg string) *llm.Error {
			return &llm.Error{Code: llm.CodeInvalidRequest, Status: http.StatusBadRequest, Scope: llm.ScopeRequest, Message: msg}
		}
		named := func(k string) bool {
			var v string
			_ = json.Unmarshal(body[k], &v)
			return strings.TrimSpace(v) != ""
		}
		if named("model") == named("agent") {
			return bad("request requires exactly one of model or agent")
		}
		if s, ok := body["stream"]; ok && string(s) != "true" && string(s) != "false" {
			return bad("stream must be a boolean")
		}
		return nil
	},
}

func interactionsError(e *llm.Error) (int, []byte) {
	if len(e.Raw) > 0 && e.ProviderCode != "" {
		return geminigenerate.ErrorResponse(e)
	}
	return openaichat.ErrorResponse(e)
}

var endpointRoutes = map[string]endpoint{
	"/v1/responses/compact":                compactEndpoint,
	"/v1/responses/input_tokens":           inputTokensEndpoint,
	"/backend-api/codex/responses/compact": compactEndpoint,
	"/v1/alpha/search":                     alphaSearchEndpoint,
	"/backend-api/codex/alpha/search":      alphaSearchEndpoint,
	"/v1/images/generations":               imagesGenerationsEndpoint,
	"/v1/images/edits":                     imagesEditsEndpoint,
	"/v1/audio/speech":                     audioSpeechEndpoint,
	"/v1/audio/transcriptions":             audioTranscriptionsEndpoint,
	"/v1/audio/translations":               audioTranslationsEndpoint,
	"/v1/embeddings":                       embeddingsEndpoint,
	"/v1beta/interactions":                 interactionsEndpoint,
	"/v1/videos/generations":               videoCreateEndpoint(llm.FormatXAIVideosGenerations),
	"/v1/videos/edits":                     videoContinueEndpoint(llm.FormatXAIVideosEdits),
	"/v1/videos/extensions":                videoContinueEndpoint(llm.FormatXAIVideosExtensions),
	"/v1/interactions":                     interactionsEndpoint,
}

func serveEndpoint(w http.ResponseWriter, r *http.Request, g *Generation, ep endpoint) {
	serveEndpointWithModel(w, r, g, ep, "")
}

func serveEndpointWithModel(w http.ResponseWriter, r *http.Request, g *Generation, ep endpoint, pathModel string) {
	arrived := time.Now()
	f := clientFormat{errorBody: ep.errorBody}
	if g.Endpoint == nil {
		f.writeError(w, &llm.Error{Code: llm.CodeNotFound, Status: http.StatusNotFound, Message: "this endpoint is not served"})
		return
	}
	body, e, ok := readRequestBody(w, r)
	if !ok {
		g.cancelledUnread(w, r, f, arrived, true)
		return
	}
	if e != nil {
		f.writeError(w, e)
		return
	}
	keepBody(r, body)
	fromForm := false
	if ep.form {
		switch ct := r.Header.Get("Content-Type"); {
		case wirecase.IsMediaType(ct, "application/json"):
		case wirecase.IsMediaType(ct, "multipart/form-data") || strings.TrimSpace(ct) == "":
			form, e := formJSON(ct, body)
			if e != nil {
				f.writeError(w, e)
				return
			}
			body, fromForm = form, true
		default:
			f.writeError(w, &llm.Error{Code: llm.CodeInvalidRequest, Status: http.StatusBadRequest, Scope: llm.ScopeRequest,
				Message: fmt.Sprintf("Invalid request: unsupported Content-Type %q", ct)})
			return
		}
	}
	if g.Contributions != nil {
		if r, body, e = g.bodyPhase(r, contrib.EntryEndpoint, ep.format, body); e != nil {
			f.writeError(w, e)
			return
		}
	}
	if ep.tidy != nil {
		body = ep.tidy(body)
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(body, &fields) != nil || fields == nil {
		msg := cmp.Or(ep.notJSON, "the request body is not a JSON object")
		f.writeError(w, &llm.Error{Code: llm.CodeInvalidRequest, Status: http.StatusBadRequest, Scope: llm.ScopeRequest, Message: msg})
		return
	}
	if ep.check != nil {
		if e := ep.check(fields, fromForm); e != nil {
			f.writeError(w, e)
			return
		}
	}
	model := pathModel
	if model == "" {
		_ = json.Unmarshal(fields["model"], &model)
	}
	if rest, ok := strings.CutPrefix(strings.TrimSpace(model), ep.modelPrefix); ok && ep.modelPrefix != "" && rest != "" {
		model = rest
	}
	pin := namedResources(ep.format, body)
	if strings.TrimSpace(model) == "" {
		model = ep.defaultModel
		if ep.continues && len(pin) > 0 {
			model = ""
		}
	}
	routeEndpoint(w, r, g, ep, endpointCall{arrived: arrived, body: body, model: model, stream: string(fields["stream"]) == "true", pin: pin,
		uses: usedResources(ep.format, body), once: ep.creates || ep.format == llm.FormatGeminiInteractions && backgroundRequested(body)})
}

type endpointCall struct {
	arrived    time.Time
	body       []byte
	model      string
	stream     bool
	resourceID string
	what       string
	pin        []binding
	uses       []binding
	forgets    bool
	refusal    string
	once       bool
}

func routeEndpoint(w http.ResponseWriter, r *http.Request, g *Generation, ep endpoint, c endpointCall) {
	f := clientFormat{errorBody: ep.errorBody}
	req := llm.Request{Model: c.model, Stream: c.stream, Native: &llm.Native{Format: ep.format, Body: c.body}, DropPolicy: g.Config.DropPolicy}
	TakeThinkingSuffix(&req)
	clientFormat{headers: ep.headers}.nativeHeaders(r, &req)
	if g.Contributions != nil {
		if e := g.requestPhase(r.Context(), r, contrib.EntryEndpoint, ep.format, &req); e != nil {
			f.writeError(w, e)
			return
		}
	}

	r, t := requestTrace(r)
	pin := c.pin
	if ep.lookup != "" {
		pin = []binding{{kind: ep.lookup, id: c.resourceID}}
	}
	owners := slices.Concat(pin, c.uses)
	var bound resources.Owner
	boundPin := false
	if strings.TrimSpace(r.Header.Get(PinHeader)) == "" {
		bound, boundPin = soleOwner(ep.bindings, owners)
	}
	namesJob := ep.continues && len(c.pin) > 0
	named := req.Model
	if namesJob && req.Model == "" {
		req.Model = bound.Model
	}
	metered := req
	if len(pin) > 0 {
		metered.Model = cmp.Or(req.Model, bound.Model)
	}
	m := g.startMeter(r, c.arrived, metered, clientToken(r, ep.googleKeys))
	if m != nil {
		m.untimed = true
	}
	if cancelledBeforeRouting(w, r, f, m) {
		return
	}
	rr := g.routeRequest(r, req, c.body, m)
	if ep.geminiOnly {
		g.keepToGemini(&rr, "")
	}
	g.keepToHolders(&rr, owners)
	var cannot atomic.Bool
	if g.keepToServers(&rr, ep.format) && ep.estimate != nil {
		cannot.Store(true)
	}
	if boundPin {
		rr.Pin = bound.Account
	}
	home := []binding{{kind: kindHome, id: ep.format + " " + tenant(r)}}
	atHome := ep.listed && rr.Pin == ""
	if atHome {
		if owner, ok := soleOwner(ep.bindings, home); ok {
			rr.Prefer = owner.Account
		}
	}
	var notHere, refused, failed atomic.Pointer[llm.Error]
	rest := ep.lookup != "" || ep.continues || storesResources(ep.format)
	findsOwner := rest || len(pin) > 0
	isNotHere := notHereError
	if !rest {
		isNotHere = namedNotHere
	}
	rr.Attempt = func(ctx context.Context, ext string, a protocol.Account, req llm.Request) route.Stream {
		var s route.Stream = g.Endpoint(ctx, ext, a, req)
		if !findsOwner {
			return &countWatch{Stream: s, cannot: &cannot}
		}
		return &countWatch{Stream: &notHereWatch{Stream: s, is: isNotHere, notHere: &notHere, refused: &refused, failed: &failed}, cannot: &cannot, notHere: &notHere}
	}
	if continuesResponse(ep.format, c.body) {
		rr.Attempt = keepContinuationOnItsExtension(rr.Attempt)
	}
	rr.Endpoint = true
	rr.AnyModel = ep.modelOptional || namesJob
	rr.EveryKind = ep.lookup != "" || namesJob
	rr.ReadOnly = ep.lookup != "" && r.Method == http.MethodGet
	rr.Free = costsNothing(r.Method)
	rr.Once = c.once || storesResources(ep.format) && notIdempotent(r.Method)
	var served atomic.Pointer[route.Attempt]
	outcome := createOutcomeOf(r)
	rr.Attempting = func(a route.Attempt) {
		outcome.attempt()
		t.attempt(a)
		m.attempt(a, t.id)
		served.Store(&a)
	}
	rr.AttemptFailed = m.attemptFailed
	ctx := host.WithPayloadClient(r.Context(), askedModel(req), r.Header)
	ownerModel := metered.Model
	var stream Stream = g.Router.Generate(ctx, rr)
	if boundPin || findsOwner {
		ls := &lookupStream{Stream: stream, attempted: func() bool { return served.Load() != nil }, router: g.Router, pin: rr.Pin, pastHeld: len(pin) == 0}
		if boundPin && namesJob && named == "" && req.Model != "" {
			ls.modelless = func() Stream {
				rr.LLM.Model, ownerModel = "", ""
				return g.Router.Generate(ctx, rr)
			}
		}
		if boundPin {
			ls.unpinned = func(forget bool) Stream {
				if forget {
					forgetAll(ep.bindings, owners)
				}
				rr.Pin, rr.LLM.Model, ownerModel = "", named, named
				return g.Router.Generate(ctx, rr)
			}
		}
		if findsOwner {
			what := cmp.Or(c.what, "this resource")
			ls.notFound = func(e *llm.Error) *llm.Error {
				if from := failed.Load(); from != nil {
					return from
				}
				if from := notHere.Load(); from != nil {
					return resourceNotFound(what, from)
				}
				if from := refused.Load(); from != nil && from.ProviderCode == openairesponses.CodePreviousResponseNotFound {
					e := *from
					e.Status = http.StatusBadRequest
					return &e
				}
				if from := refused.Load(); from != nil && c.refusal != "" {
					return &llm.Error{Code: llm.CodeUnsupported, Status: http.StatusBadRequest, Scope: llm.ScopeRequest,
						Message: c.refusal + ": " + from.Message}
				}
				return e
			}
		}
		stream = ls
	}
	if ep.lookup != "" || ep.binds != nil || len(c.uses) > 0 {
		stream = &bindingStream{Stream: stream, done: func(reply []byte) {
			a := served.Load()
			if a == nil {
				return
			}
			owner := resources.Owner{Account: a.Public, Model: ownerModel}
			switch {
			case ep.lookup != "" && c.forgets:
				ep.bindings.Forget(ep.lookup, c.resourceID)
			case ep.lookup != "":
				ep.bindings.Bind(ep.lookup, c.resourceID, owner)
			}
			if c.forgets {
				return
			}
			bindAll(ep.bindings, c.uses, owner)
			if atHome {
				bindAll(ep.bindings, home, owner)
			}
			if ep.binds != nil {
				bindAll(ep.bindings, ep.binds(reply), owner)
			}
		}}
	}
	stream = meterStream(stream, m)
	if g.Contributions != nil {
		stream = g.replyPhase(r.Context(), r, contrib.EntryEndpoint, req.Model, stream)
	}
	var atCore func([]byte) []byte
	if ep.replyURLs != nil && r.Host != "" {
		base := clientOrigin(g.Config.trusted, r) + "/v1"
		atCore = func(body []byte) []byte { return ep.replyURLs(body, base) }
	}
	writeEndpointReplyFor(w, r, stream, ep, f, m, c.body, atCore, &cannot, g.Config.TokenCountEstimateOn(), g.Config.Routing.ExplainOn())
}

func writeEndpointReply(w http.ResponseWriter, r *http.Request, stream Stream, format string, f clientFormat, m *meter, explain bool) {
	writeEndpointReplyFor(w, r, stream, endpoint{format: format}, f, m, nil, nil, nil, false, explain)
}

func writeEndpointReplyFor(w http.ResponseWriter, r *http.Request, stream Stream, ep endpoint, f clientFormat, m *meter, body []byte, atCore func([]byte) []byte, cannot *atomic.Bool, estimateOn, explain bool) {
	r, t := requestTrace(r)
	defer stream.Close()
	fail := func(e *llm.Error) {
		createOutcomeOf(r).failed(e)
		logFailure(r, e)
		m.fail(e, f.writeError(w, stopsCodex(r, t.explained(e))))
	}

	ev := stream.Next()
	t.setHeaders(w, explain)
	if ev.Type == llm.EventError {
		if ep.estimate != nil && cannot != nil && cannot.Load() && estimateOn {
			reply, e := ep.estimate(body)
			if e != nil {
				fail(e)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(reply)
			m.finish(llm.Event{})
			return
		}
		fail(ev.Error)
		return
	}
	var reply llm.EndpointReply
	if ev.Type != llm.EventResponseStart || ev.Response == nil || json.Unmarshal(ev.Response.Raw, &reply) != nil || reply.ContentType == "" {
		fail(&llm.Error{Code: llm.CodeExtensionProtocol, Message: "the extension's endpoint reply does not start with its content type"})
		return
	}
	if e := refuseReplyStatus(reply.Status); e != nil {
		fail(e)
		return
	}
	status := http.StatusOK
	if llm.EndpointReplyStatusOK(reply.Status) {
		status = cmp.Or(reply.Status, http.StatusOK)
	}
	noBody := status == http.StatusNoContent
	if ev.Response.Format != ep.format {
		fail(&llm.Error{Code: llm.CodeExtensionProtocol, Message: fmt.Sprintf("the extension answered a %s request with a %s reply", ep.format, ev.Response.Format)})
		return
	}
	logTranslation(r, ev.Response.Translation, nil)
	sse := wirecase.IsEventStream(reply.ContentType)
	comments := sse && !noBody && ep.format != llm.FormatGeminiInteractions && ep.format != llm.FormatGeminiREST && !storesResources(ep.format)
	binary := llm.EndpointBodyIsBase64(ep.format, reply.ContentType)
	var decoded base64Pieces
	rc := http.NewResponseController(w)
	w.Header().Set("Content-Type", reply.ContentType)
	if sse {
		defer limitCancelledStreamWrites(r.Context(), rc)()
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("X-Accel-Buffering", "no")
	}
	if disposition := reply.Headers["content-disposition"]; headerValueOK(disposition) {
		w.Header().Set("Content-Disposition", disposition)
	}
	w.WriteHeader(status)
	if m != nil {
		m.sent = status
	}
	renamed := newReplyBody(t.replyModel, atCore, reply.ContentType)
	var out io.Writer = w
	flush := rc.Flush
	var ka *keepAlive
	if noBody {
		out = io.Discard
	}
	if comments {
		ka = startKeepAlive(w, rc, keepAliveComment)
		defer ka.stop()
		out, flush = ka, ka.Flush
	}
	for {
		ev = stream.Next()
		switch ev.Type {
		case llm.EventNative:
			var chunk string
			if json.Unmarshal(ev.Raw, &chunk) != nil {
				e := &llm.Error{Code: llm.CodeExtensionProtocol, Message: "an endpoint reply's body piece is not a JSON string"}
				logFailure(r, e)
				m.fail(e, status)
				return
			}
			data := []byte(chunk)
			if binary {
				var err error
				if data, err = decoded.next(chunk); err != nil {
					e := &llm.Error{Code: llm.CodeExtensionProtocol, Message: "a binary reply's body piece is not base64"}
					logFailure(r, e)
					m.fail(e, status)
					return
				}
			}
			if renamed != nil {
				if data = renamed.add(data); len(data) == 0 {
					continue
				}
			}
			if _, err := out.Write(data); err != nil {
				m.fail(&llm.Error{Code: llm.CodeCancelled}, status)
				return
			}
			if sse {
				if err := flush(); err != nil {
					m.fail(&llm.Error{Code: llm.CodeCancelled}, status)
					return
				}
			}
		case llm.EventFinish:
			if ka != nil {
				ka.finish()
			}
			if binary && decoded.pending != "" {
				e := &llm.Error{Code: llm.CodeExtensionProtocol, Message: "a binary reply's body ends inside a base64 group"}
				logFailure(r, e)
				m.fail(e, status)
				return
			}
			if rest := renamed.rest(); len(rest) > 0 {
				if _, err := out.Write(rest); err != nil {
					m.fail(&llm.Error{Code: llm.CodeCancelled}, status)
					return
				}
			}
			m.finish(ev)
			return
		case llm.EventError:
			if ka != nil {
				ka.finish()
			}
			logFailure(r, ev.Error)
			if rest := renamed.rest(); len(rest) > 0 {
				_, _ = out.Write(rest)
			}
			if sse {
				_, body := openaichat.ErrorResponse(ev.Error)
				_, _ = fmt.Fprintf(out, "event: error\ndata: %s\n\n", body)
				_ = flush()
			}
			m.fail(ev.Error, status)
			return
		default:
			e := &llm.Error{Code: llm.CodeExtensionProtocol, Message: fmt.Sprintf("an endpoint reply carries a %s event", ev.Type)}
			logFailure(r, e)
			m.fail(e, status)
			return
		}
	}
}

type base64Pieces struct{ pending string }

func (d *base64Pieces) next(piece string) ([]byte, error) {
	s := d.pending + piece
	n := len(s) - len(s)%4
	d.pending = s[n:]
	return base64.StdEncoding.DecodeString(s[:n])
}

const maxReplyHeaderValue = 1024

func headerValueOK(v string) bool {
	if v == "" || len(v) > maxReplyHeaderValue {
		return false
	}
	for i := 0; i < len(v); i++ {
		if c := v[i]; c < 0x20 && c != '\t' || c == 0x7f {
			return false
		}
	}
	return true
}

func refuseReplyStatus(status int) *llm.Error {
	if status != 0 && (status < 200 || status > 299) {
		return &llm.Error{Code: llm.CodeExtensionProtocol, Message: fmt.Sprintf("the extension's endpoint reply has status %d, not a 2xx", status)}
	}
	return nil
}
