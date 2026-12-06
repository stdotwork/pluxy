package server

import (
	"bytes"
	"cmp"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/netip"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/stdotwork/pluxy/next/format/geminigenerate"
	"github.com/stdotwork/pluxy/next/format/sse"
	"github.com/stdotwork/pluxy/next/internal/contrib"
	"github.com/stdotwork/pluxy/next/internal/host"
	"github.com/stdotwork/pluxy/next/internal/route"
	"github.com/stdotwork/pluxy/next/llm"
)

var geminiRESTFormat = clientFormat{googleKeys: true, errorBody: geminigenerate.ErrorResponse}

const maxLearnedReply = 4 << 20

var geminiResourcePrefixes = []string{"cachedContents/", "files/", "batches/", "operations/", "interactions/"}

type resourceRoute struct {
	method, pattern string
}

var geminiResourceRoutes = []resourceRoute{
	{http.MethodGet, "cachedContents"},
	{http.MethodPost, "cachedContents"},
	{http.MethodGet, "cachedContents/{id}"},
	{http.MethodPatch, "cachedContents/{id}"},
	{http.MethodDelete, "cachedContents/{id}"},
	{http.MethodGet, "files"},
	{http.MethodGet, "files/{id}"},
	{http.MethodDelete, "files/{id}"},
	{http.MethodGet, "batches"},
	{http.MethodGet, "batches/{id}"},
	{http.MethodDelete, "batches/{id}"},
	{http.MethodPost, "batches/{id}"},
	{http.MethodGet, "interactions/{id}"},
	{http.MethodDelete, "interactions/{id}"},
	{http.MethodPost, "interactions/{id}/cancel"},
	{http.MethodGet, "operations/{name...}"},
}

var uploadRequestHeaders = []string{"x-goog-upload-protocol", "x-goog-upload-command", "x-goog-upload-offset",
	"x-goog-upload-header-content-length", "x-goog-upload-header-content-type", "content-type"}

func serveGeminiResource(w http.ResponseWriter, r *http.Request, g *Generation, version string) {
	path := strings.TrimPrefix(r.URL.Path, "/"+version+"/")
	if r.Method == http.MethodPost && strings.HasPrefix(path, "batches/") && !strings.HasSuffix(path, ":cancel") {
		geminiRESTFormat.writeError(w, &llm.Error{Code: llm.CodeNotFound, Status: http.StatusNotFound, Scope: llm.ScopeRequest,
			Message: "method is not supported on " + path})
		return
	}
	serveGeminiREST(w, r, g, version, path, "")
}

func serveGeminiREST(w http.ResponseWriter, r *http.Request, g *Generation, version, path, model string) {
	arrived := time.Now()
	f := geminiRESTFormat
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
	clientBody := json.RawMessage("null")
	if len(bytes.TrimSpace(body)) > 0 {
		var fields map[string]json.RawMessage
		if json.Unmarshal(body, &fields) != nil || fields == nil {
			f.writeError(w, &llm.Error{Code: llm.CodeInvalidRequest, Status: http.StatusBadRequest, Scope: llm.ScopeRequest,
				Message: "the request body is not a JSON object"})
			return
		}
		clientBody = body
		if model == "" && r.Method == http.MethodPost && path == "cachedContents" {
			_ = json.Unmarshal(fields["model"], &model)
			model = strings.TrimPrefix(strings.TrimSpace(model), "models/")
		}
	}
	call := llm.GeminiREST{Method: r.Method, Version: version, Path: path, Query: restQuery(r), Body: clientBody}
	name := resourceName(path)
	sendGeminiREST(w, r, g, arrived, call, model, g.heldBy(name), false, []string{"api-revision"}, func(w http.ResponseWriter, r *http.Request, stream Stream, m *meter, served func() string) {
		learn := &learning{Stream: stream, done: func(reply []byte) {
			account := served()
			switch {
			case r.Method == http.MethodDelete && name != "":
				g.Resources.Forget(name)
			default:
				g.Resources.Remember(account, name)
				g.Resources.RememberMade(account, madeResources(reply))
			}
		}}
		writeEndpointReplyFor(w, r, learn, endpoint{format: llm.FormatGeminiREST}, f, m, nil, nil, false, g.Config.Routing.ExplainOn())
	})
}

type restWriter func(w http.ResponseWriter, r *http.Request, stream Stream, m *meter, served func() string)

func sendGeminiREST(w http.ResponseWriter, r *http.Request, g *Generation, arrived time.Time, call llm.GeminiREST, model, pin string, bound bool, headers []string, write restWriter) {
	f := geminiRESTFormat
	raw, err := json.Marshal(call)
	if err != nil {
		f.writeError(w, &llm.Error{Code: llm.CodeInternal, Message: err.Error()})
		return
	}
	var e *llm.Error
	if g.Contributions != nil {
		if r, raw, e = g.bodyPhase(r, contrib.EntryEndpoint, llm.FormatGeminiREST, raw); e != nil {
			f.writeError(w, e)
			return
		}
	}
	req := llm.Request{Model: model, Native: &llm.Native{Format: llm.FormatGeminiREST, Body: raw}}
	clientFormat{headers: headers}.nativeHeaders(r, &req)
	if g.Contributions != nil {
		if e := g.requestPhase(r.Context(), r, contrib.EntryEndpoint, llm.FormatGeminiREST, &req); e != nil {
			f.writeError(w, e)
			return
		}
	}
	r, t := requestTrace(r)
	m := g.newMeter(r, arrived, req, clientToken(r, true))
	if m != nil {
		m.untimed = true
	}
	if cancelledBeforeRouting(w, r, f, m) {
		return
	}
	rr := routeRequest(r, req, raw)
	rr.Endpoint = true
	if model == "" {
		rr.AnyModel = true
		rr.EveryAccount = func(extension string) bool { return host.PayloadChannel(g.info(extension), extension) == "gemini" }
	}
	if rr.Pin == "" || bound {
		rr.Pin = pin
	}
	var served atomic.Pointer[string]
	rr.Attempt = g.Endpoint
	rr.Attempting = func(a route.Attempt) {
		served.Store(&a.Account)
		t.attempt(a)
		m.attempt(a, t.id)
	}
	rr.AttemptFailed = m.attemptFailed
	stream := meterStream(g.Router.Generate(host.WithPayloadClient(r.Context(), req.Model, r.Header), rr), m)
	if g.Contributions != nil {
		stream = g.replyPhase(r.Context(), r, contrib.EntryEndpoint, req.Model, stream)
	}
	write(w, r, stream, m, func() string {
		if p := served.Load(); p != nil {
			return *p
		}
		return ""
	})
}

type resourceUse struct {
	g       *Generation
	names   []string
	account atomic.Pointer[string]
}

func (g *Generation) usesResources(rr *route.Request, names []string) *resourceUse {
	if len(names) == 0 || g.Resources == nil {
		return nil
	}
	if rr.Pin == "" {
		for _, n := range names {
			if account := g.heldBy(n); account != "" {
				rr.Pin = account
				break
			}
		}
	}
	return &resourceUse{g: g, names: names}
}

func (u *resourceUse) attempt(a route.Attempt) {
	if u != nil {
		u.account.Store(&a.Account)
	}
}

func (u *resourceUse) served() {
	if u == nil {
		return
	}
	if p := u.account.Load(); p != nil {
		u.g.Resources.Remember(*p, u.names...)
	}
}

func previousInteraction(fields map[string]json.RawMessage) []string {
	var id string
	_ = json.Unmarshal(fields["previous_interaction_id"], &id)
	if id = strings.TrimSpace(id); id == "" || strings.Contains(id, "/") {
		return nil
	}
	return []string{"interactions/" + id}
}

func (g *Generation) heldBy(name string) string {
	account := g.Resources.Account(name)
	if account == "" || g.Router == nil {
		return ""
	}
	if !slices.ContainsFunc(g.Router.Accounts(), func(a route.Account) bool { return a.ID == account }) {
		g.Resources.Forget(name)
		return ""
	}
	return account
}

func restQuery(r *http.Request) map[string]string {
	var q map[string]string
	for k, v := range r.URL.Query() {
		if k == "key" || len(v) == 0 {
			continue
		}
		if q == nil {
			q = map[string]string{}
		}
		q[k] = v[0]
	}
	return q
}

func resourceName(path string) string {
	if strings.HasPrefix(path, "operations/") {
		return path
	}
	parts := strings.SplitN(path, "/", 3)
	if len(parts) < 2 || parts[0] == "models" {
		return ""
	}
	id, _, _ := strings.Cut(parts[1], ":")
	if id == "" {
		return ""
	}
	return parts[0] + "/" + id
}

func isResourceName(s string) bool {
	return slices.ContainsFunc(geminiResourcePrefixes, func(p string) bool { return strings.HasPrefix(s, p) && len(s) > len(p) })
}

func madeResources(reply []byte) []madeResource {
	var top map[string]json.RawMessage
	if json.Unmarshal(reply, &top) != nil {
		return nil
	}
	var out []madeResource
	add := func(raw json.RawMessage) {
		var o struct {
			Name           string `json:"name"`
			ExpireTime     string `json:"expireTime"`
			ExpirationTime string `json:"expirationTime"`
		}
		if json.Unmarshal(raw, &o) != nil || !isResourceName(o.Name) {
			return
		}
		expires, _ := time.Parse(time.RFC3339Nano, cmp.Or(o.ExpireTime, o.ExpirationTime))
		out = append(out, madeResource{name: o.Name, expires: expires})
	}
	add(reply)
	add(top["file"])
	for _, v := range top {
		var list []json.RawMessage
		if json.Unmarshal(v, &list) == nil {
			for _, item := range list {
				add(item)
			}
		}
	}
	return out
}

type learning struct {
	Stream
	reply []byte
	over  bool
	done  func(reply []byte)
}

func (l *learning) Next() llm.Event {
	ev := l.Stream.Next()
	switch ev.Type {
	case llm.EventNative:
		var chunk string
		if !l.over && json.Unmarshal(ev.Raw, &chunk) == nil {
			if len(l.reply)+len(chunk) > maxLearnedReply {
				l.over, l.reply = true, nil
			} else {
				l.reply = append(l.reply, chunk...)
			}
		}
	case llm.EventFinish:
		if l.done != nil && !l.over {
			l.done(l.reply)
		}
		l.done = nil
	}
	return ev
}

func serveGeminiUpload(w http.ResponseWriter, r *http.Request, g *Generation, version string) {
	arrived := time.Now()
	f := geminiRESTFormat
	bad := func(msg string) {
		f.writeError(w, &llm.Error{Code: llm.CodeInvalidRequest, Status: http.StatusBadRequest, Scope: llm.ScopeRequest, Message: msg})
	}
	if g.Endpoint == nil || g.Resources == nil {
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
	call := llm.GeminiREST{Method: http.MethodPost, Version: version, Path: "files", Body: json.RawMessage("null"), Upload: &llm.GeminiUpload{}}
	id := r.URL.Query().Get("upload_id")
	pin, bound, start := "", false, false
	switch protocol := strings.ToLower(strings.TrimSpace(r.Header.Get("X-Goog-Upload-Protocol"))); {
	case id != "":
		account, url, ok := g.Resources.Upload(id)
		if !ok {
			f.writeError(w, &llm.Error{Code: llm.CodeNotFound, Status: http.StatusNotFound, Scope: llm.ScopeRequest,
				Message: "no upload " + id + " is open: start the upload again"})
			return
		}
		pin, bound = account, true
		call.Upload.URL = url
		call.Upload.Data = base64.StdEncoding.EncodeToString(body)
		keepBody(r, nil)
	case protocol == "resumable":
		if cmd := strings.ToLower(strings.TrimSpace(r.Header.Get("X-Goog-Upload-Command"))); cmd != "start" {
			bad("a resumable upload starts with X-Goog-Upload-Command: start")
			return
		}
		if len(bytes.TrimSpace(body)) > 0 {
			if !json.Valid(body) {
				bad("the upload's metadata is not JSON")
				return
			}
			call.Body = body
		}
		keepBody(r, body)
		start = true
	case protocol == "multipart":
		call.Upload.Data = base64.StdEncoding.EncodeToString(body)
		keepBody(r, nil)
	default:
		bad("X-Goog-Upload-Protocol must be resumable or multipart")
		return
	}
	sendGeminiREST(w, r, g, arrived, call, "", pin, bound, uploadRequestHeaders, func(w http.ResponseWriter, r *http.Request, stream Stream, m *meter, served func() string) {
		r, t := requestTrace(r)
		defer stream.Close()
		fail := func(e *llm.Error) {
			logFailure(r, e)
			m.fail(e, f.writeError(w, t.explained(e)))
		}
		raw, finish, e := readEndpointBody(stream, llm.FormatGeminiREST)
		t.setHeaders(w, g.Config.Routing.ExplainOn())
		if e != nil {
			fail(e)
			return
		}
		var reply llm.GeminiUploadReply
		if json.Unmarshal(raw, &reply) != nil {
			fail(&llm.Error{Code: llm.CodeExtensionProtocol, Message: "the extension's upload reply is not a gemini.rest upload reply"})
			return
		}
		account := cmp.Or(pin, served())
		if start {
			if reply.URL == "" {
				fail(&llm.Error{Code: llm.CodeUpstream, Status: http.StatusBadGateway, Message: "the upstream started no upload: its reply has no upload URL"})
				return
			}
			w.Header().Set("X-Goog-Upload-URL", clientOrigin(g.Config.trusted, r)+"/upload/"+version+"/files?upload_id="+g.Resources.StartUpload(account, reply.URL))
		}
		for h, v := range map[string]string{"X-Goog-Upload-Status": reply.Status, "X-Goog-Upload-Size-Received": reply.SizeReceived,
			"X-Goog-Upload-Chunk-Granularity": reply.ChunkGranularity} {
			if v != "" {
				w.Header().Set(h, v)
			}
		}
		if reply.Status == "final" || !start && id == "" {
			g.Resources.RememberMade(account, madeResources(reply.Body))
			if id != "" {
				g.Resources.EndUpload(id)
			}
		}
		if len(reply.Body) > 0 && string(reply.Body) != "null" {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(reply.Body)
		} else {
			w.WriteHeader(http.StatusOK)
		}
		if m != nil {
			m.sent = http.StatusOK
		}
		m.finish(finish)
	})
}

func clientOrigin(trusted []netip.Prefix, r *http.Request) string {
	scheme, host := "http", r.Host
	if r.TLS != nil {
		scheme = "https"
	}
	if peer := remoteAddr(r); peer.IsValid() && trustedProxy(trusted, peer) {
		if p := strings.ToLower(strings.TrimSpace(firstValue(r.Header.Get("X-Forwarded-Proto")))); p == "http" || p == "https" {
			scheme = p
		}
		if h := strings.TrimSpace(firstValue(r.Header.Get("X-Forwarded-Host"))); h != "" && !strings.ContainsAny(h, "/?#@ ") {
			host = h
		}
	}
	return scheme + "://" + host
}

func firstValue(list string) string {
	v, _, _ := strings.Cut(list, ",")
	return v
}

func openUploadChunk(g *Generation, r *http.Request) bool {
	if clientToken(r, true) != "" {
		return false
	}
	_, _, ok := g.Resources.Upload(r.URL.Query().Get("upload_id"))
	return ok
}

func readEndpointBody(stream Stream, format string) ([]byte, llm.Event, *llm.Error) {
	ev := stream.Next()
	if ev.Type == llm.EventError {
		return nil, ev, ev.Error
	}
	var start llm.EndpointReply
	if ev.Type != llm.EventResponseStart || ev.Response == nil || json.Unmarshal(ev.Response.Raw, &start) != nil || start.ContentType == "" {
		return nil, ev, &llm.Error{Code: llm.CodeExtensionProtocol, Message: "the extension's endpoint reply does not start with its content type"}
	}
	if ev.Response.Format != format {
		return nil, ev, &llm.Error{Code: llm.CodeExtensionProtocol, Message: fmt.Sprintf("the extension answered a %s request with a %s reply", format, ev.Response.Format)}
	}
	var body []byte
	for {
		ev = stream.Next()
		switch ev.Type {
		case llm.EventNative:
			var chunk string
			if json.Unmarshal(ev.Raw, &chunk) != nil {
				return nil, ev, &llm.Error{Code: llm.CodeExtensionProtocol, Message: "an endpoint reply's body piece is not a JSON string"}
			}
			body = append(body, chunk...)
		case llm.EventFinish:
			return body, ev, nil
		case llm.EventError:
			return nil, ev, ev.Error
		default:
			return nil, ev, &llm.Error{Code: llm.CodeExtensionProtocol, Message: fmt.Sprintf("an endpoint reply carries a %s event", ev.Type)}
		}
	}
}

func madeInteraction(reply []byte) []string {
	var one struct {
		ID          string `json:"id"`
		Interaction struct {
			ID string `json:"id"`
		} `json:"interaction"`
	}
	if json.Unmarshal(reply, &one) == nil {
		if one.ID != "" {
			return []string{"interactions/" + one.ID}
		}
		return nil
	}
	events := sse.NewReader(bytes.NewReader(reply))
	for {
		ev, err := events.Next()
		if err != nil {
			return nil
		}
		if json.Unmarshal([]byte(ev.Data), &one) != nil {
			continue
		}
		if id := cmp.Or(one.Interaction.ID, one.ID); id != "" {
			return []string{"interactions/" + id}
		}
	}
}
