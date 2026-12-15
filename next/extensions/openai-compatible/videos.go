package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/openaiapi"
	"github.com/stdotwork/pluxy/next/sdk"
)

func videos(ctx context.Context, call sdk.Call, out *sdk.Stream) error {
	return videosTo(ctx, call, out, out.BodyWriter())
}

func videosTo(ctx context.Context, call sdk.Call, out bodySender, bw io.WriteCloser) error {
	var in llm.OpenAIREST
	switch call.Request.Native.Format {
	case llm.FormatXAIVideosEdits:
		in = llm.OpenAIREST{Method: http.MethodPost, Path: "videos/edits", Body: call.Request.Native.Body}
	case llm.FormatXAIVideosExtensions:
		in = llm.OpenAIREST{Method: http.MethodPost, Path: "videos/extensions", Body: call.Request.Native.Body}
	default:
		var job struct {
			RequestID string `json:"request_id"`
		}
		_ = json.Unmarshal(call.Request.Native.Body, &job)
		id := job.RequestID
		if id == "" || id == "." || id == ".." || strings.Contains(id, "/") {
			return openaiapi.RESTRefused("the video retrieve call's request_id is empty or not one path segment")
		}
		in = llm.OpenAIREST{Method: http.MethodGet, Path: "videos/" + url.PathEscape(id)}
	}
	return sendREST(ctx, call, in, out, bw)
}
