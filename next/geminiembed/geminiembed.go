// Package geminiembed holds the checks on Gemini's embedContent wire shapes and the reply writer
// that the gemini and openai-compatible extensions both use.
package geminiembed

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"

	"github.com/stdotwork/pluxy/next/llm"
)

// CheckBatchItems refuses a batchEmbedContents "requests" value that is not an array of objects.
func CheckBatchItems(reqsRaw json.RawMessage) error {
	var items []json.RawMessage
	if err := json.Unmarshal(reqsRaw, &items); err != nil {
		return badRequest("requests must be an array of request objects")
	}
	for i, it := range items {
		if t := bytes.TrimSpace(it); len(t) == 0 || (t[0] != '{' && string(t) != "null") {
			return badRequest(fmt.Sprintf("requests[%d] must be a JSON object", i))
		}
	}
	return nil
}

// BatchLen is the number of entries in a batchEmbedContents body's "requests" array.
func BatchLen(rawMap map[string]json.RawMessage) int {
	var items []json.RawMessage
	_ = json.Unmarshal(rawMap["requests"], &items)
	return len(items)
}

// SameOptInt reports whether a and b are both unset or both set to the same value.
func SameOptInt(a, b *int) bool {
	if a == nil && b == nil {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return *a == *b
}

// CheckReply refuses a 200 embedContent or batchEmbedContents reply that is not JSON, carries an
// error, or lacks embedding values; for a batch it also requires want embeddings. notJSON is the
// whole message for a reply that is not JSON; vendor names the upstream in the others.
func CheckReply(raw []byte, vendor, notJSON string, isBatch bool, want int) error {
	var resp struct {
		Error     json.RawMessage `json:"error"`
		Embedding *struct {
			Values json.RawMessage `json:"values"`
		} `json:"embedding"`
		Embeddings []struct {
			Values json.RawMessage `json:"values"`
		} `json:"embeddings"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		return upstream(notJSON)
	}
	if e := bytes.TrimSpace(resp.Error); len(e) > 0 && string(e) != "null" {
		return upstream(vendor + " answered 200 with an error")
	}
	hasValues := func(v json.RawMessage) bool {
		v = bytes.TrimSpace(v)
		return len(v) > 0 && v[0] == '['
	}
	if !isBatch {
		if resp.Embedding == nil || !hasValues(resp.Embedding.Values) {
			return upstream(vendor + " returned no embedding values")
		}
		return nil
	}
	if len(resp.Embeddings) != want {
		return upstream(fmt.Sprintf("%s returned %d embeddings for %d inputs", vendor, len(resp.Embeddings), want))
	}
	for _, e := range resp.Embeddings {
		if !hasValues(e.Values) {
			return upstream(vendor + " returned an embedding without values")
		}
	}
	return nil
}

// WriteReply writes an embedContent reply (one vector) or a batchEmbedContents reply to w, with
// the prompt's token count when hasUsage.
func WriteReply(w io.Writer, isBatch bool, vectors [][]float64, promptTokens int64, hasUsage bool) error {
	type contentEmbedding struct {
		Values []float64 `json:"values"`
	}
	if !isBatch {
		if _, err := io.WriteString(w, `{"embedding":`); err != nil {
			return err
		}
		entry, err := json.Marshal(contentEmbedding{Values: vectors[0]})
		if err != nil {
			return err
		}
		if _, err := w.Write(entry); err != nil {
			return err
		}
	} else {
		if _, err := io.WriteString(w, `{"embeddings":[`); err != nil {
			return err
		}
		for i, vec := range vectors {
			if i > 0 {
				if _, err := io.WriteString(w, ","); err != nil {
					return err
				}
			}
			entry, err := json.Marshal(contentEmbedding{Values: vec})
			if err != nil {
				return err
			}
			if _, err := w.Write(entry); err != nil {
				return err
			}
		}
		if _, err := io.WriteString(w, `]`); err != nil {
			return err
		}
	}
	if hasUsage {
		var buf bytes.Buffer
		fmt.Fprintf(&buf, `,"usageMetadata":{"promptTokenCount":%d}`, promptTokens)
		if _, err := w.Write(buf.Bytes()); err != nil {
			return err
		}
	}
	_, err := io.WriteString(w, "}")
	return err
}

func badRequest(message string) *llm.Error {
	return &llm.Error{Code: llm.CodeInvalidRequest, Status: http.StatusBadRequest, Scope: llm.ScopeRequest, Message: message}
}

func upstream(message string) *llm.Error {
	return &llm.Error{Code: llm.CodeUpstream, Status: http.StatusBadGateway, Scope: llm.ScopeRequest, Message: message}
}
