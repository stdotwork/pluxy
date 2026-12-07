package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"

	"github.com/stdotwork/pluxy/next/bounded"
	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
	"github.com/stdotwork/pluxy/next/sdk"
)

var videoCreatePaths = map[string]string{
	llm.FormatXAIVideosGenerations: "/videos/generations",
	llm.FormatXAIVideosEdits:       "/videos/edits",
	llm.FormatXAIVideosExtensions:  "/videos/extensions",
}

func isVideoFormat(format string) bool {
	_, create := videoCreatePaths[format]
	return create || format == llm.FormatXAIVideosRetrieve
}

func videos(ctx context.Context, call sdk.Call, out *sdk.Stream) error {
	req := call.Request
	s, err := readSettings(call.Account.Settings)
	if err != nil {
		return err
	}
	tg, err := accountTarget(s, call.Account.Credential)
	if err != nil {
		return err
	}
	retrieve := req.Native.Format == llm.FormatXAIVideosRetrieve
	var hreq *http.Request
	if retrieve {
		var in struct {
			RequestID string `json:"request_id"`
		}
		if json.Unmarshal(req.Native.Body, &in) != nil || strings.TrimSpace(in.RequestID) == "" {
			return &llm.Error{Code: llm.CodeInvalidRequest, Scope: llm.ScopeRequest, Message: "the video retrieve call names no request_id"}
		}
		hreq, err = http.NewRequestWithContext(ctx, http.MethodGet, tg.base+"/videos/"+url.PathEscape(strings.TrimSpace(in.RequestID)), nil)
	} else {
		body, berr := videoBody(req.Native.Body, req.Model)
		if berr != nil {
			return berr
		}
		hreq, err = http.NewRequestWithContext(ctx, http.MethodPost, tg.base+videoCreatePaths[req.Native.Format], bytes.NewReader(body))
		if err == nil {
			hreq.Header.Set("Content-Type", "application/json")
			if key := strings.TrimSpace(req.Native.Headers["x-idempotency-key"]); key != "" {
				hreq.Header.Set("x-idempotency-key", key)
			}
		}
	}
	if err != nil {
		return &llm.Error{Code: llm.CodeInvalidRequest, Scope: llm.ScopeCredential, Message: "bad base_url: " + err.Error()}
	}
	hreq.Header.Set("Authorization", "Bearer "+tg.token)
	hreq.Header.Set("Accept", "application/json")
	if tg.cli {
		setCLIIdentity(hreq, floors.cachedClientVersion(tg.base, s))
	} else {
		hreq.Header.Set("User-Agent", "pluxy-xai/"+version)
	}
	sent := func() bool { return false }
	if !retrieve {
		hreq, sent = sdk.TrackSend(hreq)
	}
	resp, err := client.Do(hreq)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if !retrieve && sent() {
			return &llm.Error{Code: llm.CodeUnavailable, Scope: llm.ScopeEndpoint,
				Message: "xAI did not reply to the video request, and the video may have been created: " + err.Error()}
		}
		return &llm.Error{Code: llm.CodeUnavailable, Scope: llm.ScopeEndpoint, Retryable: !retrieve || sdk.Retryable(err), Message: "upstream unreachable: " + err.Error()}
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		e := upstreamError(resp, req.Model)
		continues := req.Native.Format == llm.FormatXAIVideosEdits || req.Native.Format == llm.FormatXAIVideosExtensions
		switch {
		case retrieve && resp.StatusCode == http.StatusNotFound,
			continues && resp.StatusCode == http.StatusNotFound && !(e.Code == llm.CodeNotFound && e.Retryable):
			e.Code, e.Scope, e.Retryable = llm.CodeUnsupported, llm.ScopeCredential, true
		case e.Code == llm.CodeNotFound && !e.Retryable:
			e.Scope = llm.ScopeRequest
		}
		return e
	}
	reply, err := bounded.ReadAll(resp.Body, protocol.MaxFrame)
	if err != nil && !errors.Is(err, bounded.ErrTooLarge) {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return &llm.Error{Code: llm.CodeUpstream, Scope: llm.ScopeEndpoint, Message: "reading the video reply: " + err.Error()}
	}
	if err != nil || !json.Valid(reply) || !bytes.HasPrefix(bytes.TrimSpace(reply), []byte("{")) {
		return &llm.Error{Code: llm.CodeUpstream, Scope: llm.ScopeEndpoint, Message: "the upstream video reply is not a JSON object within the size limit"}
	}
	if err := out.StartBody(req.Native.Format, "application/json"); err != nil {
		return err
	}
	if err := out.Body(string(reply)); err != nil {
		return err
	}
	return out.Finish(llm.Finish{Reason: llm.FinishStop}, nil)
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
