package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/sdk"
)

const (
	defaultImageAspectRatio = "1:1"
	defaultImageResolution  = "1k"
)

var imageSizeRatios = map[string]string{
	"1024x1024": "1:1",
	"2048x2048": "1:1",
	"1792x1024": "16:9",
	"1024x1792": "9:16",
	"1536x1024": "3:2",
	"1024x1536": "2:3",
}

var imageNamedRatios = map[string]string{"square": "1:1", "landscape": "16:9", "portrait": "9:16"}

var imageAspectRatios = map[string]bool{
	"1:1": true, "3:4": true, "4:3": true, "9:16": true, "16:9": true, "2:3": true, "3:2": true,
	"9:19.5": true, "19.5:9": true, "9:20": true, "20:9": true, "1:2": true, "2:1": true, "21:9": true, "5:2": true,
}

var imageSizeRatioChoices = []struct {
	name  string
	value float64
}{
	{"1:1", 1}, {"16:9", 16.0 / 9}, {"9:16", 9.0 / 16}, {"9:20", 9.0 / 20}, {"20:9", 20.0 / 9},
	{"4:3", 4.0 / 3}, {"3:4", 3.0 / 4}, {"3:2", 3.0 / 2}, {"2:3", 2.0 / 3},
	{"19.5:9", 19.5 / 9}, {"9:19.5", 9 / 19.5}, {"2:1", 2}, {"1:2", 1.0 / 2}, {"21:9", 21.0 / 9}, {"5:2", 5.0 / 2},
}

type xaiImageRef struct {
	Type string `json:"type"`
	URL  string `json:"url"`
}

type xaiImageRequest struct {
	Model          string        `json:"model"`
	Prompt         string        `json:"prompt"`
	ResponseFormat string        `json:"response_format"`
	AspectRatio    string        `json:"aspect_ratio,omitempty"`
	Resolution     string        `json:"resolution,omitempty"`
	Quality        string        `json:"quality,omitempty"`
	N              int64         `json:"n,omitempty"`
	Image          *xaiImageRef  `json:"image,omitempty"`
	Images         []xaiImageRef `json:"images,omitempty"`
}

type xaiImageReply struct {
	Created int64 `json:"created"`
	Data    []struct {
		B64JSON       string `json:"b64_json"`
		URL           string `json:"url"`
		RevisedPrompt string `json:"revised_prompt"`
		MimeType      string `json:"mime_type"`
		OutputFormat  string `json:"output_format"`
	} `json:"data"`
	Usage json.RawMessage `json:"usage"`
}

type openAIImage struct {
	B64JSON       string `json:"b64_json,omitempty"`
	URL           string `json:"url,omitempty"`
	RevisedPrompt string `json:"revised_prompt,omitempty"`
}

type openAIImagesReply struct {
	Created int64           `json:"created"`
	Data    []openAIImage   `json:"data"`
	Usage   json.RawMessage `json:"usage,omitempty"`
}

func images(ctx context.Context, call sdk.Call, out *sdk.Stream) error {
	format := call.Request.Native.Format
	edit := format == llm.FormatOpenAIImagesEdits
	xreq, err := buildImageRequest(call.Request, edit)
	if err != nil {
		return err
	}
	body, err := json.Marshal(xreq)
	if err != nil {
		return err
	}
	s, err := readSettings(call.Account.Settings)
	if err != nil {
		return err
	}
	tg, err := accountTarget(s, call.Account.Credential)
	if err != nil {
		return err
	}
	path := "/images/generations"
	if edit {
		path = "/images/edits"
	}
	hreq, err := http.NewRequestWithContext(ctx, http.MethodPost, tg.base+path, bytes.NewReader(body))
	if err != nil {
		return &llm.Error{Code: llm.CodeInvalidRequest, Scope: llm.ScopeCredential, Message: "bad base_url: " + err.Error()}
	}
	hreq.Header.Set("Authorization", "Bearer "+tg.token)
	hreq.Header.Set("Content-Type", "application/json")
	hreq.Header.Set("Accept", "application/json")
	if tg.cli {
		setCLIIdentity(hreq, floors.cachedClientVersion(tg.base, s))
	} else {
		hreq.Header.Set("User-Agent", "pluxy-xai/"+version)
	}
	resp, err := sendEndpointRequest(ctx, hreq, call.Request.Model)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	raw, err := sdk.ReadReply(ctx, resp.Body)
	if err != nil {
		return err
	}
	var reply xaiImageReply
	if json.Unmarshal(raw, &reply) != nil {
		return &llm.Error{Code: llm.CodeUpstream, Status: http.StatusBadGateway, Scope: llm.ScopeEndpoint, Message: "the upstream image reply is not a JSON object"}
	}
	data := imageReplyData(reply, xreq.ResponseFormat)
	if len(data) == 0 {
		return &llm.Error{Code: llm.CodeUpstream, Status: http.StatusBadGateway, Scope: llm.ScopeEndpoint, Message: "upstream did not return image output"}
	}
	usage := usageFrom(reply.Usage)
	if call.Request.Stream {
		return writeImageStream(out, format, data, reply.Usage, usage)
	}
	created := reply.Created
	if created <= 0 {
		created = time.Now().Unix()
	}
	rawUsage := reply.Usage
	if !isJSONObject(rawUsage) {
		rawUsage = nil
	}
	encoded, err := json.Marshal(openAIImagesReply{Created: created, Data: data, Usage: rawUsage})
	if err != nil {
		return err
	}
	if err := out.StartBody(format, "application/json"); err != nil {
		return err
	}
	if err := out.Body(string(encoded)); err != nil {
		return err
	}
	return out.Finish(llm.Finish{Reason: llm.FinishStop}, usage)
}

func writeImageStream(out *sdk.Stream, format string, data []openAIImage, rawUsage json.RawMessage, usage *llm.Usage) error {
	event := "image_generation.completed"
	if format == llm.FormatOpenAIImagesEdits {
		event = "image_edit.completed"
	}
	if err := out.StartBody(format, "text/event-stream"); err != nil {
		return err
	}
	for _, img := range data {
		frame := struct {
			Type    string          `json:"type"`
			B64JSON string          `json:"b64_json,omitempty"`
			URL     string          `json:"url,omitempty"`
			Usage   json.RawMessage `json:"usage,omitempty"`
		}{Type: event, B64JSON: img.B64JSON, URL: img.URL}
		if isJSONObject(rawUsage) {
			frame.Usage = rawUsage
		}
		encoded, err := json.Marshal(frame)
		if err != nil {
			return err
		}
		if err := out.Body(fmt.Sprintf("event: %s\ndata: %s\n\n", event, encoded)); err != nil {
			return err
		}
	}
	return out.Finish(llm.Finish{Reason: llm.FinishStop}, usage)
}

func imageReplyData(reply xaiImageReply, responseFormat string) []openAIImage {
	var data []openAIImage
	for _, item := range reply.Data {
		b64, url := strings.TrimSpace(item.B64JSON), strings.TrimSpace(item.URL)
		if b64 == "" && url == "" {
			continue
		}
		mimeType := strings.TrimSpace(item.MimeType)
		if mimeType == "" {
			mimeType = strings.TrimSpace(item.OutputFormat)
		}
		img := openAIImage{RevisedPrompt: strings.TrimSpace(item.RevisedPrompt)}
		switch {
		case responseFormat == "url" && url != "":
			img.URL = url
		case responseFormat == "url":
			img.URL = "data:" + imageMimeType(mimeType) + ";base64," + b64
		case b64 != "":
			img.B64JSON = b64
		default:
			img.URL = url
		}
		data = append(data, img)
	}
	return data
}

func imageMimeType(format string) string {
	if strings.Contains(format, "/") {
		return format
	}
	switch strings.ToLower(strings.TrimSpace(format)) {
	case "jpg", "jpeg":
		return "image/jpeg"
	case "webp":
		return "image/webp"
	default:
		return "image/png"
	}
}

func isJSONObject(raw json.RawMessage) bool {
	return bytes.HasPrefix(bytes.TrimSpace(raw), []byte("{"))
}

func buildImageRequest(r llm.Request, edit bool) (xaiImageRequest, error) {
	var fields map[string]json.RawMessage
	if json.Unmarshal(r.Native.Body, &fields) != nil || fields == nil {
		return xaiImageRequest{}, badRequest("the request body is not a JSON object")
	}
	prompt := strings.TrimSpace(stringField(fields["prompt"]))
	if prompt == "" {
		return xaiImageRequest{}, badRequest("prompt is required")
	}
	size := strings.ToLower(strings.TrimSpace(stringField(fields["size"])))
	req := xaiImageRequest{
		Model:          r.Model,
		Prompt:         prompt,
		ResponseFormat: "b64_json",
		AspectRatio:    imageAspectRatio(stringField(fields["aspect_ratio"]), size),
		Resolution:     imageResolution(stringField(fields["resolution"]), size),
		Quality:        strings.TrimSpace(stringField(fields["quality"])),
	}
	if strings.EqualFold(strings.TrimSpace(stringField(fields["response_format"])), "url") {
		req.ResponseFormat = "url"
	}
	if n, ok := numberField(fields["n"]); ok && n > 0 {
		req.N = int64(n)
	}
	if !edit {
		if req.AspectRatio == "" {
			req.AspectRatio = defaultImageAspectRatio
		}
		if req.Resolution == "" {
			req.Resolution = defaultImageResolution
		}
		return req, nil
	}
	refs := imageRefs(fields["image"], fields["images"])
	switch len(refs) {
	case 0:
		return xaiImageRequest{}, badRequest("image is required")
	case 1:
		req.Image = &refs[0]
	default:
		req.Images = refs
	}
	return req, nil
}

func stringField(raw json.RawMessage) string {
	var s string
	_ = json.Unmarshal(raw, &s)
	return s
}

func numberField(raw json.RawMessage) (float64, bool) {
	var n float64
	if json.Unmarshal(raw, &n) != nil {
		return 0, false
	}
	return n, true
}

func imageAspectRatio(explicit, size string) string {
	ratio := strings.ToLower(strings.TrimSpace(explicit))
	if named, ok := imageNamedRatios[ratio]; ok {
		ratio = named
	}
	if !imageAspectRatios[ratio] {
		ratio = ""
	}
	if fromSize := imageSizeRatio(size); fromSize != "" {
		return fromSize
	}
	return ratio
}

func imageSizeRatio(size string) string {
	if ratio, ok := imageSizeRatios[size]; ok {
		return ratio
	}
	if imageAspectRatios[size] {
		return size
	}
	widthText, heightText, ok := strings.Cut(size, "x")
	if !ok {
		return ""
	}
	width, errWidth := strconv.Atoi(widthText)
	height, errHeight := strconv.Atoi(heightText)
	if errWidth != nil || errHeight != nil || width <= 0 || height <= 0 {
		return ""
	}
	want := float64(width) / float64(height)
	best, bestDistance := "", math.Inf(1)
	for _, choice := range imageSizeRatioChoices {
		if distance := math.Abs(math.Log(choice.value / want)); distance < bestDistance {
			best, bestDistance = choice.name, distance
		}
	}
	return best
}

func imageResolution(explicit, size string) string {
	switch r := strings.ToLower(strings.TrimSpace(explicit)); r {
	case "1k", "1.5k", "2k":
		return r
	}
	if strings.Contains(size, "2048") {
		return "2k"
	}
	return ""
}

func imageRefs(image, images json.RawMessage) []xaiImageRef {
	var refs []xaiImageRef
	add := func(raw json.RawMessage) {
		if url := imageRefURL(raw); url != "" {
			refs = append(refs, xaiImageRef{Type: "image_url", URL: url})
		}
	}
	add(image)
	var list []json.RawMessage
	if json.Unmarshal(images, &list) == nil {
		for _, raw := range list {
			add(raw)
		}
	}
	return refs
}

func imageRefURL(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return strings.TrimSpace(s)
	}
	var obj struct {
		ImageURL json.RawMessage `json:"image_url"`
		URL      string          `json:"url"`
	}
	if json.Unmarshal(raw, &obj) != nil {
		return ""
	}
	var nested struct {
		URL string `json:"url"`
	}
	switch {
	case json.Unmarshal(obj.ImageURL, &s) == nil && strings.TrimSpace(s) != "":
		return strings.TrimSpace(s)
	case json.Unmarshal(obj.ImageURL, &nested) == nil && strings.TrimSpace(nested.URL) != "":
		return strings.TrimSpace(nested.URL)
	}
	return strings.TrimSpace(obj.URL)
}
