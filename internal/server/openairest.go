package server

import (
	"bytes"
	"cmp"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"mime"
	"mime/multipart"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/stdotwork/pluxy/internal/contrib"
	"github.com/stdotwork/pluxy/internal/jsonscan"
	"github.com/stdotwork/pluxy/internal/resources"
	"github.com/stdotwork/pluxy/sdk/bounded"
	"github.com/stdotwork/pluxy/sdk/llm"
	"github.com/stdotwork/pluxy/sdk/wirecase"
)

type restRoute struct {
	format       string
	method       string
	path         string
	lookup       string
	pinBy        func(body []byte) []binding
	binds        func(reply []byte) []binding
	refusal      string
	videoURLs    bool
	createsVideo bool
	modelOf      func(fields jsonObject) string
	replyURLs    func(body []byte, base string) []byte
}

var openAIRESTRoutes = []restRoute{
	{method: http.MethodPost, path: "files", binds: madeFile},
	{method: http.MethodGet, path: "files", binds: listedFiles},
	{method: http.MethodGet, path: "files/{id}", lookup: kindFile, binds: madeFile},
	{method: http.MethodDelete, path: "files/{id}", lookup: kindFile},
	{method: http.MethodGet, path: "files/{id}/content", lookup: kindFile},
	{method: http.MethodPost, path: "uploads", binds: madeUpload},
	{method: http.MethodPost, path: "uploads/{id}/parts", lookup: kindUpload},
	{method: http.MethodPost, path: "uploads/{id}/complete", lookup: kindUpload, binds: completedUpload},
	{method: http.MethodPost, path: "uploads/{id}/cancel", lookup: kindUpload},
	{method: http.MethodPost, path: "batches", pinBy: batchInputFile, binds: madeBatch},
	{method: http.MethodGet, path: "batches", binds: listedBatches},
	{method: http.MethodGet, path: "batches/{id}", lookup: kindBatch, binds: batchOutputFiles},
	{method: http.MethodPost, path: "batches/{id}/cancel", lookup: kindBatch, binds: batchOutputFiles},
	{method: http.MethodGet, path: "responses/{id}", lookup: kindResponse},
	{method: http.MethodDelete, path: "responses/{id}", lookup: kindResponse},
	{method: http.MethodPost, path: "responses/{id}/cancel", lookup: kindResponse},
	{method: http.MethodGet, path: "responses/{id}/input_items", lookup: kindResponse},
	{method: http.MethodPost, path: "videos", pinBy: videoCreateSources, binds: madeVideo, videoURLs: true, createsVideo: true},
	{method: http.MethodGet, path: "videos", binds: listedVideos, videoURLs: true},
	{method: http.MethodDelete, path: "videos/{id}", lookup: kindVideo},
	{method: http.MethodGet, path: "videos/{id}/content", lookup: kindVideo},
	{method: http.MethodPost, path: "videos/{id}/remix", lookup: kindVideo, binds: madeVideo, videoURLs: true, createsVideo: true},
}

var backgroundResponse = restRoute{method: http.MethodPost, path: "responses", pinBy: responseRefs, binds: madeResponse,
	refusal: "no account can serve a background response"}

func (rt restRoute) pattern() string {
	return rt.method + " /v1/" + rt.path
}

func (rt restRoute) endpoint(bindings *resources.Store) endpoint {
	ep := endpoint{format: cmp.Or(rt.format, llm.FormatOpenAIREST), modelOptional: true, lookup: rt.lookup, binds: rt.binds, bindings: bindings, replyURLs: rt.replyURLs,
		listed: slices.Contains([]string{"files", "uploads", "batches", "messages/batches"}, rt.path)}
	if rt.videoURLs {
		ep.replyURLs = videoURLsAtCore
	}
	if rt.format == llm.FormatAnthropicREST {
		ep.errorBody, ep.headers = messagesFormat.errorBody, anthropicRESTHeaders
	}
	return ep
}

func serveOpenAIREST(w http.ResponseWriter, r *http.Request, g *Generation, rt restRoute, ep endpoint) {
	arrived := time.Now()
	f := clientFormat{errorBody: ep.errorBody}
	if g.Endpoint == nil {
		f.writeError(w, &llm.Error{Code: llm.CodeNotFound, Status: http.StatusNotFound, Message: "this endpoint is not served"})
		return
	}
	path, id := rt.path, ""
	if strings.Contains(path, "{id}") {
		id = r.PathValue("id")
		if e := checkResourceID(id); e != nil {
			f.writeError(w, e)
			return
		}
		path = strings.Replace(path, "{id}", url.PathEscape(id), 1)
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
	routeOpenAIREST(w, r, g, rt, ep, restRequest{arrived: arrived, path: path, id: id, body: body})
}

type restRequest struct {
	arrived  time.Time
	path, id string
	body     []byte
	json     bool
}

func serveBackgroundResponse(w http.ResponseWriter, r *http.Request, g *Generation, bindings *resources.Store, arrived time.Time, body []byte) {
	if g.Endpoint == nil {
		responsesFormat.writeError(w, &llm.Error{Code: llm.CodeNotFound, Status: http.StatusNotFound, Message: "this endpoint is not served"})
		return
	}
	routeOpenAIREST(w, r, g, backgroundResponse, backgroundResponse.endpoint(bindings), restRequest{arrived: arrived, path: backgroundResponse.path, body: body, json: true})
}

func backgroundRequested(body []byte) bool {
	if !bytes.Contains(body, []byte(`"background"`)) {
		return false
	}
	var req struct {
		Background bool `json:"background"`
	}
	return json.Unmarshal(body, &req) == nil && req.Background
}

func routeOpenAIREST(w http.ResponseWriter, r *http.Request, g *Generation, rt restRoute, ep endpoint, in restRequest) {
	f := clientFormat{errorBody: ep.errorBody}
	path, id, body, arrived := in.path, in.id, in.body, in.arrived
	var e *llm.Error
	call := llm.OpenAIREST{Method: r.Method, Path: path, Query: r.URL.RawQuery, Body: json.RawMessage("null")}
	var fields jsonObject
	var pin []binding
	model := ""
	contentType := r.Header.Get("Content-Type")
	switch {
	case len(bytes.TrimSpace(body)) == 0:
		keepBody(r, nil)
	case in.json || jsonBody(contentType, body):
		if !json.Valid(body) {
			f.writeError(w, &llm.Error{Code: llm.CodeInvalidRequest, Status: http.StatusBadRequest, Scope: llm.ScopeRequest, Message: "the request body is not valid JSON"})
			return
		}
		keepBody(r, body)
		call.Body = body
		fields = readObject(body)
		model = fields.text("model")
		if rt.modelOf != nil {
			model = rt.modelOf(fields)
		}
		if rt.pinBy != nil {
			pin = rt.pinBy(body)
		}
	default:
		keepBody(r, nil)
		call.Raw = &llm.OpenAIRESTRaw{ContentType: contentType, Data: base64.StdEncoding.EncodeToString(body)}
		model = formField(contentType, body, "model")
	}
	raw, err := json.Marshal(call)
	if err != nil {
		f.writeError(w, &llm.Error{Code: llm.CodeInternal, Message: err.Error()})
		return
	}
	if g.Contributions != nil {
		if r, raw, e = g.bodyPhase(r, contrib.EntryEndpoint, ep.format, raw); e != nil {
			f.writeError(w, e)
			return
		}
	}
	what := ""
	if id != "" {
		what = fmt.Sprintf("%s %q", rt.lookup, id)
	}
	stream := string(fields["stream"]) == "true" || r.URL.Query().Get("stream") == "true"
	routeEndpoint(w, r, g, ep, endpointCall{arrived: arrived, body: raw, model: model, stream: stream, resourceID: id,
		what: what, pin: pin, forgets: r.Method == http.MethodDelete, refusal: rt.refusal})
}

func checkResourceID(id string) *llm.Error {
	if strings.TrimSpace(id) == "" || len(id) > resources.MaxIDBytes || id == "." || id == ".." || strings.ContainsAny(id, `/\`) {
		return &llm.Error{Code: llm.CodeInvalidRequest, Status: http.StatusBadRequest, Scope: llm.ScopeRequest,
			Message: fmt.Sprintf("the id in the path is empty, longer than %d bytes, or not one path segment", resources.MaxIDBytes)}
	}
	return nil
}

func jsonBody(contentType string, body []byte) bool {
	if wirecase.IsJSON(contentType) {
		return true
	}
	if wirecase.MediaType(contentType) != "" {
		return false
	}
	first := bytes.TrimSpace(body)[0]
	return first == '{' || first == '['
}

func formField(contentType string, body []byte, name string) string {
	_, params, err := mime.ParseMediaType(contentType)
	if err != nil || !wirecase.IsMediaType(contentType, "multipart/form-data") || params["boundary"] == "" {
		return ""
	}
	form := multipart.NewReader(bytes.NewReader(body), params["boundary"])
	for {
		part, err := form.NextPart()
		if err != nil {
			return ""
		}
		if part.FormName() == name && part.FileName() == "" {
			value, err := bounded.ReadAll(part, resources.MaxIDBytes)
			if err != nil {
				return ""
			}
			return strings.TrimSpace(string(value))
		}
	}
}

func fileBinding(o jsonObject) binding {
	return binding{kind: kindFile, id: o.text("id"), expires: o.unixTime("expires_at")}
}

func madeFile(reply []byte) []binding {
	return []binding{fileBinding(readObject(reply))}
}

func listedFiles(reply []byte) []binding {
	var out []binding
	for _, o := range readObject(reply).list("data") {
		out = append(out, fileBinding(o))
	}
	return out
}

func madeUpload(reply []byte) []binding {
	o := readObject(reply)
	return []binding{{kind: kindUpload, id: o.text("id"), expires: o.unixTime("expires_at")}}
}

func completedUpload(reply []byte) []binding {
	return []binding{fileBinding(readObject(reply).object("file"))}
}

func batchInputFile(body []byte) []binding {
	if id := readObject(body).text("input_file_id"); id != "" {
		return []binding{{kind: kindFile, id: id}}
	}
	return nil
}

func madeBatch(reply []byte) []binding {
	o := readObject(reply)
	return append([]binding{{kind: kindBatch, id: o.text("id")}, {kind: kindFile, id: o.text("input_file_id")}}, batchFiles(o)...)
}

func batchOutputFiles(reply []byte) []binding {
	return batchFiles(readObject(reply))
}

func batchFiles(o jsonObject) []binding {
	return []binding{{kind: kindFile, id: o.text("output_file_id")}, {kind: kindFile, id: o.text("error_file_id")}}
}

func listedBatches(reply []byte) []binding {
	var out []binding
	for _, o := range readObject(reply).list("data") {
		out = append(out, binding{kind: kindBatch, id: o.text("id")})
	}
	return out
}

func videoBinding(o jsonObject) binding {
	return binding{kind: kindVideo, id: o.text("id"), expires: o.unixTime("expires_at")}
}

func madeVideo(reply []byte) []binding {
	return []binding{videoBinding(readObject(reply))}
}

func listedVideos(reply []byte) []binding {
	var out []binding
	for _, o := range readObject(reply).list("data") {
		out = append(out, videoBinding(o))
	}
	return out
}

func videoCreateSources(raw []byte) []binding {
	body := readObject(raw)
	var out []binding
	if id := body.text("previous_job_id"); id != "" {
		out = append(out, binding{kind: kindVideo, id: id})
	}
	if id := body.object("input_reference").text("file_id"); id != "" {
		out = append(out, binding{kind: kindFile, id: id})
	}
	return out
}

func continuedVideo(body []byte) []binding {
	if id := readObject(body).object("video").text("id"); id != "" {
		return []binding{{kind: kindVideo, id: id}}
	}
	return nil
}

func madeResponse(reply []byte) []binding {
	o := readObject(reply)
	id := o.text("id")
	if id == "" {
		id = o.object("response").text("id")
	}
	return []binding{{kind: kindResponse, id: id}}
}

func responseRefs(body []byte) []binding {
	return namedResources(llm.FormatOpenAIResponses, body)
}

func namedResources(format string, body []byte) []binding {
	switch format {
	case llm.FormatXAIVideosEdits, llm.FormatXAIVideosExtensions:
		return continuedVideo(body)
	}
	if format != llm.FormatOpenAIChat && format != llm.FormatAnthropicMessages && !isResponsesFormat(format) {
		return nil
	}
	var refs []binding
	if id := previousResponseID(format, body); id != "" {
		refs = append(refs, binding{kind: kindResponse, id: id})
	}
	if !bytes.Contains(body, []byte(`"file_id"`)) {
		return refs
	}
	fileIDs := responsesFileIDs
	switch format {
	case llm.FormatOpenAIChat:
		fileIDs = chatFileIDs
	case llm.FormatAnthropicMessages:
		fileIDs = messagesFileIDs
	}
	for _, id := range fileIDs(body) {
		refs = append(refs, binding{kind: kindFile, id: id})
	}
	return refs
}

func isResponsesFormat(format string) bool {
	return format == llm.FormatOpenAIResponses || format == llm.FormatOpenAIResponsesCompact || format == llm.FormatOpenAIResponsesInputTokens
}

func previousResponseID(format string, body []byte) string {
	const field = "previous_response_id"
	if !isResponsesFormat(format) || !jsonscan.MayHaveMember(body, field) || !bytes.Contains(body, []byte(`"`+field+`"`)) {
		return ""
	}
	var req struct {
		PreviousResponseID string `json:"previous_response_id"`
	}
	if json.Unmarshal(body, &req) != nil || strings.TrimSpace(req.PreviousResponseID) == "" {
		return ""
	}
	return req.PreviousResponseID
}

type filePart struct {
	Type   string `json:"type"`
	FileID string `json:"file_id"`
	File   struct {
		FileID string `json:"file_id"`
	} `json:"file"`
}

func fileParts(raw json.RawMessage) []filePart {
	var parts []filePart
	_ = json.Unmarshal(raw, &parts)
	return parts
}

func chatFileIDs(body []byte) []string {
	var req struct {
		Messages []struct {
			Content json.RawMessage `json:"content"`
		} `json:"messages"`
	}
	_ = json.Unmarshal(body, &req)
	var ids []string
	for _, m := range req.Messages {
		for _, p := range fileParts(m.Content) {
			if p.Type == "file" && p.File.FileID != "" {
				ids = append(ids, p.File.FileID)
			}
		}
	}
	return ids
}

func responsesFileIDs(body []byte) []string {
	var req struct {
		Input json.RawMessage `json:"input"`
	}
	var items []struct {
		Type    string          `json:"type"`
		Content json.RawMessage `json:"content"`
		Output  json.RawMessage `json:"output"`
	}
	if json.Unmarshal(body, &req) != nil {
		return nil
	}
	_ = json.Unmarshal(req.Input, &items)
	var ids []string
	for _, it := range items {
		parts := fileParts(it.Content)
		if it.Type == "function_call_output" {
			parts = append(parts, fileParts(it.Output)...)
		}
		for _, p := range parts {
			if (p.Type == "input_file" || p.Type == "input_image") && p.FileID != "" {
				ids = append(ids, p.FileID)
			}
		}
	}
	return ids
}
