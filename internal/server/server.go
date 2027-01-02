package server

import (
	"cmp"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/stdotwork/pluxy/internal/contrib"
	"github.com/stdotwork/pluxy/internal/host"
	"github.com/stdotwork/pluxy/internal/mcpserver"
	"github.com/stdotwork/pluxy/internal/quotasource"
	"github.com/stdotwork/pluxy/internal/resources"
	"github.com/stdotwork/pluxy/internal/route"
	"github.com/stdotwork/pluxy/internal/usage"
	"github.com/stdotwork/pluxy/internal/zstd"
	"github.com/stdotwork/pluxy/management"
	"github.com/stdotwork/pluxy/sdk"
	"github.com/stdotwork/pluxy/sdk/bounded"
	"github.com/stdotwork/pluxy/sdk/format/anthropicmessages"
	"github.com/stdotwork/pluxy/sdk/format/geminigenerate"
	"github.com/stdotwork/pluxy/sdk/format/openaichat"
	"github.com/stdotwork/pluxy/sdk/format/openairesponses"
	"github.com/stdotwork/pluxy/sdk/llm"
	"github.com/stdotwork/pluxy/sdk/protocol"
	"github.com/stdotwork/pluxy/sdk/wirecase"
)

const MaxRequestBody = 32 << 20

const drainedRequestBody = 256 << 20

const MaxResponseBody = llm.MaxNonStreamedReplyBytes

var replyLimit = MaxResponseBody

type Stream interface {
	Next() llm.Event
	Close()
}

type clientFormat struct {
	format       string
	parse        func(r *http.Request, body []byte) (llm.Request, error)
	stream       func(w io.Writer, req llm.Request) eventWriter
	aggregate    func(req llm.Request) aggregator
	errorBody    func(e *llm.Error) (int, []byte)
	headers      []string
	streamType   string
	googleKeys   bool
	uploadChunks bool
	noKeepAlive  bool
}

func markParsed(req *llm.Request) {
	if req.Native != nil {
		req.Native.Parsed = req.Native.Body
	}
}

func bodyOnly(parse func(body []byte) (llm.Request, error)) func(*http.Request, []byte) (llm.Request, error) {
	return func(_ *http.Request, body []byte) (llm.Request, error) { return parse(body) }
}

type eventWriter interface{ Write(ev llm.Event) error }

type aggregator interface {
	Add(ev llm.Event)
	Size() int
	Response() ([]byte, error)
}

type lossReporter interface{ Losses() []llm.Loss }

var chatFormat = clientFormat{
	format: llm.FormatOpenAIChat,
	parse:  bodyOnly(openaichat.ParseRequest),
	stream: func(w io.Writer, req llm.Request) eventWriter {
		return openaichat.NewStreamWriter(w, req.StreamUsage)
	},
	aggregate: func(llm.Request) aggregator { return openaichat.NewAggregator() },
	headers:   openaichat.Headers,
}

var completionsFormat = clientFormat{
	format: llm.FormatOpenAIChat,
	parse:  bodyOnly(openaichat.ParseCompletionsRequest),
	stream: func(w io.Writer, req llm.Request) eventWriter {
		return openaichat.NewCompletionsStreamWriter(w, req.StreamUsage)
	},
	aggregate: func(llm.Request) aggregator { return openaichat.NewCompletionsAggregator() },
	headers:   openaichat.Headers,
}

var responsesFormat = clientFormat{
	format:    llm.FormatOpenAIResponses,
	parse:     bodyOnly(openairesponses.ParseRequest),
	stream:    func(w io.Writer, req llm.Request) eventWriter { return openairesponses.NewStreamWriter(w, req) },
	aggregate: func(req llm.Request) aggregator { return openairesponses.NewAggregator(req) },
	headers:   openairesponses.Headers,
}

var messagesFormat = clientFormat{
	format:    llm.FormatAnthropicMessages,
	parse:     bodyOnly(anthropicmessages.ParseRequest),
	stream:    func(w io.Writer, _ llm.Request) eventWriter { return anthropicmessages.NewStreamWriter(w) },
	aggregate: func(llm.Request) aggregator { return anthropicmessages.NewAggregator() },
	errorBody: anthropicmessages.ErrorResponse,
	headers:   slices.Concat(anthropicmessages.Headers, anthropicmessages.ClientHeaders, anthropicmessages.ClaudeCodeHeaders),
}

var geminiFormat = clientFormat{
	format: llm.FormatGeminiGenerate,
	parse: func(r *http.Request, body []byte) (llm.Request, error) {
		model, method := splitAction(r.PathValue("action"))
		switch method {
		case "generateContent", "streamGenerateContent":
		default:
			return llm.Request{}, &llm.Error{Code: llm.CodeNotFound, Scope: llm.ScopeRequest,
				Message: fmt.Sprintf("method %q is not supported on models/%s", method, model)}
		}
		return geminigenerate.ParseRequest(model, method == "streamGenerateContent", body)
	},
	stream:      func(w io.Writer, _ llm.Request) eventWriter { return geminigenerate.NewStreamWriter(w) },
	aggregate:   func(llm.Request) aggregator { return geminigenerate.NewAggregator() },
	errorBody:   geminigenerate.ErrorResponse,
	googleKeys:  true,
	noKeepAlive: true,
}

var geminiArrayFormat = func() clientFormat {
	f := geminiFormat
	f.stream = func(w io.Writer, _ llm.Request) eventWriter { return geminigenerate.NewArrayStreamWriter(w) }
	f.streamType = "application/json"
	return f
}()

type Generation struct {
	Config      *Config
	Router      *route.Router
	Attempt     route.AttemptFunc
	Count       route.AttemptFunc
	Endpoint    route.AttemptFunc
	OpenSession OpenSessionFunc
	Info        func(extension string) protocol.Info
	RequestLog  *RequestLog
	Usage       *usage.Store
	Started     func(management.RequestStarted)
	Finished    func(usage.Event)
	Listening   func() bool
	Price       PriceFunc
	KeyID       func(key string) string
	Requests    *Requests

	Contributions *contrib.Registry
	Quota         func(bool) quotasource.Reply
	AgentTools    func(caller *http.Request) mcpserver.Management
}

func (g *Generation) info(extension string) protocol.Info {
	if g.Info == nil {
		return protocol.Info{}
	}
	return g.Info(extension)
}

type Source interface {
	Acquire() (g *Generation, release func())
}

func linkGeneration(src Source) uint64 {
	if l, ok := src.(interface{ LinkGeneration() uint64 }); ok {
		return l.LinkGeneration()
	}
	return 0
}

func NewHandler(src Source, bindings *resources.Store) http.Handler {
	if bindings == nil {
		bindings = NewBindings()
	}
	return newHandler(src, bindings, newOpenUploads())
}

func NewBindings() *resources.Store {
	return resources.New(resources.DefaultMax, resourceLifetimes)
}

func newHandler(src Source, bindings *resources.Store, uploads *openUploads) http.Handler {
	mux := http.NewServeMux()
	keys := newThrottle("client API")
	once := newCreateOnce()
	client := func(f clientFormat, h func(w http.ResponseWriter, r *http.Request, g *Generation)) http.HandlerFunc {
		return accessLog(func(w http.ResponseWriter, r *http.Request) {
			origin := linkGeneration(src)
			g, release := src.Acquire()
			defer release()
			if f.uploadChunks {
				r = uploads.withStartersKey(r)
			}
			if e := keys.refused(g.Config, r, f.googleKeys); e != nil {
				f.writeError(w, e)
				return
			}
			r, t, e := g.Requests.begin(r, g, f, origin)
			defer g.Requests.end(e)
			w.Header().Set(TraceHeader, t.id)
			logged(w, r, g, func(w http.ResponseWriter, r *http.Request) { h(w, r, g) })
		})
	}
	anthropicV1 := map[string]http.HandlerFunc{}
	for _, rt := range anthropicRESTRoutes {
		ep := rt.endpoint(bindings)
		h := client(clientFormat{errorBody: ep.errorBody}, func(w http.ResponseWriter, r *http.Request, g *Generation) { serveOpenAIREST(w, r, g, rt, ep) })
		if strings.HasPrefix(rt.path, "messages/") {
			mux.HandleFunc(rt.pattern(), h)
			continue
		}
		anthropicV1[rt.pattern()] = h
	}
	googleV1 := map[string]http.HandlerFunc{}
	serveClient := func(pattern string, f clientFormat, h func(w http.ResponseWriter, r *http.Request, g *Generation)) {
		handler := client(f, h)
		if google, ok := googleV1[pattern]; ok {
			delete(googleV1, pattern)
			handler = forGoogleClients(google, handler)
		}
		if anthropic, ok := anthropicV1[pattern]; ok {
			handler = forAnthropicClients(anthropic, handler)
		}
		mux.HandleFunc(pattern, handler)
	}
	handle := func(path string, f clientFormat, h func(w http.ResponseWriter, r *http.Request, g *Generation)) {
		serveClient("POST "+path, f, h)
	}
	for path, f := range map[string]clientFormat{"/v1/chat/completions": chatFormat, "/v1/completions": completionsFormat,
		"/v1/responses": responsesFormat, "/responses": responsesFormat, "/backend-api/codex/responses": responsesFormat, "/v1/messages": messagesFormat} {
		handle(path, f, func(w http.ResponseWriter, r *http.Request, g *Generation) { serve(w, r, g, f, bindings) })
	}
	handle("/v1/messages/count_tokens", messagesFormat, func(w http.ResponseWriter, r *http.Request, g *Generation) {
		serveCount(w, r, g, messagesCount, bindings)
	})
	for _, version := range []string{"/v1beta", "/v1"} {
		handle(version+"/models/{action...}", geminiFormat, func(w http.ResponseWriter, r *http.Request, g *Generation) {
			geminiAction(w, r, g, bindings)
		})
	}
	for _, version := range []string{"v1beta", "v1"} {
		for _, rt := range geminiResourceRoutes {
			pattern := rt.method + " /" + version + "/" + rt.pattern
			h := client(geminiRESTFormat, func(w http.ResponseWriter, r *http.Request, g *Generation) {
				serveGeminiResource(w, r, g, bindings, version)
			})
			if version == "v1" {
				googleV1[pattern] = h
				continue
			}
			mux.HandleFunc(pattern, h)
		}
		uploadFormat := geminiRESTFormat
		uploadFormat.uploadChunks = true
		mux.HandleFunc("POST /upload/"+version+"/files", client(uploadFormat, func(w http.ResponseWriter, r *http.Request, g *Generation) {
			serveGeminiUpload(w, r, g, bindings, uploads, version)
		}))
	}
	for path, ep := range endpointRoutes {
		ep.bindings = bindings
		h := func(w http.ResponseWriter, r *http.Request, g *Generation) { serveEndpoint(w, r, g, ep) }
		if ep.creates {
			h = once.wrap(h)
		}
		handle(path, clientFormat{googleKeys: ep.googleKeys, errorBody: ep.errorBody}, h)
	}
	for _, rt := range openAIRESTRoutes {
		ep := rt.endpoint(bindings)
		h := func(w http.ResponseWriter, r *http.Request, g *Generation) { serveOpenAIREST(w, r, g, rt, ep) }
		if rt.createsVideo {
			h = once.wrap(h)
		}
		serveClient(rt.pattern(), clientFormat{}, h)
	}
	retrieve := videoRetrieveEndpoint
	retrieve.bindings = bindings
	serveClient(videoRetrievePattern, clientFormat{errorBody: retrieve.errorBody}, func(w http.ResponseWriter, r *http.Request, g *Generation) {
		serveVideoRetrieve(w, r, g, retrieve)
	})
	for pattern, google := range googleV1 {
		mux.HandleFunc(pattern, forGoogleClients(google, http.NotFound))
	}
	for _, path := range []string{"/v1/responses", "/responses", "/backend-api/codex/responses"} {
		mux.HandleFunc("GET "+path, accessLog(func(w http.ResponseWriter, r *http.Request) { serveResponsesWebSocket(w, r, src, keys) }))
	}
	serveModels(mux, src, keys)
	serveQuota(mux, src, newThrottle("quota API"))
	serveMCP(mux, src, newThrottle("agent tools"))
	mux.HandleFunc("GET /api/hello", serveClaudeCodeProbe)
	mux.HandleFunc("POST /api/event_logging/batch", serveClaudeCodeProbe)
	mux.HandleFunc("GET /healthz", serveHealthz)
	return withCORS(src, mux)
}

func forAnthropicClients(anthropic, other http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if anthropicClient(r) {
			anthropic(w, r)
			return
		}
		other(w, r)
	}
}

func forGoogleClients(google, other http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if googleClient(r) {
			google(w, r)
			return
		}
		other(w, r)
	}
}

func serveClaudeCodeProbe(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	_, _ = io.WriteString(w, `{"status":"ok"}`)
}

func serveHealthz(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = io.WriteString(w, "ok")
}

func refused(cfg *Config, r *http.Request, googleKeys bool) *llm.Error {
	return checkClientKey(cfg, r, googleKeys, nil, cfg.isClientKey)
}

func (t *throttle) refused(cfg *Config, r *http.Request, googleKeys bool) *llm.Error {
	return t.refusedUnless(cfg, r, googleKeys, cfg.isClientKey)
}

func (t *throttle) refusedUnless(cfg *Config, r *http.Request, googleKeys bool, right func(token string) bool) *llm.Error {
	return checkClientKey(cfg, r, googleKeys, t.forKeyOf(r).counted(r), right)
}

func (t *throttle) counted(r *http.Request) *gate {
	if FromThisMachine(r) {
		return nil
	}
	g := t.gateFor(r)
	if !g.proxy.IsValid() && throughUnknownLocalProxy(r) {
		if !passedOnByTailscale(r) {
			return nil
		}
		g = t.tailscaleGate(r)
	}
	return &g
}

func checkClientKey(cfg *Config, r *http.Request, googleKeys bool, counted *gate, isKey func(token string) bool) *llm.Error {
	token := clientToken(r, googleKeys)
	if token == "" {
		return errClientKey
	}
	right := isKey(token)
	if counted != nil {
		if left := counted.record(sent(token), right, "client keys"); left > 0 {
			return keysBlocked(left)
		}
	}
	if !right {
		return errClientKey
	}
	if e := cfg.keyEnded(token, time.Now()); e != nil {
		return e
	}
	if ex := cfg.ExampleClientKeys(); len(ex) > 0 {
		return &llm.Error{Code: llm.CodePermission, Status: http.StatusForbidden, ProviderCode: ExampleKeyCode,
			Message: "the client API is disabled because client_keys holds the example config's key " + strings.Join(ex, ", ") +
				"; replace it with your own key, then retry"}
	}
	return nil
}

func keysBlocked(left time.Duration) *llm.Error {
	wait := llm.WholeSeconds(left)
	return &llm.Error{Code: llm.CodeRateLimit, Status: http.StatusTooManyRequests, Scope: llm.ScopeRequest, ProviderCode: "blocked",
		Message: fmt.Sprintf("too many failed client keys from this address; try again in %s", wait), RetryAfterMS: wait.Milliseconds()}
}

var errClientKey = &llm.Error{Code: llm.CodeAuth, Message: "missing or invalid API key", Status: http.StatusUnauthorized, ProviderCode: "invalid_api_key"}

const ExampleKeyCode = "unsafe_example_api_key"

func (c *Config) isClientKey(token string) bool {
	_, shared := c.sharedClientKey(token)
	return c.matches(token, c.clientKeyDigests()) || shared
}

func (c *Config) isQuotaKey(token string) bool {
	_, shared := matchShared(c.shared.Quota(), token)
	return c.matches(token, c.quotaKeyDigests()) || shared
}

func (c *Config) isAgentKey(token string) bool {
	return c.matches(token, c.agentKeyDigests())
}

func (c *Config) matches(token string, digests [][sha256.Size]byte) bool {
	sent := c.digest([]byte(token))
	match := 0
	for _, d := range digests {
		match |= subtle.ConstantTimeCompare(sent[:], d[:])
	}
	return match == 1
}

func clientToken(r *http.Request, googleKeys bool) string {
	token, ok := wirecase.Bearer(r.Header.Get("Authorization"))
	if !ok {
		token = r.Header.Get("X-Api-Key")
	}
	if token == "" && googleKeys {
		token = r.Header.Get("X-Goog-Api-Key")
		if token == "" {
			token = r.URL.Query().Get("key")
		}
	}
	return token
}

func (f clientFormat) writeRateLimitHeaders(w http.ResponseWriter, headers map[string]string) {
	if f.format == "" || len(headers) == 0 {
		return
	}
	allowed := llm.FilterRateLimitHeaders(f.format, headers)
	if len(allowed) == 0 {
		return
	}
	keys := make([]string, 0, len(allowed))
	for k := range allowed {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	h := w.Header()
	for _, k := range keys {
		h.Set(k, allowed[k])
	}
}

func (f clientFormat) writeError(w http.ResponseWriter, e *llm.Error) int {
	errorBody := f.errorBody
	if errorBody == nil {
		errorBody = openaichat.ErrorResponse
	}
	status, body := errorBody(e)
	if e != nil && e.UsageLimit == nil && e != errClientKey && len(e.Headers) > 0 {
		f.writeRateLimitHeaders(w, e.Headers)
	}
	w.Header().Set("Content-Type", "application/json")
	if e != nil && e.RefusedBy != "" {
		w.Header().Set(refusedByHeader, e.RefusedBy)
	}
	retry := retryableReset(e)
	switch {
	case e.UsageLimit != nil:
		headers := e.UsageLimit.Headers()
		if f.format == llm.FormatAnthropicMessages {
			headers = append(headers, e.UsageLimit.AnthropicHeaders()...)
		}
		for _, h := range headers {
			w.Header().Set(h[0], h[1])
		}
	case e == errClientKey || e.ProviderCode == KeyEndedCode || e.ProviderCode == route.AccountSignedOut || route.PaidTwiceIfRetried(e):
		w.Header().Set("X-Should-Retry", "false")
	case retry != nil:
		for k, v := range retry {
			w.Header().Set(k, v)
		}
	case route.WaitCannotHelp(e):
		w.Header().Set("X-Should-Retry", "false")
	case (status == http.StatusTooManyRequests || status == http.StatusServiceUnavailable || status == 529) && e.RetryAfterMS > 0:
		w.Header().Set("Retry-After", retryAfter(e.RetryAfterMS))
	}
	w.WriteHeader(status)
	_, _ = w.Write(body)
	return status
}

func retryableReset(e *llm.Error) map[string]string {
	until, ok := route.RetryableUntil(e)
	if !ok {
		return nil
	}
	return map[string]string{"Retry-After": retryAfter(min(time.Until(until), sdk.MaxRetryAfter).Milliseconds()), "X-Should-Retry": "true"}
}

func retryAfter(ms int64) string {
	return strconv.FormatInt(int64(llm.WholeSeconds(time.Duration(ms)*time.Millisecond)/time.Second), 10)
}

func serve(w http.ResponseWriter, r *http.Request, g *Generation, f clientFormat, bindings *resources.Store) {
	arrived := time.Now()
	body, e, ok := readRequestBody(w, r)
	if !ok {
		g.cancelledUnread(w, r, f, arrived, true)
		return
	}
	if e != nil {
		f.writeError(w, e)
		return
	}
	if f.format == llm.FormatOpenAIResponses && backgroundRequested(body) {
		serveBackgroundResponse(w, r, g, bindings, arrived, body)
		return
	}
	keepBody(r, body)
	if g.Contributions != nil {
		if r, body, e = g.bodyPhase(r, contrib.EntryGenerate, f.format, body); e != nil {
			f.writeError(w, e)
			return
		}
	}
	req, err := f.parse(r, body)
	if err != nil {
		f.writeError(w, asLLMError(err))
		return
	}
	markParsed(&req)
	req.DropPolicy = g.Config.DropPolicy
	TakeThinkingSuffix(&req)
	f.nativeHeaders(r, &req)
	if g.Contributions != nil {
		if e := g.requestPhase(r.Context(), r, contrib.EntryGenerate, f.format, &req); e != nil {
			f.writeError(w, e)
			return
		}
	}
	r, t := requestTrace(r)
	m := g.startMeter(r, arrived, req, clientToken(r, f.googleKeys))
	if cancelledBeforeRouting(w, r, f, m) {
		return
	}
	rr := g.routeRequest(r, req, body, m)
	used := usedResources(f.format, body)
	g.keepToHolders(&rr, used)
	named := namedResources(f.format, body)
	g.keepToKeys(&rr, f.format, named)
	refs := slices.Concat(named, used)
	pinned := false
	if rr.Pin == "" {
		if owner, ok := soleOwner(bindings, refs); ok {
			rr.Pin, pinned = owner.Account, true
		}
	}
	if continuesResponse(f.format, body) {
		rr.Attempt = keepContinuationOnItsExtension(g.Attempt)
	}
	if req.Stream {
		defer limitCancelledStreamWrites(r.Context(), http.NewResponseController(w))()
	}
	var open *openReply
	streamType, filler := cmp.Or(f.streamType, "text/event-stream"), keepAliveFor(r, f.format)
	switch every := g.Config.Routing.NonstreamKeepalive(); {
	case req.Stream && !f.noKeepAlive:
		open = keepStreamOpen(w, filler, func(h http.Header) {
			eventStreamHeaders(h, streamType)
			if t != nil {
				h.Set(TraceHeader, t.id)
			}
		})
	case !req.Stream && every > 0:
		open = keepOpen(w, every)
	}
	if open != nil {
		defer open.stop()
		w = open
	}
	var served atomic.Pointer[route.Attempt]
	streamed := req.Stream
	rr.Attempting = func(a route.Attempt) {
		served.Store(&a)
		t.attempt(a)
		m.attempt(a, t.id)
		if !streamed {
			open.keepAlive(a.LastChance)
		}
	}
	rr.Waiting = func() { open.keepAlive(true) }
	rr.AttemptFailed = m.attemptFailed
	ctx := host.WithPayloadClient(r.Context(), askedModel(req), r.Header)
	var routed Stream = g.Router.Generate(ctx, rr)
	if pinned {
		routed = &lookupStream{Stream: routed, attempted: func() bool { return served.Load() != nil }, router: g.Router, pin: rr.Pin, pastHeld: len(named) == 0, unpinned: func(forget bool) Stream {
			if forget {
				forgetAll(bindings, refs)
			}
			rr.Pin = ""
			return g.Router.Generate(ctx, rr)
		}}
	}
	stream := meterStream(routed, m)
	if g.Contributions != nil {
		stream = g.replyPhase(r.Context(), r, contrib.EntryGenerate, req.Model, stream)
	}
	defer stream.Close()
	fail := func(e *llm.Error) {
		logFailure(r, e)
		status := f.writeError(w, stopsCodex(r, t.explained(e)))
		if open.sentOK() {
			status = http.StatusOK
			if m != nil {
				m.sent = status
			}
		}
		m.fail(e, status)
	}

	ev := stream.Next()
	t.setHeaders(w, g.Config.Routing.ExplainOn())
	streaming := req.Stream && open.claim()
	if ev.Type == llm.EventError && !streaming {
		fail(ev.Error)
		return
	}
	if !req.Stream {
		open.keepAlive(true)
	}
	if a := served.Load(); a != nil {
		bindAll(bindings, used, resources.Owner{Account: a.Public})
	}
	if t.replyModel != "" {
		stream, ev, req.Model = replyModelStream{stream, t.replyModel}, withReplyModel(ev, t.replyModel), t.replyModel
	}
	var request *llm.Translation
	var replyHeaders map[string]string
	if ev.Type == llm.EventResponseStart && ev.Response != nil {
		if m != nil && r.URL.Path == "/v1/chat/completions" && ev.Response.Format == llm.FormatOpenAIChat &&
			req.Options.CandidateCount <= 1 && len(req.Options.ResponseModalities) == 0 && chatMetadataOnly(ev.Response.Raw) {
			m.chatNote = usage.ReplyEmpty
		}
		request = ev.Response.Translation
		replyHeaders = ev.Response.Headers
		if f.format == llm.FormatOpenAIResponses {
			stream = bindStoredResponse(stream, bindings, ev.Response, req, served.Load())
		}
	}
	if f.format == llm.FormatOpenAIResponses && t.replyModel == "" {
		req.Model = askedModel(req)
	}
	if !req.Stream {
		open.shareHeaders(func(w http.ResponseWriter) { f.writeRateLimitHeaders(w, replyHeaders) })
		agg := f.aggregate(req)
		defer func() { logTranslation(r, request, agg) }()
		tooLarge := func() {
			fail(&llm.Error{Code: llm.CodeUpstream, Message: fmt.Sprintf("the upstream reply is larger than %d MiB, the limit for a non-streamed response; send the request with \"stream\": true", replyLimit>>20)})
		}
		for {
			m.chatOutput(&ev)
			agg.Add(ev)
			if agg.Size() > replyLimit {
				tooLarge()
				return
			}
			if ev.Terminal() {
				break
			}
			ev = stream.Next()
		}
		if ev.Type == llm.EventError {
			fail(ev.Error)
			return
		}
		out, err := agg.Response()
		if err != nil {
			fail(&llm.Error{Code: llm.CodeInternal, Message: err.Error()})
			return
		}
		if len(out) > replyLimit || agg.Size() > replyLimit {
			tooLarge()
			return
		}
		f.writeRateLimitHeaders(w, replyHeaders)
		w.Header().Set("Content-Type", "application/json")
		if m != nil {
			m.sent = http.StatusOK
		}
		if _, err := w.Write(out); err != nil {
			m.fail(&llm.Error{Code: llm.CodeCancelled}, http.StatusOK)
			return
		}
		m.finish(ev)
		return
	}

	f.writeRateLimitHeaders(w, replyHeaders)
	eventStreamHeaders(w.Header(), streamType)
	w.WriteHeader(http.StatusOK)
	if m != nil {
		m.sent = http.StatusOK
	}
	rc := http.NewResponseController(w)
	var out io.Writer = w
	flush := rc.Flush
	var ka *keepAlive
	if !f.noKeepAlive {
		ka = startKeepAlive(w, rc, filler)
		defer ka.stop()
		out, flush = ka, ka.Flush
	}
	sw := f.stream(out, req)
	if responses, ok := sw.(*openairesponses.StreamWriter); ok {
		responses.FailedEvents = isCodexClient(r)
	}
	defer func() { logTranslation(r, request, sw) }()
	for {
		if ev.Terminal() && ka != nil {
			ka.finish()
		}
		sent := ev
		if ev.Type == llm.EventError {
			sent.Error = stopsCodex(r, ev.Error)
		}
		m.chatOutput(&sent)
		if err := sw.Write(sent); err != nil {
			if e := (*llm.Error)(nil); errors.As(err, &e) {
				logFailure(r, e)
				m.fail(e, http.StatusOK)
			}
			return
		}
		if ev.Terminal() {
			if ev.Type == llm.EventError {
				logFailure(r, ev.Error)
				m.fail(ev.Error, http.StatusOK)
			} else {
				m.finish(ev)
			}
			_ = flush()
			return
		}
		if flush() != nil {
			return
		}
		ev = stream.Next()
	}
}

func limitCancelledStreamWrites(ctx context.Context, rc *http.ResponseController) func() {
	const sendCancellationGrace = 500 * time.Millisecond
	set := make(chan struct{})
	stop := context.AfterFunc(ctx, func() {
		defer close(set)
		_ = rc.SetWriteDeadline(time.Now().Add(sendCancellationGrace))
	})
	return func() {
		if !stop() {
			<-set
			_ = rc.SetWriteDeadline(time.Time{})
		}
	}
}

var errBodyStalled = &llm.Error{Code: llm.CodeInvalidRequest, Status: http.StatusRequestTimeout, Scope: llm.ScopeRequest,
	Message: "the request body stopped arriving before it ended"}

func readRequestBody(w http.ResponseWriter, r *http.Request) ([]byte, *llm.Error, bool) {
	set := make(chan struct{})
	stop := context.AfterFunc(r.Context(), func() {
		defer close(set)
		abortBodyRead(w, r)
	})
	defer func() {
		if stop() {
			return
		}
		<-set
		if r.ProtoMajor == 1 {
			w.Header().Set("Connection", "close")
		}
	}()
	encoding, supported := requestContentEncoding(r.Header)
	if !supported {
		return nil, &llm.Error{Code: llm.CodeInvalidRequest, Status: http.StatusUnsupportedMediaType, Scope: llm.ScopeRequest,
			Message: fmt.Sprintf("unsupported Content-Encoding %q", encoding)}, true
	}

	body, e, connected := readPlainBody(w, r, encoding)
	if e != nil || !connected {
		return nil, e, connected
	}
	r.Header.Del("Content-Encoding")
	r.ContentLength = int64(len(body))
	return body, nil, true
}

func readPlainBody(w http.ResponseWriter, r *http.Request, encoding string) ([]byte, *llm.Error, bool) {
	switch encoding {
	case "gzip":
		zr, err := gzip.NewReader(r.Body)
		if err != nil {
			return bodyReadFailure(r, err, encoding)
		}
		defer zr.Close()
		return readLimited(w, r, zr, -1, encoding)
	case "zstd":
		frame, e, connected := readLimited(w, r, r.Body, r.ContentLength, "")
		if e != nil || !connected {
			return nil, e, connected
		}
		zr, err := zstd.NewReader(frame)
		if err != nil {
			return bodyReadFailure(r, err, encoding)
		}
		return readLimited(w, r, zr, -1, encoding)
	}
	return readLimited(w, r, r.Body, r.ContentLength, "")
}

func readLimited(w http.ResponseWriter, r *http.Request, from io.Reader, size int64, encoding string) ([]byte, *llm.Error, bool) {
	body, err := bounded.ReadAllSized(http.MaxBytesReader(w, io.NopCloser(from), MaxRequestBody), size, MaxRequestBody)
	if err != nil {
		return bodyReadFailure(r, err, encoding)
	}
	return body, nil, true
}

func bodyReadFailure(r *http.Request, err error, encoding string) ([]byte, *llm.Error, bool) {
	if stalled(r, err) {
		return nil, errBodyStalled, true
	}
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		_, _ = io.CopyN(io.Discard, r.Body, drainedRequestBody)
		body := "The request body"
		if encoding != "" {
			body = "The decompressed request body"
		} else {
			if coding, _ := requestContentEncoding(r.Header); coding == "zstd" {
				body = "The compressed request body"
			}
			if r.ContentLength > MaxRequestBody {
				body += fmt.Sprintf(" (declared size %d bytes)", r.ContentLength)
			}
		}
		message := fmt.Sprintf("%s exceeds pluxy's %d MiB limit. Shorten the input, start a new chat or send fewer attachments.", body, MaxRequestBody>>20)
		if t := traceOf(r); t != nil {
			t.sizeError = message
		}
		return nil, &llm.Error{Code: llm.CodeInvalidRequest, Status: http.StatusRequestEntityTooLarge, Message: message}, true
	}
	if encoding == "" || r.Context().Err() != nil {
		return nil, nil, false
	}
	return nil, &llm.Error{Code: llm.CodeInvalidRequest, Status: http.StatusBadRequest, Scope: llm.ScopeRequest,
		Message: "request body is not valid " + encoding}, true
}

func requestContentEncoding(h http.Header) (string, bool) {
	var codings []string
	for _, value := range h.Values("Content-Encoding") {
		for _, coding := range strings.Split(value, ",") {
			coding = strings.TrimSpace(coding)
			if coding != "" && !strings.EqualFold(coding, "identity") {
				codings = append(codings, coding)
			}
		}
	}
	if len(codings) == 0 {
		return "", true
	}
	if coding := strings.ToLower(codings[0]); len(codings) == 1 && (coding == "gzip" || coding == "zstd") {
		return coding, true
	}
	return strings.Join(codings, ", "), false
}

func asLLMError(err error) *llm.Error {
	var e *llm.Error
	if errors.As(err, &e) {
		return e
	}
	return &llm.Error{Code: llm.CodeInternal, Message: err.Error()}
}

const logLossLimit = 20

const logFieldLimit = 200

func logField(s string) string {
	if len(s) <= logFieldLimit {
		return s
	}
	cut := logFieldLimit
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + "…"
}

func logTranslation(r *http.Request, request *llm.Translation, reply any) {
	var parts []string
	n := 0
	add := func(side string, l llm.Loss) {
		n++
		if len(parts) < logLossLimit {
			parts = append(parts, fmt.Sprintf("%s %s %s (%s)", side, l.Kind, logField(l.Path), logField(l.Detail)))
		}
	}
	if request != nil {
		for _, l := range request.Losses {
			add("request", l)
		}
	}
	if lr, ok := reply.(lossReporter); ok {
		for _, l := range lr.Losses() {
			add("reply", l)
		}
	}
	if n > 0 {
		line := strings.Join(parts, "; ")
		if n > len(parts) {
			line += fmt.Sprintf("; and %d more", n-len(parts))
		}
		log.Printf("%s: translation: %s", logPrefix(r), line)
	}
}

func logFailure(r *http.Request, e *llm.Error) {
	if e.Code == llm.CodeCancelled {
		noteClientLeft(r)
		return
	}
	if t := traceOf(r); t != nil {
		t.failed = true
	}
	log.Printf("%s: %s%s", logPrefix(r), e.Error(), routedSummary(e.Routed))
}

const logRoutedLimit = 8

func routedSummary(x *llm.Explain) string {
	if x == nil {
		return ""
	}
	var b strings.Builder
	if x.Model != "" {
		b.WriteString(" model=" + logToken(x.Model))
	}
	var tried []string
	for _, t := range x.Tried {
		tried = append(tried, logToken(t.ID)+routedTarget(t.Provider, t.Model, x.Model)+": "+logToken(t.Result))
	}
	b.WriteString(" tried=" + routedList(tried))
	var left []string
	for _, l := range x.LeftOut {
		s := logToken(l.ID) + routedTarget(l.Provider, l.Model, x.Model) + ": " + logToken(l.State)
		if l.Until != nil {
			s += " until " + l.Until.UTC().Format(time.RFC3339)
		}
		left = append(left, s)
	}
	b.WriteString(" left_out=" + routedList(left))
	return b.String()
}

func routedTarget(provider, model, asked string) string {
	if provider == "" {
		return ""
	}
	if model != "" && model != asked {
		return "(" + logToken(provider) + " " + logToken(model) + ")"
	}
	return "(" + logToken(provider) + ")"
}

func routedList(entries []string) string {
	more := ""
	if len(entries) > logRoutedLimit {
		more = fmt.Sprintf("; +%d more", len(entries)-logRoutedLimit)
		entries = entries[:logRoutedLimit]
	}
	return "[" + strings.Join(entries, "; ") + more + "]"
}

func logToken(s string) string {
	s = logField(s)
	if strings.ContainsFunc(s, func(r rune) bool {
		return r <= ' ' || r == 0x7f || strings.ContainsRune(`"[];()`, r)
	}) {
		return strconv.Quote(s)
	}
	return s
}
