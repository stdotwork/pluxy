package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"mime"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"slices"
	"strings"

	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/sdk"
	"github.com/stdotwork/pluxy/next/wirecase"
)

func images(ctx context.Context, call sdk.Call, out *sdk.Stream) error {
	return imagesTo(ctx, call, streamOut{out})
}

func imagesTo(ctx context.Context, call sdk.Call, out bodyOut) error {
	s, wire, key, err := account(call)
	if err != nil {
		return err
	}
	if err := requireOpenAIWire(wire, "images"); err != nil {
		return err
	}
	path := "/images/generations"
	if call.Request.Native != nil && call.Request.Native.Format == llm.FormatOpenAIImagesEdits {
		path = "/images/edits"
	}
	if call.Request.Native == nil {
		return &llm.Error{Code: llm.CodeInvalidRequest, Message: "the Images API request has no native body", Scope: llm.ScopeRequest}
	}
	body, contentType, err := imageBody(call)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(s.BaseURL, "/")+path, bytes.NewReader(body))
	if err != nil {
		return &llm.Error{Code: llm.CodeInvalidRequest, Message: "bad base_url: " + err.Error(), Scope: llm.ScopeCredential}
	}
	req.Header.Set("Content-Type", contentType)
	setKey(req, wire, key, call.Request.Native)
	if call.Request.Stream {
		req.Header.Set("Accept", "text/event-stream")
	} else {
		req.Header.Set("Accept", "application/json")
	}
	resp, err := client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return &llm.Error{Code: llm.CodeUnavailable, Message: "upstream unreachable: " + err.Error(), Scope: llm.ScopeEndpoint}
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return noEndpoint(replyError(resp, call.Request.Model, ""), "images", path)
	}
	ct := resp.Header.Get("Content-Type")
	if ct == "" {
		ct = "application/json"
		if call.Request.Stream {
			ct = "text/event-stream"
		}
	}
	if err := out.StartBody(call.Request.Native.Format, ct); err != nil {
		return err
	}
	bw := out.BodyWriter()
	usage, err := relayWithUsage(bw, resp.Body, wirecase.IsEventStream(ct))
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return &llm.Error{Code: llm.CodeUpstream, Message: "reading upstream response: " + err.Error(), Scope: llm.ScopeEndpoint}
	}
	if err := bw.Close(); err != nil {
		return err
	}
	return out.Finish(llm.Finish{Reason: llm.FinishStop}, usage)
}

func imageBody(call sdk.Call) ([]byte, string, error) {
	var body map[string]json.RawMessage
	if err := json.Unmarshal(call.Request.Native.Body, &body); err != nil || body == nil {
		return nil, "", &llm.Error{Code: llm.CodeInvalidRequest, Message: "the Images API request body is not a JSON object", Scope: llm.ScopeRequest}
	}
	if call.Request.Native.Format == llm.FormatOpenAIImagesEdits {
		if multipartBody, ok, err := buildImageEdit(body, call.Request.Model); err != nil {
			return nil, "", err
		} else if ok {
			return multipartBody.body, multipartBody.contentType, nil
		}
	}
	out, changed, err := withModel(call.Request.Native.Body, body, call.Request.Model)
	if err != nil {
		return nil, "", err
	}
	if changed {
		return out, "application/json", nil
	}
	return call.Request.Native.Body, "application/json", nil
}

type multipartImage struct {
	body        []byte
	contentType string
}

var imageEditOverlays = []string{"mask", "markup"}

func buildImageEdit(body map[string]json.RawMessage, model string) (multipartImage, bool, error) {
	images, err := imageParts(body["images"])
	if err != nil {
		return multipartImage{}, false, err
	}
	if len(images) == 0 {
		return multipartImage{}, false, nil
	}
	for _, image := range images {
		if _, _, ok := parseDataURL(image.url); !ok {
			return multipartImage{}, false, nil
		}
	}
	overlays := map[string]string{}
	for _, name := range imageEditOverlays {
		raw := body[name]
		if len(raw) == 0 || string(raw) == "null" {
			continue
		}
		var m struct {
			FileID   string `json:"file_id"`
			ImageURL string `json:"image_url"`
		}
		if err := json.Unmarshal(raw, &m); err != nil {
			return multipartImage{}, false, &llm.Error{Code: llm.CodeInvalidRequest, Message: "the Images API " + name + " is not an object", Scope: llm.ScopeRequest}
		}
		if m.ImageURL != "" {
			if _, _, ok := parseDataURL(m.ImageURL); !ok {
				return multipartImage{}, false, nil
			}
			overlays[name] = m.ImageURL
		} else if m.FileID != "" {
			return multipartImage{}, false, nil
		}
	}

	var buf bytes.Buffer
	writer := multipart.NewWriter(&buf)
	if model != "" {
		if err := writer.WriteField("model", model); err != nil {
			return multipartImage{}, false, err
		}
	}
	for name, raw := range body {
		if name == "model" || name == "images" || slices.Contains(imageEditOverlays, name) {
			continue
		}
		if err := writeImageFormField(writer, name, raw); err != nil {
			return multipartImage{}, false, err
		}
	}
	imageField := "image"
	if len(images) > 1 {
		imageField = "image[]"
	}
	for i, image := range images {
		mediaType, data, _ := parseDataURL(image.url)
		if err := writeImageFile(writer, imageField, fmt.Sprintf("image-%d%s", i+1, extensionForMediaType(mediaType)), mediaType, data); err != nil {
			return multipartImage{}, false, err
		}
	}
	for _, name := range imageEditOverlays {
		url, ok := overlays[name]
		if !ok {
			continue
		}
		mediaType, data, _ := parseDataURL(url)
		if err := writeImageFile(writer, name, name+extensionForMediaType(mediaType), mediaType, data); err != nil {
			return multipartImage{}, false, err
		}
	}
	if err := writer.Close(); err != nil {
		return multipartImage{}, false, err
	}
	return multipartImage{body: buf.Bytes(), contentType: writer.FormDataContentType()}, true, nil
}

type imagePart struct {
	url string
}

func imageParts(raw json.RawMessage) ([]imagePart, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return nil, nil
	}
	var values []struct {
		FileID   string `json:"file_id"`
		ImageURL string `json:"image_url"`
	}
	if err := json.Unmarshal(raw, &values); err != nil {
		return nil, &llm.Error{Code: llm.CodeInvalidRequest, Message: "the Images API images are not a list", Scope: llm.ScopeRequest}
	}
	out := make([]imagePart, 0, len(values))
	for _, v := range values {
		switch {
		case v.ImageURL != "":
			out = append(out, imagePart{url: v.ImageURL})
		case v.FileID != "":
			out = append(out, imagePart{})
		}
	}
	return out, nil
}

func writeImageFormField(writer *multipart.Writer, name string, raw json.RawMessage) error {
	if len(raw) == 0 || string(raw) == "null" {
		return nil
	}
	var values []json.RawMessage
	if err := json.Unmarshal(raw, &values); err == nil {
		for _, value := range values {
			if err := writeImageFormValue(writer, name, value); err != nil {
				return err
			}
		}
		return nil
	}
	return writeImageFormValue(writer, name, raw)
}

func writeImageFormValue(writer *multipart.Writer, name string, raw json.RawMessage) error {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return writer.WriteField(name, s)
	}
	return writer.WriteField(name, string(raw))
}

func writeImageFile(writer *multipart.Writer, field, filename, mediaType string, data []byte) error {
	if err := checkPartMediaType(mediaType); err != nil {
		return err
	}
	h := make(textproto.MIMEHeader)
	h.Set("Content-Disposition", multipart.FileContentDisposition(field, filename))
	if mediaType == "" {
		mediaType = "application/octet-stream"
	}
	h.Set("Content-Type", mediaType)
	part, err := writer.CreatePart(h)
	if err != nil {
		return err
	}
	_, err = part.Write(data)
	return err
}

func checkPartMediaType(mediaType string) error {
	if strings.ContainsAny(mediaType, "\r\n") {
		return &llm.Error{Code: llm.CodeInvalidRequest, Status: http.StatusBadRequest, Scope: llm.ScopeRequest, Message: "a file's media type has a line break"}
	}
	return nil
}

func parseDataURL(s string) (mediaType string, data []byte, ok bool) {
	const scheme = "data:"
	if len(s) < len(scheme) || !strings.EqualFold(s[:len(scheme)], scheme) {
		return "", nil, false
	}
	meta, payload, found := strings.Cut(s[len(scheme):], ",")
	if !found {
		return "", nil, false
	}
	parts := strings.Split(meta, ";")
	mediaType = "application/octet-stream"
	if parts[0] != "" {
		mediaType = parts[0]
	}
	base64Encoded := false
	for _, p := range parts[1:] {
		if strings.EqualFold(strings.TrimSpace(p), "base64") {
			base64Encoded = true
		}
	}
	if !base64Encoded {
		return "", nil, false
	}
	data, err := base64.StdEncoding.DecodeString(payload)
	if err != nil {
		return "", nil, false
	}
	return mediaType, data, true
}

func extensionForMediaType(mediaType string) string {
	exts, err := mime.ExtensionsByType(mediaType)
	if err == nil && len(exts) > 0 {
		return exts[0]
	}
	return ""
}

func withModel(original []byte, body map[string]json.RawMessage, model string) ([]byte, bool, error) {
	if model == "" {
		return original, false, nil
	}
	var current string
	_ = json.Unmarshal(body["model"], &current)
	if current == model {
		return original, false, nil
	}
	raw, err := json.Marshal(model)
	if err != nil {
		return nil, false, err
	}
	body["model"] = raw
	out, err := json.Marshal(body)
	if err != nil {
		return nil, false, err
	}
	return out, true, nil
}
