package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"

	"github.com/stdotwork/pluxy/sdk"
	"github.com/stdotwork/pluxy/sdk/format/geminigenerate"
	"github.com/stdotwork/pluxy/sdk/llm"
	"github.com/stdotwork/pluxy/sdk/protocol"
	"github.com/stdotwork/pluxy/sdk/wirecase"
)

var restMethods = map[string]bool{http.MethodGet: true, http.MethodPost: true, http.MethodPatch: true, http.MethodDelete: true}

var uploadHeaders = []string{"x-goog-upload-protocol", "x-goog-upload-command", "x-goog-upload-offset",
	"x-goog-upload-header-content-length", "x-goog-upload-header-content-type", "content-type"}

func geminiREST(ctx context.Context, call sdk.Call, out *sdk.Stream) error {
	var rc llm.GeminiREST
	if err := json.Unmarshal(call.Request.Native.Body, &rc); err != nil {
		return restInvalid("the gemini.rest call is not a JSON object")
	}
	if e := checkREST(rc); e != nil {
		return e
	}
	s, err := readSettings(call.Account.Settings)
	if err != nil {
		return err
	}
	if s.Vertex != nil {
		return &llm.Error{Code: llm.CodeUnsupported, Scope: llm.ScopeCredential, Retryable: true,
			Message: "a Vertex AI account does not serve the Gemini API's files, cached contents, batches or Interactions by id"}
	}
	if strings.HasPrefix(rc.Path, "interactions/") && !s.servesInteractions() {
		return &llm.Error{Code: llm.CodeUnsupported, Scope: llm.ScopeCredential, Retryable: true,
			Message: "this account does not serve the Interactions API (its interactions setting is off)"}
	}
	cred := call.Account.Credential
	if cred == nil || cred.Kind != protocol.CredentialAPIKey || cred.APIKey == "" {
		return &llm.Error{Code: llm.CodeAuth, Message: "the account has no API key", Scope: llm.ScopeCredential}
	}
	model := call.Request.Model
	path, body := rc.Path, []byte(rc.Body)
	if model != "" {
		path, body = withModel(path, body, model)
	}
	u, e := restURL(s.BaseURL, rc, path)
	if e != nil {
		return e
	}
	var reader io.Reader
	jsonBody := false
	switch {
	case rc.Upload != nil && rc.Upload.Data != "":
		data, err := base64.StdEncoding.DecodeString(rc.Upload.Data)
		if err != nil {
			return restInvalid("the upload's data is not base64")
		}
		reader = bytes.NewReader(data)
	case len(body) > 0 && string(body) != "null":
		reader, jsonBody = bytes.NewReader(body), true
	}
	req, err := http.NewRequestWithContext(sendContext(ctx, u), rc.Method, u, reader)
	if err != nil {
		return &llm.Error{Code: llm.CodeInvalidRequest, Message: "bad base_url: " + err.Error(), Scope: llm.ScopeCredential}
	}
	req.Header.Set("X-Goog-Api-Key", cred.APIKey)
	if jsonBody {
		req.Header.Set("Content-Type", "application/json")
	}
	headers := call.Request.Native.Headers
	if rc.Upload != nil {
		for _, h := range uploadHeaders {
			if v := headers[h]; v != "" {
				req.Header.Set(h, v)
			}
		}
	}
	if strings.HasPrefix(rc.Path, "interactions/") {
		req.Header.Set("Api-Revision", defaultAPIRevision)
		if v := strings.TrimSpace(headers["api-revision"]); v != "" {
			req.Header.Set("Api-Revision", v)
		}
	}
	stream := rc.Query["stream"] == "true" || rc.Query["alt"] == "sse"
	if stream {
		req.Header.Set("Accept", "text/event-stream")
	}
	resp, err := client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return &llm.Error{Code: llm.CodeUnavailable, Message: "upstream unreachable: " + err.Error(), Scope: llm.ScopeEndpoint, Retryable: sdk.Retryable(err)}
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return restError(ctx, resp, model, namedResource(rc))
	}
	send := &reporting{out: out}
	if rc.Upload == nil && wirecase.IsEventStream(resp.Header.Get("Content-Type")) {
		return relayEvents(ctx, resp.Body, send, llm.FormatGeminiREST, false)
	}
	if ct := resp.Header.Get("Content-Type"); rc.Upload == nil && ct != "" && llm.EndpointBodyIsBase64(llm.FormatGeminiREST, ct) {
		return relayBytes(ctx, resp, ct, out)
	}
	reply, err := sdk.ReadReply(ctx, resp)
	if err != nil {
		return err
	}
	if rc.Upload != nil {
		up := llm.GeminiUploadReply{Status: resp.Header.Get("X-Goog-Upload-Status"), URL: resp.Header.Get("X-Goog-Upload-URL"),
			SizeReceived: resp.Header.Get("X-Goog-Upload-Size-Received"), ChunkGranularity: resp.Header.Get("X-Goog-Upload-Chunk-Granularity"),
			Body: json.RawMessage("null")}
		if len(bytes.TrimSpace(reply)) > 0 {
			if !json.Valid(reply) {
				return &llm.Error{Code: llm.CodeUpstream, Message: "the upstream's upload reply is not JSON", Scope: llm.ScopeEndpoint}
			}
			up.Body = reply
		}
		if reply, err = json.Marshal(up); err != nil {
			return err
		}
	}
	if len(bytes.TrimSpace(reply)) == 0 {
		reply = []byte("{}")
	}
	if err := send.StartBody(llm.FormatGeminiREST, "application/json"); err != nil {
		return err
	}
	if err := send.Body(string(reply)); err != nil {
		return err
	}
	return send.Finish(llm.Finish{Reason: llm.FinishStop}, nil)
}

func relayBytes(ctx context.Context, resp *http.Response, contentType string, out *sdk.Stream) error {
	reply := llm.EndpointReply{ContentType: contentType}
	if cd := resp.Header.Get("Content-Disposition"); cd != "" {
		reply.Headers = map[string]string{"content-disposition": cd}
	}
	if err := out.StartReply(llm.FormatGeminiREST, reply); err != nil {
		return err
	}
	bw := out.BodyWriter()
	enc := base64.NewEncoder(base64.StdEncoding, bw)
	if _, err := io.Copy(enc, resp.Body); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return &llm.Error{Code: llm.CodeUpstream, Message: "reading the upstream's reply: " + err.Error(), Scope: llm.ScopeEndpoint}
	}
	if err := enc.Close(); err != nil {
		return err
	}
	if err := bw.Close(); err != nil {
		return err
	}
	return out.Finish(llm.Finish{Reason: llm.FinishStop}, nil)
}

func restInvalid(msg string) *llm.Error {
	return &llm.Error{Code: llm.CodeInvalidRequest, Status: http.StatusBadRequest, Scope: llm.ScopeRequest, Message: msg}
}

func checkREST(rc llm.GeminiREST) *llm.Error {
	if !restMethods[rc.Method] {
		return restInvalid(fmt.Sprintf("method %q is not served", rc.Method))
	}
	if rc.Version != "v1beta" && rc.Version != "v1" {
		return restInvalid(fmt.Sprintf("API version %q is not served", rc.Version))
	}
	if rc.Path == "" || strings.HasPrefix(rc.Path, "/") || strings.Contains(rc.Path, "?") || strings.Contains(rc.Path, "#") {
		return restInvalid(fmt.Sprintf("path %q is not a resource path", rc.Path))
	}
	for _, seg := range strings.Split(rc.Path, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return restInvalid(fmt.Sprintf("path %q is not a resource path", rc.Path))
		}
	}
	return nil
}

func namedResource(rc llm.GeminiREST) bool {
	if rc.Upload != nil {
		return rc.Upload.URL != ""
	}
	return strings.Contains(rc.Path, "/") && !strings.HasPrefix(rc.Path, "models/")
}

func restURL(baseURL string, rc llm.GeminiREST, path string) (string, *llm.Error) {
	base, err := url.Parse(baseURL)
	if err != nil {
		return "", &llm.Error{Code: llm.CodeInvalidRequest, Message: "bad base_url: " + err.Error(), Scope: llm.ScopeCredential}
	}
	if rc.Upload != nil && rc.Upload.URL != "" {
		u, err := url.Parse(rc.Upload.URL)
		if err != nil || !strings.EqualFold(u.Scheme, base.Scheme) || !strings.EqualFold(u.Host, base.Host) || u.User != nil {
			return "", restInvalid("the upload URL is not on the account's base_url")
		}
		rest, ok := strings.CutPrefix(u.Path, strings.TrimRight(base.Path, "/")+"/upload/")
		if !ok || slices.ContainsFunc(strings.Split(rest, "/"), func(seg string) bool { return seg == "" || seg == "." || seg == ".." }) {
			return "", restInvalid("the upload URL is not on the account's base_url")
		}
		return u.String(), nil
	}
	prefix := ""
	if rc.Upload != nil {
		prefix = "upload/"
	}
	u := *base
	u.Path = strings.TrimRight(base.Path, "/") + "/" + prefix + rc.Version + "/" + path
	u.RawPath = ""
	q := url.Values{}
	for k, v := range rc.Query {
		q.Set(k, v)
	}
	u.RawQuery = q.Encode()
	return u.String(), nil
}

func withModel(path string, body []byte, model string) (string, []byte) {
	if rest, ok := strings.CutPrefix(path, "models/"); ok {
		if i := strings.LastIndexByte(rest, ':'); i >= 0 {
			path = "models/" + model + rest[i:]
		}
	}
	var m map[string]json.RawMessage
	if len(body) == 0 || json.Unmarshal(body, &m) != nil || m == nil {
		return path, body
	}
	name, _ := json.Marshal("models/" + model)
	changed := false
	if _, ok := m["model"]; ok {
		m["model"], changed = name, true
	}
	var batch map[string]json.RawMessage
	if json.Unmarshal(m["batch"], &batch) == nil && batch != nil {
		if _, ok := batch["model"]; ok {
			batch["model"] = name
			m["batch"], _ = json.Marshal(batch)
			changed = true
		}
	}
	if !changed {
		return path, body
	}
	b, err := json.Marshal(m)
	if err != nil {
		return path, body
	}
	return path, b
}

func restError(ctx context.Context, resp *http.Response, model string, named bool) *llm.Error {
	e := replyError(ctx, resp, model, "")
	if named && mayBeMissing(e) {
		notOnAccount(e)
	}
	return e
}

func mayBeMissing(e *llm.Error) bool {
	return (e.Status == http.StatusNotFound || e.Status == http.StatusForbidden) && e.Code != llm.CodeAccountClosed
}

func notOnAccount(e *llm.Error) {
	e.Code, e.Scope, e.Retryable = llm.CodeUnsupported, llm.ScopeCredential, true
}

func resourceMiss(err error, body []byte) error {
	var e *llm.Error
	if !errors.As(err, &e) || !mayBeMissing(e) {
		return err
	}
	msg := strings.ToLower(e.Message)
	for _, name := range geminigenerate.UsedResources(body) {
		if namesResource(msg, name) {
			notOnAccount(e)
			break
		}
	}
	return err
}

func namesResource(msg, name string) bool {
	kind, id, _ := strings.Cut(name, "/")
	if kind == "cachedContents" {
		return strings.Contains(msg, "cachedcontent")
	}
	named := regexp.MustCompile(`(^|[^a-z])files?[ /]` + regexp.QuoteMeta(strings.ToLower(id)) + `($|[^a-z0-9_-])`)
	return named.MatchString(msg)
}

func previousInteractionMiss(err error, body []byte, model string) error {
	var e *llm.Error
	if !errors.As(err, &e) || !mayBeMissing(e) {
		return err
	}
	var req struct {
		Previous string `json:"previous_interaction_id"`
	}
	if json.Unmarshal(body, &req) != nil || strings.TrimSpace(req.Previous) == "" {
		return err
	}
	msg := strings.ToLower(e.Message)
	names := strings.Contains(msg, strings.ToLower(req.Previous))
	namesModel := model != "" && strings.Contains(msg, strings.ToLower(model))
	if names || e.Status == http.StatusNotFound && !namesModel {
		notOnAccount(e)
	}
	return err
}
