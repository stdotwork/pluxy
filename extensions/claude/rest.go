package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strings"

	"github.com/stdotwork/pluxy/internal/openaiapi"
	"github.com/stdotwork/pluxy/sdk"
	"github.com/stdotwork/pluxy/sdk/format/anthropicmessages"
	"github.com/stdotwork/pluxy/sdk/llm"
)

const needsKeyMessage = "Anthropic serves files and message batches to API keys, and this account is a Claude subscription. " +
	"Add an Anthropic API key account to pluxy to use them."

var restHeaders = slices.Concat(anthropicmessages.Headers, anthropicmessages.ClientHeaders, []string{"anthropic-workspace-id"})

func rest(ctx context.Context, call sdk.Call, out openaiapi.Sender, bw io.WriteCloser) error {
	if hasPlan(call.Account.Credential) {
		return &llm.Error{Code: llm.CodeUnsupported, Scope: llm.ScopeCredential, Retryable: true, Message: needsKeyMessage}
	}
	s, err := accountSettings(call.Account)
	if err != nil {
		return err
	}
	in, err := openaiapi.ParseREST(call)
	if err != nil {
		return err
	}
	in.Body = batchFor(in.Body, call.Request.Model)
	req, err := openaiapi.RESTRequest(ctx, s.BaseURL+"/v1", in, "")
	if err != nil {
		return err
	}
	req.Header.Set("Anthropic-Version", anthropicVersion)
	for _, h := range restHeaders {
		if v := call.Request.Native.Headers[h]; v != "" {
			req.Header.Set(h, v)
		}
	}
	if req, err = authorize(req, call.Account.Credential); err != nil {
		return err
	}
	resp, err := client.Do(req)
	if err != nil {
		return openaiapi.RequestFailed(ctx, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return openaiapi.RESTNotHere(replyError(resp, call.Request.Model, s.ModelLevelCooling), in.Path)
	}
	return openaiapi.RelayREST(ctx, resp, call.Request.Native.Format, out, bw)
}

func batchFor(body json.RawMessage, model string) json.RawMessage {
	var batch map[string]json.RawMessage
	var requests []map[string]json.RawMessage
	if model == "" || json.Unmarshal(body, &batch) != nil || json.Unmarshal(batch["requests"], &requests) != nil {
		return body
	}
	name, _ := json.Marshal(model)
	changed := false
	for _, r := range requests {
		var params map[string]json.RawMessage
		if json.Unmarshal(r["params"], &params) != nil || params == nil || bytes.Equal(params["model"], name) {
			continue
		}
		params["model"] = name
		r["params"], _ = json.Marshal(params)
		changed = true
	}
	if !changed {
		return body
	}
	batch["requests"], _ = json.Marshal(requests)
	out, err := json.Marshal(batch)
	if err != nil {
		return body
	}
	return out
}

func fileNotHere(err error, body []byte) error {
	e, ok := err.(*llm.Error)
	if !ok || e.Status != http.StatusNotFound && e.Status != http.StatusBadRequest {
		return err
	}
	return openaiapi.StoredNotHere(err, namedFiles(e.Message, body), "")
}

func namedFiles(message string, body []byte) []string {
	var ids []string
	for _, word := range strings.FieldsFunc(message, func(r rune) bool {
		return r != '_' && (r < '0' || r > '9') && (r < 'a' || r > 'z') && (r < 'A' || r > 'Z')
	}) {
		if strings.HasPrefix(word, "file_") && bytes.Contains(body, []byte(`"`+word+`"`)) {
			ids = append(ids, word)
		}
	}
	return ids
}
