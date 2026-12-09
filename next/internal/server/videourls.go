package server

import (
	"bytes"
	"encoding/json"
	"net/url"
	"slices"
	"strings"

	"github.com/stdotwork/pluxy/next/internal/jsonscan"
)

type urlSpan struct {
	start, end int
	value      string
}

func videoURLsAtCore(body []byte, base string) []byte {
	if !bytes.Contains(body, []byte("polling_url")) && !bytes.Contains(body, []byte("unsigned_urls")) {
		return body
	}
	spans := videoObjectURLs(nil, body, 0, base, true)
	if len(spans) == 0 {
		return body
	}
	slices.SortFunc(spans, func(a, b urlSpan) int { return a.start - b.start })
	out := make([]byte, 0, len(body))
	at := 0
	for _, sp := range spans {
		quoted, ok := quotedURL(sp.value)
		if !ok {
			return body
		}
		out = append(append(out, body[at:sp.start]...), quoted...)
		at = sp.end
	}
	return append(out, body[at:]...)
}

func quotedURL(s string) ([]byte, bool) {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if enc.Encode(s) != nil {
		return nil, false
	}
	return bytes.TrimSuffix(b.Bytes(), []byte("\n")), true
}

func videoObjectURLs(spans []urlSpan, object []byte, offset int, base string, top bool) []urlSpan {
	members, ok := jsonscan.Object(object)
	if !ok {
		return spans
	}
	var id string
	var urls, lists, data []jsonscan.Member
	for _, m := range members {
		key, _ := jsonscan.Unquote(m.Key)
		switch key {
		case "id":
			id = ""
			if jsonscan.IsString(m.Value) {
				id, _ = jsonscan.Unquote(m.Value)
			}
		case "polling_url":
			urls = append(urls, m)
		case "unsigned_urls":
			lists = append(lists, m)
		case "data":
			if top {
				data = append(data, m)
			}
		}
	}
	if id != "" && checkResourceID(id) == nil {
		for _, m := range urls {
			spans = appendVideoURL(spans, offset+m.Start, m.Value, id, base)
		}
		for _, m := range lists {
			elems, _ := jsonscan.ArraySpans(m.Value)
			for _, e := range elems {
				spans = appendVideoURL(spans, offset+m.Start+e.Start, m.Value[e.Start:e.End], id, base)
			}
		}
	}
	for _, m := range data {
		elems, _ := jsonscan.ArraySpans(m.Value)
		for _, e := range elems {
			spans = videoObjectURLs(spans, m.Value[e.Start:e.End], offset+m.Start+e.Start, base, false)
		}
	}
	return spans
}

func appendVideoURL(spans []urlSpan, start int, raw []byte, id, base string) []urlSpan {
	if !jsonscan.IsString(raw) {
		return spans
	}
	u, ok := jsonscan.Unquote(raw)
	if !ok {
		return spans
	}
	if at, ok := atCore(u, id, base); ok {
		spans = append(spans, urlSpan{start, start + len(raw), at})
	}
	return spans
}

func atCore(raw, id, base string) (string, bool) {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.Opaque != "" || (u.Scheme != "http" && u.Scheme != "https") {
		return "", false
	}
	segments := strings.Split(u.EscapedPath(), "/")
	for i := 0; i+2 < len(segments); i++ {
		if segments[i+1] != "videos" {
			continue
		}
		if name, err := url.PathUnescape(segments[i+2]); err != nil || name != id {
			continue
		}
		rest := strings.Join(segments[i+3:], "/")
		if rest != "" && rest != "content" {
			return "", false
		}
		out := base + "/videos/" + url.PathEscape(id)
		if rest != "" {
			out += "/" + rest
		}
		if u.RawQuery != "" {
			out += "?" + u.RawQuery
		}
		if u.Fragment != "" {
			out += "#" + u.EscapedFragment()
		}
		return out, true
	}
	return "", false
}
