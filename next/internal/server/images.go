package server

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"strconv"
	"strings"

	"github.com/stdotwork/pluxy/next/format/openairesponses"
	"github.com/stdotwork/pluxy/next/llm"
)

const defaultImageModel = "gpt-image-2"

var imagesGenerationsEndpoint = endpoint{
	format:       llm.FormatOpenAIImagesGenerations,
	headers:      openairesponses.Headers,
	defaultModel: defaultImageModel,
	check:        func(body map[string]json.RawMessage, _ bool) *llm.Error { return needPrompt(body) },
}

var imagesEditsEndpoint = endpoint{
	format:       llm.FormatOpenAIImagesEdits,
	headers:      openairesponses.Headers,
	form:         true,
	defaultModel: defaultImageModel,
	check: func(body map[string]json.RawMessage, fromForm bool) *llm.Error {
		if e := needPrompt(body); e != nil {
			return e
		}
		var images []struct {
			ImageURL string `json:"image_url"`
		}
		_ = json.Unmarshal(body["images"], &images)
		if fromForm && len(images) == 0 {
			return badImagesRequest("image is required")
		}
		return nil
	},
}

func needPrompt(body map[string]json.RawMessage) *llm.Error {
	var prompt string
	_ = json.Unmarshal(body["prompt"], &prompt)
	if strings.TrimSpace(prompt) == "" {
		return badImagesRequest("prompt is required")
	}
	return nil
}

func badImagesRequest(what string) *llm.Error {
	return &llm.Error{Code: llm.CodeInvalidRequest, Status: http.StatusBadRequest, Scope: llm.ScopeRequest, Message: "Invalid request: " + what}
}

func mediaType(contentType string) string {
	mt, _, _ := strings.Cut(contentType, ";")
	return strings.ToLower(strings.TrimSpace(mt))
}

func formJSON(contentType string, body []byte) (json.RawMessage, *llm.Error) {
	_, params, err := mime.ParseMediaType(contentType)
	if err != nil || params["boundary"] == "" {
		return nil, badImagesRequest("the multipart body has no boundary")
	}
	form, err := multipart.NewReader(bytes.NewReader(body), params["boundary"]).ReadForm(MaxRequestBody)
	if err != nil {
		return nil, badImagesRequest(err.Error())
	}
	defer func() { _ = form.RemoveAll() }()
	out := map[string]any{}
	parts := map[string]map[string]any{"mask": {}, "markup": {}}
	for key, values := range form.Value {
		key = strings.TrimSpace(key)
		if key == "" || len(values) == 0 {
			continue
		}
		vals := make([]any, len(values))
		for i, v := range values {
			vals[i] = formValue(key, v)
		}
		var v any = vals
		if len(vals) == 1 {
			v = vals[0]
		}
		if name, field, ok := imagePartField(key); ok {
			parts[name][field] = v
		} else {
			out[key] = v
		}
	}
	for name, part := range parts {
		if files := form.File[name]; len(files) > 0 {
			u, err := dataURL(files[0])
			if err != nil {
				return nil, badImagesRequest(err.Error())
			}
			part["image_url"] = u
		}
		if len(part) > 0 {
			out[name] = part
		}
	}
	if files := form.File["file"]; len(files) > 0 {
		vals := make([]any, len(files))
		for i, fh := range files {
			v, err := formFileValue(fh)
			if err != nil {
				return nil, badImagesRequest(err.Error())
			}
			vals[i] = v
		}
		if len(vals) == 1 {
			out["file"] = vals[0]
		} else {
			out["file"] = vals
		}
	}
	files := form.File["image[]"]
	if len(files) == 0 {
		files = form.File["image"]
	}
	if len(files) > 0 {
		var images []any
		if prev, ok := out["images"].([]any); ok {
			images = prev
		} else if prev, ok := out["images"]; ok {
			images = []any{prev}
		}
		for _, fh := range files {
			u, err := dataURL(fh)
			if err != nil {
				return nil, badImagesRequest(err.Error())
			}
			images = append(images, map[string]string{"image_url": u})
		}
		out["images"] = images
	}
	b, err := json.Marshal(out)
	if err != nil {
		return nil, badImagesRequest(err.Error())
	}
	return b, nil
}

func imagePartField(key string) (name, field string, ok bool) {
	for _, name := range []string{"mask", "markup"} {
		switch key {
		case name + "[file_id]":
			return name, "file_id", true
		case name + "[image_url]":
			return name, "image_url", true
		}
	}
	return "", "", false
}

func formValue(key, v string) any {
	v = strings.TrimSpace(v)
	switch key {
	case "n", "output_compression", "partial_images":
		if n, err := strconv.ParseInt(v, 10, 64); err == nil {
			return n
		}
	case "stream":
		if b, err := strconv.ParseBool(v); err == nil {
			return b
		}
	}
	return v
}

func dataURL(fh *multipart.FileHeader) (string, error) {
	data, mt, err := upload(fh)
	if err != nil {
		return "", err
	}
	return "data:" + mt + ";base64," + base64.StdEncoding.EncodeToString(data), nil
}

type formFile struct {
	Filename    string `json:"filename,omitempty"`
	ContentType string `json:"content_type,omitempty"`
	Data        string `json:"data"`
}

func formFileValue(fh *multipart.FileHeader) (formFile, error) {
	data, mt, err := upload(fh)
	if err != nil {
		return formFile{}, err
	}
	return formFile{Filename: fh.Filename, ContentType: mt, Data: base64.StdEncoding.EncodeToString(data)}, nil
}

func upload(fh *multipart.FileHeader) ([]byte, string, error) {
	f, err := fh.Open()
	if err != nil {
		return nil, "", fmt.Errorf("reading the upload %q: %w", fh.Filename, err)
	}
	defer f.Close()
	data, err := io.ReadAll(f)
	if err != nil {
		return nil, "", fmt.Errorf("reading the upload %q: %w", fh.Filename, err)
	}
	mt := strings.TrimSpace(fh.Header.Get("Content-Type"))
	if mt == "" {
		mt = http.DetectContentType(data)
	}
	return data, mt, nil
}
