package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/url"
	"slices"
	"time"

	"github.com/stdotwork/pluxy/internal/jsonscan"
	"github.com/stdotwork/pluxy/sdk/format/anthropicmessages"
	"github.com/stdotwork/pluxy/sdk/llm"
)

var anthropicRESTHeaders = slices.Concat(anthropicmessages.Headers, anthropicmessages.ClientHeaders, []string{"anthropic-workspace-id"})

var anthropicRESTRoutes = []restRoute{
	{format: llm.FormatAnthropicREST, method: http.MethodPost, path: "files", binds: madeAnthropicFile},
	{format: llm.FormatAnthropicREST, method: http.MethodGet, path: "files", binds: listedAnthropicFiles},
	{format: llm.FormatAnthropicREST, method: http.MethodGet, path: "files/{id}", lookup: kindFile},
	{format: llm.FormatAnthropicREST, method: http.MethodDelete, path: "files/{id}", lookup: kindFile},
	{format: llm.FormatAnthropicREST, method: http.MethodGet, path: "files/{id}/content", lookup: kindFile},
	{format: llm.FormatAnthropicREST, method: http.MethodPost, path: "messages/batches", modelOf: batchModel, pinBy: batchedFiles, binds: madeMessageBatch, replyURLs: batchURLsAtCore},
	{format: llm.FormatAnthropicREST, method: http.MethodGet, path: "messages/batches", binds: listedBatches, replyURLs: batchURLsAtCore},
	{format: llm.FormatAnthropicREST, method: http.MethodGet, path: "messages/batches/{id}", lookup: kindBatch, replyURLs: batchURLsAtCore},
	{format: llm.FormatAnthropicREST, method: http.MethodDelete, path: "messages/batches/{id}", lookup: kindBatch},
	{format: llm.FormatAnthropicREST, method: http.MethodPost, path: "messages/batches/{id}/cancel", lookup: kindBatch, replyURLs: batchURLsAtCore},
	{format: llm.FormatAnthropicREST, method: http.MethodGet, path: "messages/batches/{id}/results", lookup: kindBatch},
}

func storesResources(format string) bool {
	return format == llm.FormatOpenAIREST || format == llm.FormatAnthropicREST
}

func batchModel(fields jsonObject) string {
	model := ""
	for i, r := range fields.list("requests") {
		m := r.object("params").text("model")
		if i > 0 && m != model {
			return ""
		}
		model = m
	}
	return model
}

func batchedFiles(body []byte) []binding {
	if !bytes.Contains(body, []byte(`"file_id"`)) {
		return nil
	}
	var refs []binding
	for _, r := range readObject(body).list("requests") {
		for _, id := range messagesFileIDs(r["params"]) {
			refs = append(refs, binding{kind: kindFile, id: id})
		}
	}
	return refs
}

type messagesBlock struct {
	FileID string `json:"file_id"`
	Source struct {
		FileID string `json:"file_id"`
	} `json:"source"`
	Content json.RawMessage `json:"content"`
}

func messagesFileIDs(body []byte) []string {
	var req struct {
		Messages []struct {
			Content json.RawMessage `json:"content"`
		} `json:"messages"`
	}
	_ = json.Unmarshal(body, &req)
	var ids []string
	for _, m := range req.Messages {
		ids = append(ids, blockFileIDs(m.Content, true)...)
	}
	return ids
}

func blockFileIDs(content json.RawMessage, inside bool) []string {
	if !bytes.Contains(content, []byte(`"file_id"`)) {
		return nil
	}
	var raw []json.RawMessage
	_ = json.Unmarshal(content, &raw)
	var ids []string
	for _, one := range raw {
		var b messagesBlock
		_ = json.Unmarshal(one, &b)
		for _, id := range []string{b.FileID, b.Source.FileID} {
			if id != "" {
				ids = append(ids, id)
			}
		}
		if inside {
			ids = append(ids, blockFileIDs(b.Content, false)...)
		}
	}
	return ids
}

func anthropicFile(o jsonObject) binding {
	expires, _ := time.Parse(time.RFC3339, o.text("expires_at"))
	return binding{kind: kindFile, id: o.text("id"), expires: expires}
}

func madeAnthropicFile(reply []byte) []binding {
	return []binding{anthropicFile(readObject(reply))}
}

func listedAnthropicFiles(reply []byte) []binding {
	var out []binding
	for _, o := range readObject(reply).list("data") {
		out = append(out, anthropicFile(o))
	}
	return out
}

func madeMessageBatch(reply []byte) []binding {
	return []binding{{kind: kindBatch, id: readObject(reply).text("id")}}
}

func batchURLsAtCore(body []byte, base string) []byte {
	return withURLs(body, batchURLs(nil, body, 0, base, true))
}

func batchURLs(spans []urlSpan, object []byte, offset int, base string, top bool) []urlSpan {
	members, ok := jsonscan.Object(object)
	if !ok {
		return spans
	}
	id := readObject(object).text("id")
	for _, m := range members {
		switch key, _ := jsonscan.Unquote(m.Key); {
		case key == "results_url" && jsonscan.IsString(m.Value) && checkResourceID(id) == nil:
			spans = append(spans, urlSpan{start: offset + m.Start, end: offset + m.Start + len(m.Value),
				value: base + "/messages/batches/" + url.PathEscape(id) + "/results"})
		case key == "data" && top:
			elems, _ := jsonscan.ArraySpans(m.Value)
			for _, e := range elems {
				spans = batchURLs(spans, m.Value[e.Start:e.End], offset+m.Start+e.Start, base, false)
			}
		}
	}
	return spans
}
