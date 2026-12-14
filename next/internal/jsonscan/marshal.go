package jsonscan

import (
	"bytes"
	"encoding/json"
	"slices"
)

func Marshal(v any) ([]byte, error) {
	if b, ok := appendValue(nil, v); ok {
		return b, nil
	}
	return json.Marshal(v)
}

func appendValue(dst []byte, v any) ([]byte, bool) {
	switch v := v.(type) {
	case nil:
		return append(dst, "null"...), true
	case json.RawMessage:
		return appendRaw(dst, v)
	case []json.RawMessage:
		return appendList(dst, v, appendRaw)
	case map[string]json.RawMessage:
		return appendMap(dst, v, appendRaw)
	case []map[string]json.RawMessage:
		return appendList(dst, v, func(dst []byte, m map[string]json.RawMessage) ([]byte, bool) {
			return appendMap(dst, m, appendRaw)
		})
	case map[string]any:
		return appendMap(dst, v, appendValue)
	case []any:
		return appendList(dst, v, appendValue)
	}
	b, err := json.Marshal(v)
	if err != nil {
		return dst, false
	}
	return append(dst, b...), true
}

func appendList[E any](dst []byte, list []E, each func([]byte, E) ([]byte, bool)) ([]byte, bool) {
	if list == nil {
		return append(dst, "null"...), true
	}
	dst = append(dst, '[')
	for i, e := range list {
		if i > 0 {
			dst = append(dst, ',')
		}
		var ok bool
		if dst, ok = each(dst, e); !ok {
			return dst, false
		}
	}
	return append(dst, ']'), true
}

func appendMap[V any](dst []byte, m map[string]V, each func([]byte, V) ([]byte, bool)) ([]byte, bool) {
	if m == nil {
		return append(dst, "null"...), true
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	dst = append(dst, '{')
	for i, k := range keys {
		if i > 0 {
			dst = append(dst, ',')
		}
		dst = appendKey(dst, k)
		dst = append(dst, ':')
		var ok bool
		if dst, ok = each(dst, m[k]); !ok {
			return dst, false
		}
	}
	return append(dst, '}'), true
}

func appendKey(dst []byte, k string) []byte {
	for i := 0; i < len(k); i++ {
		if c := k[i]; c < 0x20 || c >= 0x7f || c == '"' || c == '\\' || c == '<' || c == '>' || c == '&' {
			b, _ := json.Marshal(k)
			return append(dst, b...)
		}
	}
	dst = append(dst, '"')
	dst = append(dst, k...)
	return append(dst, '"')
}

func appendRaw(dst []byte, raw json.RawMessage) ([]byte, bool) {
	if raw == nil {
		return append(dst, "null"...), true
	}
	start := len(dst)
	dst, ok := AppendCompact(dst, raw, 0)
	if !ok {
		return dst[:start], false
	}
	return escapeHTML(dst, start), true
}

const hexDigits = "0123456789abcdef"

func escapeHTML(dst []byte, start int) []byte {
	text := dst[start:]
	if bytes.IndexByte(text, '<') < 0 && bytes.IndexByte(text, '>') < 0 && bytes.IndexByte(text, '&') < 0 && bytes.IndexByte(text, 0xE2) < 0 {
		return dst
	}
	text = slices.Clone(text)
	dst = dst[:start]
	from := 0
	for i := 0; i < len(text); i++ {
		switch c := text[i]; {
		case c == '<' || c == '>' || c == '&':
			dst = append(dst, text[from:i]...)
			dst = append(dst, '\\', 'u', '0', '0', hexDigits[c>>4], hexDigits[c&0xF])
			from = i + 1
		case c == 0xE2 && i+2 < len(text) && text[i+1] == 0x80 && text[i+2]&^1 == 0xA8:
			dst = append(dst, text[from:i]...)
			dst = append(dst, '\\', 'u', '2', '0', '2', hexDigits[text[i+2]&0xF])
			from = i + 3
			i += 2
		}
	}
	return append(dst, text[from:]...)
}
