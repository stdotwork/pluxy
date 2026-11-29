package geminigenerate

import (
	"bytes"
	"strconv"
	"strings"

	"github.com/stdotwork/pluxy/next/internal/jsonscan"
)

const cloudStorageRefused = "a Cloud Storage (gs://) file URI is refused: Vertex AI would read the object with the account's own permissions, for whoever holds the client key"

func cloudStorageURI(uri string) bool {
	uri = strings.TrimSpace(uri)
	return len(uri) >= 3 && strings.EqualFold(uri[:3], "gs:")
}

func mayNameCloudStorage(body []byte) bool {
	if bytes.Contains(body, []byte(`\u`)) {
		return true
	}
	for i := 0; ; i++ {
		j := bytes.IndexByte(body[i:], ':')
		if j < 0 {
			return false
		}
		i += j
		if i >= 2 && body[i-1]|0x20 == 's' && body[i-2]|0x20 == 'g' {
			return true
		}
	}
}

type jsonLevel struct {
	object  bool
	key     []byte
	fileURI bool
	index   int
}

func cloudStorageFileURI(body []byte) (string, bool) {
	if !mayNameCloudStorage(body) {
		return "", false
	}
	var stack []jsonLevel
	expectKey := false
	for i := 0; i < len(body); i++ {
		switch body[i] {
		case '{':
			stack = append(stack, jsonLevel{object: true})
			expectKey = true
		case '[':
			stack = append(stack, jsonLevel{})
			expectKey = false
		case '}', ']':
			if len(stack) == 0 {
				return "", false
			}
			stack = stack[:len(stack)-1]
		case ',':
			if len(stack) == 0 {
				return "", false
			}
			if top := &stack[len(stack)-1]; top.object {
				expectKey = true
			} else {
				top.index++
			}
		case ':':
			expectKey = false
		case '"':
			end := stringEnd(body, i)
			if end < 0 {
				return "", false
			}
			s := body[i:end]
			if n := len(stack); n > 0 {
				top := &stack[n-1]
				switch {
				case expectKey && top.object:
					top.key, top.fileURI = s, isFileURIKey(s)
				case top.object && top.fileURI:
					if v, ok := jsonscan.Unquote(s); ok && cloudStorageURI(v) {
						return jsonPath(stack), true
					}
				}
			}
			i = end - 1
		}
	}
	return "", false
}

func stringEnd(body []byte, start int) int {
	for i := start + 1; i < len(body); {
		j := bytes.IndexAny(body[i:], `"\`)
		if j < 0 {
			return -1
		}
		i += j
		if body[i] == '"' {
			return i + 1
		}
		i += 2
	}
	return -1
}

func isFileURIKey(quoted []byte) bool {
	if bytes.IndexByte(quoted, '\\') < 0 {
		key := quoted[1 : len(quoted)-1]
		return string(key) == "fileUri" || string(key) == "file_uri"
	}
	key, ok := jsonscan.Unquote(quoted)
	return ok && (key == "fileUri" || key == "file_uri")
}

func jsonPath(stack []jsonLevel) string {
	var b strings.Builder
	for _, l := range stack {
		if !l.object {
			b.WriteString("[" + strconv.Itoa(l.index) + "]")
			continue
		}
		key, _ := jsonscan.Unquote(l.key)
		if b.Len() > 0 {
			b.WriteByte('.')
		}
		b.WriteString(key)
	}
	return b.String()
}
