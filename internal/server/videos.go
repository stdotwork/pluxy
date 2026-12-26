package server

import (
	"cmp"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/stdotwork/pluxy/sdk/format/openaichat"
	"github.com/stdotwork/pluxy/sdk/llm"
)

const defaultVideoModel = "grok-imagine-video"

const videoJobLifetime = 24 * time.Hour

var videoCreateHeaders = []string{"x-idempotency-key"}

func videoCreateEndpoint(format string) endpoint {
	return endpoint{format: format, headers: videoCreateHeaders, defaultModel: defaultVideoModel, errorBody: xaiErrorBody, binds: bindField(kindVideo, "request_id"), creates: true}
}

func videoContinueEndpoint(format string) endpoint {
	ep := videoCreateEndpoint(format)
	ep.binds, ep.continues, ep.replyURLs = continuedVideoJob, true, videoURLsAtCore
	return ep
}

func continuedVideoJob(reply []byte) []binding {
	o := readObject(reply)
	return []binding{{kind: kindVideo, id: cmp.Or(o.text("request_id"), o.text("id")), expires: o.unixTime("expires_at")}}
}

var videoRetrieveEndpoint = endpoint{format: llm.FormatXAIVideosRetrieve, modelOptional: true, errorBody: xaiErrorBody, lookup: kindVideo, replyURLs: videoURLsAtCore}

const videoRetrievePattern = "GET /v1/videos/{request_id}"

func serveVideoRetrieve(w http.ResponseWriter, r *http.Request, g *Generation, ep endpoint) {
	arrived := time.Now()
	f := clientFormat{errorBody: ep.errorBody}
	if g.Endpoint == nil {
		f.writeError(w, &llm.Error{Code: llm.CodeNotFound, Status: http.StatusNotFound, Message: "this endpoint is not served"})
		return
	}
	id := strings.TrimSpace(r.PathValue("request_id"))
	if e := checkResourceID(id); e != nil {
		f.writeError(w, e)
		return
	}
	body, err := json.Marshal(map[string]string{"request_id": id})
	if err != nil {
		f.writeError(w, &llm.Error{Code: llm.CodeInternal, Message: err.Error()})
		return
	}
	keepBody(r, body)
	routeEndpoint(w, r, g, ep, endpointCall{arrived: arrived, body: body, resourceID: id, what: fmt.Sprintf("video request %q", id)})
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
