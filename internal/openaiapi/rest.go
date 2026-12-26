package openaiapi

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/url"
	"path"
	"slices"
	"strings"

	"github.com/stdotwork/pluxy/sdk"
	"github.com/stdotwork/pluxy/sdk/format/openairesponses"
	"github.com/stdotwork/pluxy/sdk/llm"
	"github.com/stdotwork/pluxy/sdk/wirecase"
)

func ParseREST(call sdk.Call) (llm.OpenAIREST, error) {
	var in llm.OpenAIREST
	if json.Unmarshal(call.Request.Native.Body, &in) != nil {
		return in, RESTRefused("the " + call.Request.Native.Format + " call is not an OpenAIREST object")
	}
	switch in.Method {
	case http.MethodGet, http.MethodPost, http.MethodDelete:
	default:
		return in, RESTRefused("the " + call.Request.Native.Format + " call's method must be GET, POST or DELETE")
	}
	return in, nil
}

func CreatesResponse(in llm.OpenAIREST) bool {
	return in.Method == http.MethodPost && in.Path == "responses"
}

func (u Upstream) REST(ctx context.Context, call sdk.Call, in llm.OpenAIREST, out Sender, bw io.WriteCloser) error {
	req, err := RESTRequest(ctx, u.BaseURL, in, call.Request.Model)
	if err != nil {
		return err
	}
	if call.Request.Stream {
		req.Header.Set("Accept", "text/event-stream")
	}
	u.SetKey(req, call.Request.Native)
	resp, err := u.Client.Do(req)
	if err != nil {
		return RequestFailed(ctx, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		e := u.ReplyError(resp, call.Request.Model)
		if CreatesResponse(in) {
			StoredNotHere(e, nil, PreviousResponseID(in.Body))
		}
		return RESTNotHere(e, in.Path)
	}
	return RelayREST(ctx, resp, call.Request.Native.Format, out, bw)
}

func RESTRequest(ctx context.Context, baseURL string, in llm.OpenAIREST, model string) (*http.Request, error) {
	target, err := restURL(baseURL, in.Path, in.Query)
	if err != nil {
		return nil, err
	}
	body, contentType, err := restBody(in, model)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, in.Method, target, body)
	if err != nil {
		return nil, &llm.Error{Code: llm.CodeInvalidRequest, Message: "bad base_url: " + err.Error(), Scope: llm.ScopeCredential}
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	return req, nil
}

func RelayREST(ctx context.Context, resp *http.Response, format string, out Sender, bw io.WriteCloser) error {
	replyType := resp.Header.Get("Content-Type")
	if replyType == "" {
		replyType = "application/octet-stream"
	}
	if err := out.StartReply(format, endpointReply(resp, replyType)); err != nil {
		return err
	}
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
		return &llm.Error{Code: llm.CodeUpstream, Message: "reading upstream response: " + err.Error(), Scope: llm.ScopeEndpoint}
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

func RESTRefused(msg string) *llm.Error {
	return &llm.Error{Code: llm.CodeInvalidRequest, Status: http.StatusBadRequest, Scope: llm.ScopeRequest, Message: msg}
}

func restURL(baseURL, p, query string) (string, error) {
	base, err := url.Parse(strings.TrimRight(baseURL, "/"))
	if err != nil {
		return "", &llm.Error{Code: llm.CodeInvalidRequest, Message: "bad base_url: " + err.Error(), Scope: llm.ScopeCredential}
	}
	if p == "" || strings.HasPrefix(p, "/") || strings.ContainsAny(p, "?#") {
		return "", RESTRefused("the call's path is empty, absolute, or holds a query")
	}
	u, err := url.Parse(base.String() + "/" + p)
	if err != nil || u.Scheme != base.Scheme || u.Host != base.Host {
		return "", RESTRefused("the call's path is not a path under base_url")
	}
	if !strings.HasPrefix(path.Clean(strings.ReplaceAll(u.Path, `\`, "/")), base.Path+"/") {
		return "", RESTRefused("the call's path leaves base_url")
	}
	u.RawQuery = query
	return u.String(), nil
}

func restBody(in llm.OpenAIREST, model string) (io.Reader, string, error) {
	if in.Raw != nil {
		data, err := base64.StdEncoding.DecodeString(in.Raw.Data)
		if err != nil || strings.TrimSpace(in.Raw.ContentType) == "" {
			return nil, "", RESTRefused("the call's raw body needs its content type and base64 data")
		}
		return bytes.NewReader(withFormModel(data, in.Raw.ContentType, model)), in.Raw.ContentType, nil
	}
	if len(in.Body) == 0 || string(in.Body) == "null" {
		return nil, "", nil
	}
	body := []byte(in.Body)
	var fields map[string]json.RawMessage
	if json.Unmarshal(body, &fields) == nil && fields["model"] != nil {
		renamed, _, err := WithModel(body, fields, model)
		if err != nil {
			return nil, "", err
		}
		body = renamed
	}
	return bytes.NewReader(body), "application/json", nil
}

func withFormModel(data []byte, contentType, model string) []byte {
	_, params, err := mime.ParseMediaType(contentType)
	if model == "" || err != nil || !wirecase.IsMediaType(contentType, "multipart/form-data") || params["boundary"] == "" {
		return data
	}
	var out bytes.Buffer
	writer := multipart.NewWriter(&out)
	if writer.SetBoundary(params["boundary"]) != nil {
		return data
	}
	reader := multipart.NewReader(bytes.NewReader(data), params["boundary"])
	changed := false
	for {
		part, err := reader.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			return data
		}
		dst, err := writer.CreatePart(part.Header)
		if err != nil {
			return data
		}
		if part.FormName() != "model" || part.FileName() != "" {
			if _, err := io.Copy(dst, part); err != nil {
				return data
			}
			continue
		}
		current, err := io.ReadAll(part)
		if err != nil {
			return data
		}
		if string(current) != model {
			changed = true
		}
		if _, err := io.WriteString(dst, model); err != nil {
			return data
		}
	}
	if !changed || writer.Close() != nil {
		return data
	}
	return out.Bytes()
}

func RESTNotHere(e *llm.Error, p string) *llm.Error {
	modelRefusal := e.Code == llm.CodeNotFound && e.Retryable
	if e.Status == http.StatusNotFound && !modelRefusal || e.Status == http.StatusMethodNotAllowed && !namesResource(p) {
		e.Code, e.Scope, e.Retryable = llm.CodeUnsupported, llm.ScopeCredential, true
	}
	return e
}

var resourceActions = map[string][]string{
	"messages":  {"batches"},
	"responses": {"compact", "input_tokens"},
	"videos":    {"generations", "edits", "extensions", "characters"},
}

func namesResource(p string) bool {
	segments := strings.Split(p, "/")
	if len(segments) < 2 || segments[1] == "" {
		return false
	}
	for _, action := range resourceActions[segments[0]] {
		if segments[1] == action {
			return false
		}
	}
	return true
}

func StoredNotHere(err error, fileIDs []string, previousResponse string) error {
	e, ok := err.(*llm.Error)
	if !ok || e.Status != http.StatusBadRequest && e.Status != http.StatusNotFound || e.Code == llm.CodeNotFound && e.Retryable {
		return err
	}
	if previousResponse != "" && namesPreviousResponse(e, previousResponse) || slices.ContainsFunc(fileIDs, func(id string) bool { return errorNames(e, id) }) {
		e.Code, e.Scope, e.Retryable = llm.CodeUnsupported, llm.ScopeCredential, true
	}
	return err
}

func errorNames(e *llm.Error, id string) bool {
	return namesID(errorText(e), id)
}

func namesPreviousResponse(e *llm.Error, id string) bool {
	var body struct {
		Error struct {
			Param *string `json:"param"`
		} `json:"error"`
	}
	_ = json.Unmarshal(e.Raw, &body)
	if e.ProviderCode == openairesponses.CodePreviousResponseNotFound {
		return true
	}
	if param := body.Error.Param; param != nil && *param != "" {
		return *param == "previous_response_id"
	}
	return bytes.Contains(errorText(e), []byte("previous_response_id")) || errorNames(e, id)
}

func PreviousResponseID(body []byte) string {
	if !bytes.Contains(body, []byte(`"previous_response_id"`)) {
		return ""
	}
	var req struct {
		PreviousResponseID string `json:"previous_response_id"`
	}
	_ = json.Unmarshal(body, &req)
	return strings.TrimSpace(req.PreviousResponseID)
}

func errorText(e *llm.Error) []byte {
	if m := sdk.ReadStatusBody(e.Raw).Message; m != "" {
		return []byte(m)
	}
	return e.Raw
}

const minNamedIDBytes = 6

func namesID(text []byte, id string) bool {
	if len(id) < minNamedIDBytes {
		return false
	}
	for from := 0; ; {
		i := bytes.Index(text[from:], []byte(id))
		if i < 0 {
			return false
		}
		start, end := from+i, from+i+len(id)
		if (start == 0 || !idByte(text[start-1])) && (end == len(text) || !idByte(text[end])) {
			return true
		}
		from = start + 1
	}
}

func idByte(b byte) bool {
	return b == '-' || b == '_' || '0' <= b && b <= '9' || 'a' <= b && b <= 'z' || 'A' <= b && b <= 'Z'
}

func endpointReply(resp *http.Response, contentType string) llm.EndpointReply {
	reply := llm.EndpointReply{ContentType: contentType}
	if llm.EndpointReplyStatusOK(resp.StatusCode) {
		reply.Status = resp.StatusCode
	}
	if cd := resp.Header.Get("Content-Disposition"); cd != "" {
		reply.Headers = map[string]string{"content-disposition": cd}
	}
	return reply
}
