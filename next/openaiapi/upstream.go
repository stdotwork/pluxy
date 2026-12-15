package openaiapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/sdk"
	"github.com/stdotwork/pluxy/next/wirecase"
)

type Upstream struct {
	BaseURL    string
	Client     *http.Client
	SetKey     func(req *http.Request, native *llm.Native)
	ReplyError func(resp *http.Response, model string) *llm.Error
}

func RequestFailed(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return &llm.Error{Code: llm.CodeUnavailable, Message: "upstream unreachable: " + err.Error(), Scope: llm.ScopeEndpoint, Retryable: sdk.Retryable(err)}
}

func (u Upstream) postJSON(ctx context.Context, call sdk.Call, path string, body []byte) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(u.BaseURL, "/")+path, bytes.NewReader(body))
	if err != nil {
		return nil, &llm.Error{Code: llm.CodeInvalidRequest, Message: "bad base_url: " + err.Error(), Scope: llm.ScopeCredential}
	}
	req.Header.Set("Content-Type", "application/json")
	u.SetKey(req, call.Request.Native)
	if call.Request.Stream {
		req.Header.Set("Accept", "text/event-stream")
	}
	resp, err := u.Client.Do(req)
	if err != nil {
		return nil, RequestFailed(ctx, err)
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		defer resp.Body.Close()
		return nil, u.ReplyError(resp, call.Request.Model)
	}
	return resp, nil
}

func (u Upstream) Embeddings(ctx context.Context, call sdk.Call, out BodyOut) error {
	reqBody, err := EmbeddingsBody(call.Request.Native.Body, call.Request.Model)
	if err != nil {
		return err
	}
	resp, err := u.postJSON(ctx, call, "/embeddings", reqBody)
	if err != nil {
		return EmbeddingNotFound(err, call.Request.Model, "/embeddings")
	}
	defer resp.Body.Close()

	contentType := resp.Header.Get("Content-Type")
	if contentType == "" {
		contentType = "application/json"
	}
	if err := out.StartBody(llm.FormatOpenAIEmbeddings, contentType); err != nil {
		return err
	}
	body := out.BodyWriter()
	usage, err := RelayWithUsage(body, resp.Body, wirecase.IsEventStream(contentType))
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return &llm.Error{Code: llm.CodeUpstream, Message: "reading upstream response: " + err.Error(), Scope: llm.ScopeEndpoint}
	}
	if err := body.Close(); err != nil {
		return err
	}
	return out.Finish(llm.Finish{Reason: llm.FinishStop}, usage)
}

func EmbeddingsBody(raw json.RawMessage, model string) ([]byte, error) {
	var body map[string]json.RawMessage
	if err := json.Unmarshal(raw, &body); err != nil || body == nil {
		return nil, &llm.Error{Code: llm.CodeInvalidRequest, Message: "the Embeddings API request body is not a JSON object", Scope: llm.ScopeRequest}
	}
	out, _, err := WithModel(raw, body, model)
	return out, err
}

func EmbeddingNotFound(err error, model, path string) error {
	var e *llm.Error
	if errors.As(err, &e) && e.Code == llm.CodeNotFound && e.Retryable {
		return &llm.Error{Code: llm.CodeUnsupported, Status: http.StatusBadRequest, Scope: llm.ScopeCredential, Retryable: true,
			Message: fmt.Sprintf("this account cannot embed with model %q (POST %s): %s", model, path, e.Message)}
	}
	return NoEndpoint(err, "embeddings", path)
}

func NoEndpoint(err error, name, path string) error {
	var e *llm.Error
	if !errors.As(err, &e) || e.Code != llm.CodeNotFound || e.Retryable {
		return err
	}
	e.Scope = llm.ScopeRequest
	e.Message = fmt.Sprintf("this account's upstream has no %s endpoint (POST %s answered 404)", name, path)
	return e
}

func WithModel(original []byte, body map[string]json.RawMessage, model string) ([]byte, bool, error) {
	if model == "" {
		return original, false, nil
	}
	var current string
	_ = json.Unmarshal(body["model"], &current)
	if current == model {
		return original, false, nil
	}
	raw, err := json.Marshal(model)
	if err != nil {
		return nil, false, err
	}
	body["model"] = raw
	out, err := json.Marshal(body)
	if err != nil {
		return nil, false, err
	}
	return out, true, nil
}

func CheckPartMediaType(mediaType string) error {
	if strings.ContainsAny(mediaType, "\r\n") {
		return &llm.Error{Code: llm.CodeInvalidRequest, Status: http.StatusBadRequest, Scope: llm.ScopeRequest, Message: "a file's media type has a line break"}
	}
	return nil
}
