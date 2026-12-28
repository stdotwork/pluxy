package main

import (
	"bytes"
	"cmp"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/stdotwork/pluxy/sdk"
	"github.com/stdotwork/pluxy/sdk/llm"
	"github.com/stdotwork/pluxy/sdk/wirecase"
)

const (
	openAIVideoPrefix = "video_"
	defaultVideoModel = "grok-imagine-video"
)

var videoCreatePaths = map[string]string{
	llm.FormatXAIVideosGenerations: "/videos/generations",
	llm.FormatXAIVideosEdits:       "/videos/edits",
	llm.FormatXAIVideosExtensions:  "/videos/extensions",
}

type videoSizeSpec struct {
	aspectRatio string
	resolution  string
}

var openAIVideoSizes = map[string]videoSizeSpec{
	"720x1280":  {aspectRatio: "9:16", resolution: "720p"},
	"1280x720":  {aspectRatio: "16:9", resolution: "720p"},
	"1024x1792": {aspectRatio: "9:16", resolution: "1080p"},
	"1792x1024": {aspectRatio: "16:9", resolution: "1080p"},
}

type openAIVideo struct {
	ID                 string          `json:"id"`
	Object             string          `json:"object"`
	CreatedAt          int64           `json:"created_at,omitempty"`
	Status             string          `json:"status"`
	Progress           int             `json:"progress"`
	Model              string          `json:"model,omitempty"`
	Prompt             string          `json:"prompt,omitempty"`
	Seconds            string          `json:"seconds,omitempty"`
	Size               string          `json:"size,omitempty"`
	RemixedFromVideoID string          `json:"remixed_from_video_id,omitempty"`
	Error              *openAIVideoErr `json:"error,omitempty"`
}

type openAIVideoErr struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

type xaiVideoStatus struct {
	Status   string  `json:"status"`
	Progress float64 `json:"progress"`
	Model    string  `json:"model"`
	Video    *struct {
		URL      string      `json:"url"`
		Duration json.Number `json:"duration"`
	} `json:"video"`
	Error json.RawMessage `json:"error"`
}

func (st xaiVideoStatus) failure() (code, message string) {
	var e struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	}
	if json.Unmarshal(st.Error, &e) != nil {
		_ = json.Unmarshal(st.Error, &e.Message)
	}
	return strings.TrimSpace(e.Code), strings.TrimSpace(e.Message)
}

func isVideoFormat(format string) bool {
	_, create := videoCreatePaths[format]
	return create || format == llm.FormatXAIVideosRetrieve
}

func videoAccount(call sdk.Call) (settings, target, error) {
	s, err := readSettings(call.Account.Settings)
	if err != nil {
		return settings{}, target{}, err
	}
	tg, err := accountTarget(s, call.Account.Credential)
	if err != nil {
		return settings{}, target{}, err
	}
	return s, tg, nil
}

func newVideoRequest(ctx context.Context, s settings, tg target, method, path string, body []byte, idempotencyKey string) (*http.Request, error) {
	var reader io.Reader
	if body != nil {
		reader = bytes.NewReader(body)
	}
	hreq, err := http.NewRequestWithContext(ctx, method, tg.base+path, reader)
	if err != nil {
		return nil, &llm.Error{Code: llm.CodeInvalidRequest, Scope: llm.ScopeCredential, Message: "bad base_url: " + err.Error()}
	}
	if body != nil {
		hreq.Header.Set("Content-Type", "application/json")
	}
	if key := strings.TrimSpace(idempotencyKey); key != "" {
		hreq.Header.Set("x-idempotency-key", key)
	}
	hreq.Header.Set("Authorization", "Bearer "+tg.token)
	hreq.Header.Set("Accept", "application/json")
	if tg.cli {
		setCLIIdentity(hreq, floors.cachedClientVersion(tg.base, s))
	} else {
		hreq.Header.Set("User-Agent", "pluxy-xai/"+version)
	}
	return hreq, nil
}

func doVideoRequest(ctx context.Context, hreq *http.Request, model string, create, continues bool) ([]byte, error) {
	sent := func() bool { return false }
	if create {
		hreq, sent = sdk.TrackSend(hreq)
	}
	resp, err := client.Do(hreq)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if create && sent() {
			return nil, &llm.Error{Code: llm.CodeUnavailable, Scope: llm.ScopeEndpoint,
				Message: "xAI did not reply to the video request, and the video may have been created: " + err.Error()}
		}
		return nil, &llm.Error{Code: llm.CodeUnavailable, Scope: llm.ScopeEndpoint, Retryable: create || sdk.Retryable(err), Message: "upstream unreachable: " + err.Error()}
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		e := replyError(resp, model)
		switch {
		case !create && resp.StatusCode == http.StatusNotFound,
			continues && resp.StatusCode == http.StatusNotFound && !(e.Code == llm.CodeNotFound && e.Retryable):
			e.Code, e.Scope, e.Retryable = llm.CodeUnsupported, llm.ScopeCredential, true
		case e.Code == llm.CodeNotFound && !e.Retryable:
			e.Scope = llm.ScopeRequest
		}
		return nil, e
	}
	reply, err := sdk.ReadReply(ctx, resp)
	if err != nil {
		return nil, err
	}
	if !json.Valid(reply) || !bytes.HasPrefix(bytes.TrimSpace(reply), []byte("{")) {
		return nil, &llm.Error{Code: llm.CodeUpstream, Scope: llm.ScopeEndpoint, Message: "the upstream video reply is not a JSON object"}
	}
	return reply, nil
}

func pollXAIVideo(ctx context.Context, s settings, tg target, rid string) ([]byte, error) {
	hreq, err := newVideoRequest(ctx, s, tg, http.MethodGet, "/videos/"+url.PathEscape(rid), nil, "")
	if err != nil {
		return nil, err
	}
	return doVideoRequest(ctx, hreq, "", false, false)
}

func sendJSONReply(out *sdk.Stream, format string, reply []byte) error {
	if err := out.StartBody(format, "application/json"); err != nil {
		return err
	}
	if err := out.Body(string(reply)); err != nil {
		return err
	}
	return out.Finish(llm.Finish{Reason: llm.FinishStop}, nil)
}

func videos(ctx context.Context, call sdk.Call, out *sdk.Stream) error {
	req := call.Request
	s, tg, err := videoAccount(call)
	if err != nil {
		return err
	}
	if req.Native.Format == llm.FormatXAIVideosRetrieve {
		var in struct {
			RequestID string `json:"request_id"`
		}
		if json.Unmarshal(req.Native.Body, &in) != nil || strings.TrimSpace(in.RequestID) == "" {
			return &llm.Error{Code: llm.CodeInvalidRequest, Scope: llm.ScopeRequest, Message: "the video retrieve call names no request_id"}
		}
		rawID := strings.TrimSpace(in.RequestID)
		rid, openAIShaped := strings.CutPrefix(rawID, openAIVideoPrefix)
		if rid == "" {
			return &llm.Error{Code: llm.CodeInvalidRequest, Scope: llm.ScopeRequest, Message: "the video retrieve call names no request_id"}
		}
		reply, err := pollXAIVideo(ctx, s, tg, rid)
		if err != nil {
			return err
		}
		if openAIShaped {
			reply, err = formatOpenAIVideoStatus(rawID, reply)
			if err != nil {
				return err
			}
		}
		return sendJSONReply(out, req.Native.Format, reply)
	}
	body, err := videoBody(req.Native.Body, req.Model)
	if err != nil {
		return err
	}
	hreq, err := newVideoRequest(ctx, s, tg, http.MethodPost, videoCreatePaths[req.Native.Format], body, req.Native.Headers["x-idempotency-key"])
	if err != nil {
		return err
	}
	continues := req.Native.Format == llm.FormatXAIVideosEdits || req.Native.Format == llm.FormatXAIVideosExtensions
	reply, err := doVideoRequest(ctx, hreq, req.Model, true, continues)
	if err != nil {
		return err
	}
	return sendJSONReply(out, req.Native.Format, reply)
}

func openAIRESTVideos(ctx context.Context, call sdk.Call, out *sdk.Stream) error {
	var in llm.OpenAIREST
	if json.Unmarshal(call.Request.Native.Body, &in) != nil {
		return badRequest("the openai.rest call is not an OpenAIREST object")
	}
	segments := strings.Split(in.Path, "/")
	switch {
	case in.Method == http.MethodPost && in.Path == "videos":
		return openAIVideoCreate(ctx, call, in, out)
	case in.Method == http.MethodDelete && len(segments) == 2 && segments[0] == "videos" && segments[1] != "":
		id, err := unescapeVideoID(segments[1])
		if err != nil {
			return err
		}
		return openAIVideoDelete(ctx, call, id, out)
	case in.Method == http.MethodGet && len(segments) == 3 && segments[0] == "videos" && segments[1] != "" && segments[2] == "content":
		id, err := unescapeVideoID(segments[1])
		if err != nil {
			return err
		}
		return openAIVideoContent(ctx, call, id, in.Query, out)
	case in.Method == http.MethodPost && len(segments) == 3 && segments[0] == "videos" && segments[1] != "" && segments[2] == "remix":
		id, err := unescapeVideoID(segments[1])
		if err != nil {
			return err
		}
		return openAIVideoRemix(ctx, call, id, in, out)
	default:
		return &llm.Error{Code: llm.CodeUnsupported, Scope: llm.ScopeCredential, Retryable: true, Message: "the xAI extension does not serve this endpoint call"}
	}
}

func unescapeVideoID(seg string) (string, error) {
	id, err := url.PathUnescape(seg)
	if err != nil || strings.TrimSpace(id) == "" {
		return "", badRequest("invalid video id")
	}
	return id, nil
}

func openAIVideoCreate(ctx context.Context, call sdk.Call, in llm.OpenAIREST, out *sdk.Stream) error {
	xaiBody, model, prompt, secondsOut, size, err := buildOpenAIVideoCreate(in, call.Request.Model)
	if err != nil {
		return err
	}
	s, tg, err := videoAccount(call)
	if err != nil {
		return err
	}
	hreq, err := newVideoRequest(ctx, s, tg, http.MethodPost, "/videos/generations", xaiBody, "")
	if err != nil {
		return err
	}
	reply, err := doVideoRequest(ctx, hreq, model, true, false)
	if err != nil {
		return err
	}
	rid, err := parseCreatedVideoID(reply)
	if err != nil {
		return err
	}
	v := openAIVideo{
		ID:        openAIVideoPrefix + rid,
		Object:    "video",
		CreatedAt: time.Now().Unix(),
		Status:    "queued",
		Progress:  0,
		Model:     model,
		Prompt:    prompt,
		Seconds:   secondsOut,
		Size:      size,
	}
	encoded, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return sendJSONReply(out, call.Request.Native.Format, encoded)
}

func buildOpenAIVideoCreate(in llm.OpenAIREST, reqModel string) (body []byte, model, prompt, secondsOut, size string, err error) {
	xaiBody := map[string]any{}
	var bodyModel string
	var secondsVal any
	if in.Raw != nil {
		var rerr error
		xaiBody, bodyModel, prompt, secondsVal, size, rerr = parseMultipartVideoCreate(in.Raw)
		if rerr != nil {
			return nil, "", "", "", "", rerr
		}
	} else if len(in.Body) > 0 && string(bytes.TrimSpace(in.Body)) != "null" {
		m, derr := decodeObject(in.Body)
		if derr != nil || m == nil {
			return nil, "", "", "", "", badRequest("the video request body is not a JSON object")
		}
		for k, v := range m {
			switch k {
			case "prompt":
				s, ok := v.(string)
				if !ok && v != nil {
					return nil, "", "", "", "", badRequest("prompt must be a string")
				}
				prompt = s
			case "model":
				s, ok := v.(string)
				if !ok && v != nil {
					return nil, "", "", "", "", badRequest("model must be a string")
				}
				bodyModel = strings.TrimSpace(s)
			case "seconds":
				secondsVal = v
			case "size":
				s, ok := v.(string)
				if !ok && v != nil {
					return nil, "", "", "", "", badRequest("size must be a string")
				}
				size = strings.TrimSpace(s)
			case "input_reference":
				if v != nil {
					ref, ok := v.(map[string]any)
					if !ok {
						return nil, "", "", "", "", badRequest("input_reference must be an object")
					}
					if _, has := m["image"]; has {
						continue
					}
					if u, _ := ref["image_url"].(string); strings.TrimSpace(u) != "" {
						xaiBody["image"] = map[string]any{"url": strings.TrimSpace(u)}
					} else if fid, _ := ref["file_id"].(string); strings.TrimSpace(fid) != "" {
						xaiBody["image"] = map[string]any{"file_id": strings.TrimSpace(fid)}
					}
				}
			default:
				xaiBody[k] = v
			}
		}
	}

	if strings.TrimSpace(prompt) == "" {
		return nil, "", "", "", "", badRequest("prompt is required")
	}
	model = strings.TrimSpace(reqModel)
	if model == "" {
		model = bodyModel
	}
	if model == "" {
		model = defaultVideoModel
	}
	xaiBody["model"] = model
	xaiBody["prompt"] = prompt

	if secondsVal != nil {
		dur, ok, serr := parseSeconds(secondsVal)
		if serr != nil {
			return nil, "", "", "", "", serr
		}
		if ok {
			if _, has := xaiBody["duration"]; !has {
				xaiBody["duration"] = dur
			}
		}
	}
	if size != "" {
		spec, ok := openAIVideoSizes[size]
		if !ok {
			return nil, "", "", "", "", badRequest("unsupported size " + size + "; allowed values: 720x1280, 1280x720, 1024x1792, 1792x1024")
		}
		if _, has := xaiBody["aspect_ratio"]; !has {
			xaiBody["aspect_ratio"] = spec.aspectRatio
		}
		if _, has := xaiBody["resolution"]; !has {
			xaiBody["resolution"] = spec.resolution
		}
	}

	videoImageRefs(xaiBody)
	secondsOut = formatDurationValue(xaiBody["duration"])
	body, err = marshal(xaiBody)
	if err != nil {
		return nil, "", "", "", "", err
	}
	return body, model, prompt, secondsOut, size, nil
}

func parseMultipartVideoCreate(raw *llm.OpenAIRESTRaw) (xaiBody map[string]any, model, prompt string, secondsVal any, size string, err error) {
	data, derr := base64.StdEncoding.DecodeString(raw.Data)
	if derr != nil || strings.TrimSpace(raw.ContentType) == "" {
		return nil, "", "", nil, "", badRequest("the openai.rest call's raw body needs its content type and base64 data")
	}
	_, params, perr := mime.ParseMediaType(raw.ContentType)
	if perr != nil || !wirecase.IsMediaType(raw.ContentType, "multipart/form-data") || params["boundary"] == "" {
		return nil, "", "", nil, "", badRequest("expected multipart/form-data body")
	}
	xaiBody = map[string]any{}
	mr := multipart.NewReader(bytes.NewReader(data), params["boundary"])
	for {
		part, nerr := mr.NextPart()
		if nerr == io.EOF {
			break
		}
		if nerr != nil {
			return nil, "", "", nil, "", badRequest("invalid multipart body: " + nerr.Error())
		}
		partData, rerr := io.ReadAll(part)
		_ = part.Close()
		if rerr != nil {
			return nil, "", "", nil, "", badRequest("reading multipart part: " + rerr.Error())
		}
		name := part.FormName()
		if name == "input_reference" && (part.FileName() != "" || wirecase.HasTopType(part.Header.Get("Content-Type"), "image")) {
			ct := wirecase.MediaType(part.Header.Get("Content-Type"))
			if ct == "" || wirecase.IsMediaType(ct, "application/octet-stream") {
				ct = wirecase.MediaType(http.DetectContentType(partData))
			}
			if ct == "" {
				ct = "image/png"
			}
			xaiBody["image"] = map[string]any{"url": "data:" + ct + ";base64," + base64.StdEncoding.EncodeToString(partData)}
			continue
		}
		val := strings.TrimSpace(string(partData))
		switch name {
		case "prompt":
			prompt = string(partData)
		case "model":
			model = val
		case "seconds":
			if val != "" {
				secondsVal = val
			}
		case "size":
			size = val
		case "aspect_ratio":
			if val != "" {
				xaiBody["aspect_ratio"] = val
			}
		case "resolution":
			if val != "" {
				xaiBody["resolution"] = val
			}
		case "duration":
			if val != "" {
				d, cerr := strconv.Atoi(val)
				if cerr != nil {
					return nil, "", "", nil, "", badRequest("duration must be an integer")
				}
				xaiBody["duration"] = d
			}
		case "input_reference[image_url]":
			if val != "" {
				xaiBody["image"] = map[string]any{"url": val}
			}
		case "input_reference[file_id]":
			if val != "" {
				xaiBody["image"] = map[string]any{"file_id": val}
			}
		}
	}
	return xaiBody, model, prompt, secondsVal, size, nil
}

func parseSeconds(v any) (int, bool, error) {
	var n int
	switch x := v.(type) {
	case string:
		s := strings.TrimSpace(x)
		if s == "" {
			return 0, false, nil
		}
		i, err := strconv.Atoi(s)
		if err != nil {
			return 0, false, badRequest("seconds must be an integer between 1 and 15")
		}
		n = i
	case json.Number:
		i, err := strconv.Atoi(strings.TrimSpace(x.String()))
		if err != nil {
			return 0, false, badRequest("seconds must be an integer between 1 and 15")
		}
		n = i
	case int:
		n = x
	default:
		return 0, false, badRequest("seconds must be an integer between 1 and 15")
	}
	if n < 1 || n > 15 {
		return 0, false, badRequest("seconds must be an integer between 1 and 15")
	}
	return n, true, nil
}

func formatDurationValue(v any) string {
	switch x := v.(type) {
	case int:
		return strconv.Itoa(x)
	case int64:
		return strconv.FormatInt(x, 10)
	case json.Number:
		return strings.TrimSpace(x.String())
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	case string:
		return strings.TrimSpace(x)
	default:
		return ""
	}
}

func parseCreatedVideoID(reply []byte) (string, error) {
	var created struct {
		RequestID string `json:"request_id"`
	}
	if json.Unmarshal(reply, &created) != nil || strings.TrimSpace(created.RequestID) == "" {
		return "", &llm.Error{Code: llm.CodeUpstream, Scope: llm.ScopeEndpoint, Message: "the upstream video reply has no request_id"}
	}
	return strings.TrimSpace(created.RequestID), nil
}

func formatOpenAIVideoStatus(id string, reply []byte) ([]byte, error) {
	var st xaiVideoStatus
	if err := json.Unmarshal(reply, &st); err != nil {
		return nil, &llm.Error{Code: llm.CodeUpstream, Scope: llm.ScopeEndpoint, Message: "the upstream video reply is not a valid JSON object"}
	}
	v := openAIVideo{
		ID:       id,
		Object:   "video",
		Model:    st.Model,
		Progress: int(st.Progress),
	}
	if st.Video != nil && strings.TrimSpace(st.Video.Duration.String()) != "" {
		v.Seconds = strings.TrimSpace(st.Video.Duration.String())
	}
	switch st.Status {
	case "pending":
		if st.Progress == 0 {
			v.Status = "queued"
		} else {
			v.Status = "in_progress"
		}
	case "done":
		v.Progress = 100
		if st.Video != nil && strings.TrimSpace(st.Video.URL) != "" {
			v.Status = "completed"
		} else {
			v.Status = "failed"
			v.Error = &openAIVideoErr{Code: "moderation_blocked", Message: "the video was withheld by moderation"}
		}
	case "failed":
		v.Status = "failed"
		code, msg := st.failure()
		v.Error = &openAIVideoErr{Code: cmp.Or(code, "video_failed"), Message: cmp.Or(msg, "video generation failed")}
	case "expired":
		v.Status = "failed"
		_, msg := st.failure()
		v.Error = &openAIVideoErr{Code: "video_expired", Message: cmp.Or(msg, "the video expired")}
	default:
		v.Status = "in_progress"
	}
	return json.Marshal(v)
}

func openAIVideoContent(ctx context.Context, call sdk.Call, id, rawQuery string, out *sdk.Stream) error {
	q, err := url.ParseQuery(rawQuery)
	if err != nil {
		return badRequest("invalid query string")
	}
	rid := strings.TrimPrefix(id, openAIVideoPrefix)
	if rid == "" {
		return badRequest("invalid video id")
	}
	s, tg, err := videoAccount(call)
	if err != nil {
		return err
	}
	reply, err := pollXAIVideo(ctx, s, tg, rid)
	if err != nil {
		return err
	}
	if variant := strings.TrimSpace(q.Get("variant")); variant != "" && variant != "video" {
		return &llm.Error{Code: llm.CodeUnsupported, Status: http.StatusBadRequest, Scope: llm.ScopeRequest, Message: "xAI has no thumbnail or spritesheet"}
	}
	var st xaiVideoStatus
	if json.Unmarshal(reply, &st) != nil {
		return &llm.Error{Code: llm.CodeUpstream, Scope: llm.ScopeEndpoint, Message: "the upstream video reply is not a valid JSON object"}
	}
	if st.Status != "done" {
		return &llm.Error{Code: llm.CodeInvalidRequest, Status: http.StatusBadRequest, Scope: llm.ScopeRequest,
			Message: fmt.Sprintf("video is not ready for download (status: %s)", st.Status)}
	}
	if st.Video == nil || strings.TrimSpace(st.Video.URL) == "" {
		return &llm.Error{Code: llm.CodeInvalidRequest, Status: http.StatusBadRequest, Scope: llm.ScopeRequest,
			Message: "video is not available for download (status: failed)"}
	}
	rawURL := strings.TrimSpace(st.Video.URL)
	parsed, err := url.Parse(rawURL)
	if err != nil || parsed.Host == "" || !(wirecase.HasScheme(rawURL, "https") || wirecase.HasScheme(rawURL, "http") && wirecase.HasScheme(tg.base, "http")) {
		return &llm.Error{Code: llm.CodeUpstream, Scope: llm.ScopeRequest, Message: "the video's download URL is not https"}
	}
	dlReq, err := http.NewRequestWithContext(sdk.WithoutAccountHeaders(ctx), http.MethodGet, parsed.String(), nil)
	if err != nil {
		return &llm.Error{Code: llm.CodeUpstream, Scope: llm.ScopeRequest, Message: "bad video download url: " + err.Error()}
	}
	dlReq.Header.Set("User-Agent", "pluxy-xai/"+version)
	resp, err := client.Do(dlReq)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return &llm.Error{Code: llm.CodeUnavailable, Scope: llm.ScopeRequest, Retryable: sdk.Retryable(err), Message: "video download failed: " + err.Error()}
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusForbidden || resp.StatusCode == http.StatusNotFound:
		return &llm.Error{Code: llm.CodeNotFound, Status: http.StatusNotFound, Scope: llm.ScopeRequest,
			Message: fmt.Sprintf("the video's download URL has expired (status %d)", resp.StatusCode)}
	case resp.StatusCode < 200 || resp.StatusCode > 299:
		return &llm.Error{Code: llm.CodeUpstream, Scope: llm.ScopeRequest, Status: resp.StatusCode,
			Message: fmt.Sprintf("video download returned status %d", resp.StatusCode)}
	}
	replyType := strings.TrimSpace(resp.Header.Get("Content-Type"))
	if replyType == "" {
		replyType = "video/mp4"
	}
	format := call.Request.Native.Format
	if err := out.StartBody(format, replyType); err != nil {
		return err
	}
	bw := out.BodyWriter()
	var dst io.Writer = bw
	var enc io.WriteCloser
	if llm.EndpointBodyIsBase64(format, replyType) {
		enc = base64.NewEncoder(base64.StdEncoding, bw)
		dst = enc
	}
	if _, err := io.Copy(dst, resp.Body); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return &llm.Error{Code: llm.CodeUpstream, Scope: llm.ScopeRequest, Message: "reading video content: " + err.Error()}
	}
	if enc != nil {
		if err := enc.Close(); err != nil {
			return err
		}
	}
	if err := bw.Close(); err != nil {
		return err
	}
	return out.Finish(llm.Finish{Reason: llm.FinishStop}, nil)
}

func openAIVideoDelete(ctx context.Context, call sdk.Call, id string, out *sdk.Stream) error {
	rid := strings.TrimPrefix(id, openAIVideoPrefix)
	if rid == "" {
		return badRequest("invalid video id")
	}
	s, tg, err := videoAccount(call)
	if err != nil {
		return err
	}
	if _, err := pollXAIVideo(ctx, s, tg, rid); err != nil {
		return err
	}
	encoded, err := json.Marshal(struct {
		ID      string `json:"id"`
		Object  string `json:"object"`
		Deleted bool   `json:"deleted"`
	}{
		ID:      id,
		Object:  "video.deleted",
		Deleted: true,
	})
	if err != nil {
		return err
	}
	return sendJSONReply(out, call.Request.Native.Format, encoded)
}

func openAIVideoRemix(ctx context.Context, call sdk.Call, id string, in llm.OpenAIREST, out *sdk.Stream) error {
	var reqBody struct {
		Prompt string `json:"prompt"`
	}
	if len(in.Body) == 0 || string(bytes.TrimSpace(in.Body)) == "null" || json.Unmarshal(in.Body, &reqBody) != nil || strings.TrimSpace(reqBody.Prompt) == "" {
		return badRequest("prompt is required")
	}
	rid := strings.TrimPrefix(id, openAIVideoPrefix)
	if rid == "" {
		return badRequest("invalid video id")
	}
	s, tg, err := videoAccount(call)
	if err != nil {
		return err
	}
	pollReply, err := pollXAIVideo(ctx, s, tg, rid)
	if err != nil {
		return err
	}
	var st xaiVideoStatus
	if json.Unmarshal(pollReply, &st) != nil {
		return &llm.Error{Code: llm.CodeUpstream, Scope: llm.ScopeEndpoint, Message: "the upstream video reply is not a valid JSON object"}
	}
	if st.Status != "done" || st.Video == nil || strings.TrimSpace(st.Video.URL) == "" {
		status := st.Status
		if status == "done" {
			status = "failed"
		}
		return &llm.Error{Code: llm.CodeInvalidRequest, Status: http.StatusBadRequest, Scope: llm.ScopeRequest,
			Message: fmt.Sprintf("source video is not ready to remix (status: %s)", status)}
	}
	model := strings.TrimSpace(st.Model)
	if model == "" {
		model = strings.TrimSpace(call.Request.Model)
	}
	if model == "" {
		model = defaultVideoModel
	}
	editBody, err := marshal(map[string]any{
		"model":  model,
		"prompt": reqBody.Prompt,
		"video":  map[string]any{"url": strings.TrimSpace(st.Video.URL)},
	})
	if err != nil {
		return err
	}
	hreq, err := newVideoRequest(ctx, s, tg, http.MethodPost, "/videos/edits", editBody, "")
	if err != nil {
		return err
	}
	reply, err := doVideoRequest(ctx, hreq, model, true, false)
	if err != nil {
		return err
	}
	newID, err := parseCreatedVideoID(reply)
	if err != nil {
		return err
	}
	v := openAIVideo{
		ID:                 openAIVideoPrefix + newID,
		Object:             "video",
		CreatedAt:          time.Now().Unix(),
		Status:             "queued",
		Progress:           0,
		Model:              model,
		Prompt:             reqBody.Prompt,
		RemixedFromVideoID: id,
	}
	encoded, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return sendJSONReply(out, call.Request.Native.Format, encoded)
}

func videoBody(raw []byte, model string) ([]byte, error) {
	m, err := decodeObject(raw)
	if err != nil || m == nil {
		return nil, &llm.Error{Code: llm.CodeInvalidRequest, Scope: llm.ScopeRequest, Message: "the video request body is not a JSON object"}
	}
	if model != "" {
		m["model"] = model
	}
	videoImageRefs(m)
	return marshal(m)
}

func videoImageRefs(v any) {
	switch node := v.(type) {
	case map[string]any:
		for key, child := range node {
			switch key {
			case "image":
				videoImageRef(child)
			case "reference_images":
				if refs, ok := child.([]any); ok {
					for _, ref := range refs {
						videoImageRef(ref)
					}
				}
			}
			videoImageRefs(child)
		}
	case []any:
		for _, child := range node {
			videoImageRefs(child)
		}
	}
}

func videoImageRef(v any) {
	ref, ok := v.(map[string]any)
	if !ok {
		return
	}
	alias, has := ref["image_url"]
	if !has {
		return
	}
	u, _ := ref["url"].(string)
	if strings.TrimSpace(u) == "" {
		switch a := alias.(type) {
		case string:
			u = a
		case map[string]any:
			u, _ = a["url"].(string)
		}
	}
	if u = strings.TrimSpace(u); u == "" {
		return
	}
	ref["url"] = u
	delete(ref, "image_url")
}
