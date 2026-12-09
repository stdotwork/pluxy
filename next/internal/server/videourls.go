package server

import (
	"bytes"
	"encoding/json"
	"net/url"
	"slices"
	"strings"

	"github.com/stdotwork/pluxy/next/llm"
)

func rewritesVideoURLs(format string) bool {
	switch format {
	case llm.FormatOpenAIREST, llm.FormatXAIVideosRetrieve, llm.FormatXAIVideosEdits, llm.FormatXAIVideosExtensions:
		return true
	}
	return false
}

type member struct {
	start int
	raw   json.RawMessage
}

type urlSpan struct {
	start, end int
	value      string
}

func videoURLsAtCore(body []byte, base string) []byte {
	if !json.Valid(body) {
		return body
	}
	spans, ok := videoObjectURLs(nil, body, 0, base, true)
	if !ok || len(spans) == 0 {
		return body
	}
	slices.SortFunc(spans, func(a, b urlSpan) int { return a.start - b.start })
	out := make([]byte, 0, len(body))
	at := 0
	for _, sp := range spans {
		quoted, err := json.Marshal(sp.value)
		if err != nil {
			return body
		}
		out = append(append(out, body[at:sp.start]...), quoted...)
		at = sp.end
	}
	return append(out, body[at:]...)
}

func videoObjectURLs(spans []urlSpan, object []byte, offset int, base string, top bool) ([]urlSpan, bool) {
	dec := json.NewDecoder(bytes.NewReader(object))
	if t, err := dec.Token(); err != nil || t != json.Delim('{') {
		return spans, false
	}
	var id string
	var polling []member
	var unsigned, data *member
	for dec.More() {
		t, err := dec.Token()
		if err != nil {
			return spans, false
		}
		key, _ := t.(string)
		var v json.RawMessage
		if err := dec.Decode(&v); err != nil {
			return spans, false
		}
		end := int(dec.InputOffset())
		m := member{end - len(v), v}
		if m.start < 0 || !bytes.Equal(object[m.start:end], v) {
			return spans, false
		}
		switch key {
		case "id":
			_ = json.Unmarshal(v, &id)
		case "polling_url":
			polling = append(polling, m)
		case "unsigned_urls":
			unsigned = &m
		case "data":
			if top {
				data = &m
			}
		}
	}
	if id != "" && checkResourceID(id) == nil {
		for _, m := range polling {
			spans = appendVideoURL(spans, offset+m.start, m.raw, id, base)
		}
		if unsigned != nil {
			for _, e := range arrayElements(unsigned.raw) {
				spans = appendVideoURL(spans, offset+unsigned.start+e.start, e.raw, id, base)
			}
		}
	}
	if data != nil {
		for _, e := range arrayElements(data.raw) {
			if len(e.raw) > 0 && e.raw[0] == '{' {
				var ok bool
				if spans, ok = videoObjectURLs(spans, e.raw, offset+data.start+e.start, base, false); !ok {
					return spans, false
				}
			}
		}
	}
	return spans, true
}

func arrayElements(array json.RawMessage) []member {
	dec := json.NewDecoder(bytes.NewReader(array))
	if t, err := dec.Token(); err != nil || t != json.Delim('[') {
		return nil
	}
	var out []member
	for dec.More() {
		var e json.RawMessage
		if dec.Decode(&e) != nil {
			return out
		}
		end := int(dec.InputOffset())
		start := end - len(e)
		if start < 0 || !bytes.Equal(array[start:end], e) {
			return out
		}
		out = append(out, member{start, e})
	}
	return out
}

func appendVideoURL(spans []urlSpan, start int, raw json.RawMessage, id, base string) []urlSpan {
	var u string
	if json.Unmarshal(raw, &u) != nil {
		return spans
	}
	if at, ok := atCore(u, id, base); ok {
		spans = append(spans, urlSpan{start, start + len(raw), at})
	}
	return spans
}

func atCore(raw, id, base string) (string, bool) {
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Host == "" || parsed.Opaque != "" || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		return "", false
	}
	_, afterScheme, _ := strings.Cut(raw, "://")
	slash := strings.IndexByte(afterScheme, '/')
	if slash < 0 {
		return "", false
	}
	rest := afterScheme[slash:]
	path, tail := rest, ""
	if end := strings.IndexAny(rest, "?#"); end >= 0 {
		path, tail = rest[:end], rest[end:]
	}
	segments := strings.Split(path, "/")
	for i := 0; i+2 < len(segments); i++ {
		if segments[i+1] != "videos" {
			continue
		}
		if name, err := url.PathUnescape(segments[i+2]); err != nil || name != id {
			continue
		}
		return base + "/videos/" + url.PathEscape(id) + strings.Join(append([]string{""}, segments[i+3:]...), "/") + tail, true
	}
	return "", false
}
