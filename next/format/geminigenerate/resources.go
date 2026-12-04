package geminigenerate

import (
	"bytes"
	"encoding/json"
	"net/url"
	"strings"
)

type resourceFile struct {
	URI      string `json:"fileUri"`
	URISnake string `json:"file_uri"`
}

type resourcePart struct {
	File      *resourceFile `json:"fileData"`
	FileSnake *resourceFile `json:"file_data"`
}

type resourceContent struct {
	Parts []resourcePart `json:"parts"`
}

type resourceRequest struct {
	Cache       string            `json:"cachedContent"`
	CacheSnake  string            `json:"cached_content"`
	Contents    []resourceContent `json:"contents"`
	System      *resourceContent  `json:"systemInstruction"`
	SystemSnake *resourceContent  `json:"system_instruction"`
	Inner       *resourceRequest  `json:"generateContentRequest"`
	InnerSnake  *resourceRequest  `json:"generate_content_request"`
}

// UsedResources returns the names of the Gemini API's account-bound resources a
// GenerateContentRequest uses, or a CountTokensRequest through its generateContentRequest: its
// cachedContent, then files/{id} for each fileData whose fileUri names a Files API file, either
// as files/{id} or as https://generativelanguage.googleapis.com/{version}/files/{id}.
func UsedResources(body []byte) []string {
	if !bytes.Contains(body, []byte("cachedContents")) && !bytes.Contains(body, []byte("files")) {
		return nil
	}
	var req resourceRequest
	_ = json.Unmarshal(body, &req)
	var names []string
	seen := map[string]bool{}
	add := func(name string) {
		if name != "" && !seen[name] {
			seen[name] = true
			names = append(names, name)
		}
	}
	var walk func(r *resourceRequest, depth int)
	walk = func(r *resourceRequest, depth int) {
		for _, c := range []string{r.Cache, r.CacheSnake} {
			if id, ok := strings.CutPrefix(strings.TrimSpace(c), "cachedContents/"); ok && id != "" && !strings.Contains(id, "/") {
				add("cachedContents/" + id)
			}
		}
		contents := append([]resourceContent(nil), r.Contents...)
		for _, s := range []*resourceContent{r.System, r.SystemSnake} {
			if s != nil {
				contents = append(contents, *s)
			}
		}
		for _, c := range contents {
			for _, p := range c.Parts {
				for _, f := range []*resourceFile{p.File, p.FileSnake} {
					if f != nil {
						add(fileName(f.URI))
						add(fileName(f.URISnake))
					}
				}
			}
		}
		for _, inner := range []*resourceRequest{r.Inner, r.InnerSnake} {
			if inner != nil && depth == 0 {
				walk(inner, 1)
			}
		}
	}
	walk(&req, 0)
	return names
}

func fileName(uri string) string {
	uri = strings.TrimSpace(uri)
	path := uri
	if strings.Contains(uri, "://") {
		u, err := url.Parse(uri)
		if err != nil || !strings.EqualFold(u.Scheme, "https") || !strings.EqualFold(u.Host, "generativelanguage.googleapis.com") {
			return ""
		}
		_, path, _ = strings.Cut(strings.TrimPrefix(u.Path, "/"), "/")
	}
	id, ok := strings.CutPrefix(path, "files/")
	if !ok || id == "" || strings.ContainsAny(id, "/?#") {
		return ""
	}
	return "files/" + id
}
