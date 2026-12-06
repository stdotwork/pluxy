package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/stdotwork/pluxy/next/format/geminigenerate"
	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
	"github.com/stdotwork/pluxy/next/sdk"
	"github.com/stdotwork/pluxy/next/wirecase"
)

const maxImagesReply = 64 << 20

type imagesRequestBody struct {
	Contents         []imagesContent        `json:"contents"`
	GenerationConfig imagesGenerationConfig `json:"generationConfig"`
}

type imagesContent struct {
	Parts []imagesPart `json:"parts"`
}

type imagesPart struct {
	Text       string      `json:"text,omitempty"`
	InlineData *inlineData `json:"inlineData,omitempty"`
}

type imagesGenerationConfig struct {
	ResponseModalities []string           `json:"responseModalities"`
	ImageConfig        *imagesImageConfig `json:"imageConfig,omitempty"`
}

type imagesImageConfig struct {
	AspectRatio string `json:"aspectRatio"`
}

type imageData struct {
	B64JSON string `json:"b64_json"`
}

type imagesGenerationReply struct {
	Created int64       `json:"created"`
	Data    []imageData `json:"data"`
}

func images(ctx context.Context, call sdk.Call, out *sdk.Stream) (err error) {
	req, err := readImagesRequest(call.Request)
	if err != nil {
		return err
	}
	s, err := readSettings(call.Account.Settings)
	if err != nil {
		return err
	}
	t, err := resolve(ctx, s, call.Account.Credential, call.Request.Model, false)
	if err != nil {
		return err
	}
	send := &reporting{out: out}
	if t.token != "" {
		send.redact = protocolRedactor(t.token)
		defer func() {
			if e, ok := err.(*llm.Error); ok {
				err = send.redact.Event(llm.Event{Type: llm.EventError, Error: e}).Error
			}
		}()
	}
	body, err := json.Marshal(req)
	if err != nil {
		return err
	}
	if call.Request.Native.Format == llm.FormatOpenAIImagesEdits && len(body) > maxGeminiInlineRequestBytes {
		return unsupportedImage(fmt.Sprintf("images: inline image edit request exceeds Gemini's %d MB inline limit", maxGeminiInlineRequestBytes/1_000_000))
	}
	resp, err := postBody(ctx, t, body, false, call.Request.Model)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if strings.HasPrefix(resp.Header.Get("Content-Type"), "text/event-stream") {
		return &llm.Error{Code: llm.CodeUpstream, Scope: llm.ScopeEndpoint, Message: "Gemini streamed an image generation reply"}
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxImagesReply+1))
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return &llm.Error{Code: llm.CodeUpstream, Scope: llm.ScopeEndpoint, Message: "reading upstream response: " + err.Error()}
	}
	if len(raw) > maxImagesReply {
		return &llm.Error{Code: llm.CodeUpstream, Scope: llm.ScopeEndpoint, Message: fmt.Sprintf("the upstream's reply is larger than %d MiB", maxImagesReply>>20)}
	}
	events, err := geminigenerate.DecodeResponse(raw)
	if err != nil {
		return err
	}
	var usage *llm.Usage
	finishReason := ""
	for i := len(events) - 1; i >= 0; i-- {
		if events[i].Type == llm.EventFinish {
			usage = events[i].Usage
			if events[i].Finish != nil {
				finishReason = events[i].Finish.RawReason
			}
			break
		}
	}
	data, err := imagesData(raw)
	if err != nil {
		return err
	}
	if len(data) == 0 {
		msg := "Gemini returned no image"
		if finishReason != "" {
			msg += " (finish reason " + finishReason + ")"
		}
		return &llm.Error{Code: llm.CodeUpstream, Status: http.StatusBadGateway, Scope: llm.ScopeEndpoint, Message: msg}
	}
	reply, err := json.Marshal(imagesGenerationReply{Created: time.Now().Unix(), Data: data})
	if err != nil {
		return err
	}
	if err := send.StartBody(call.Request.Native.Format, "application/json"); err != nil {
		return err
	}
	if err := send.Body(string(reply)); err != nil {
		return err
	}
	return send.Finish(llm.Finish{Reason: llm.FinishStop}, usage)
}

func protocolRedactor(token string) *protocol.Redactor {
	return protocol.NewRedactor(&protocol.Credential{Kind: protocol.CredentialOAuth, AccessToken: token})
}

func readImagesRequest(r llm.Request) (imagesRequestBody, error) {
	var out imagesRequestBody
	if r.Native == nil {
		return out, badImageRequest("the request body is missing")
	}
	var body map[string]json.RawMessage
	if json.Unmarshal(r.Native.Body, &body) != nil || body == nil {
		return out, badImageRequest("the request body is not a JSON object")
	}
	var prompt string
	if err := json.Unmarshal(body["prompt"], &prompt); err != nil || strings.TrimSpace(prompt) == "" {
		return out, badImageRequest("prompt is required")
	}
	n := 1
	if raw, ok := body["n"]; ok && string(raw) != "null" {
		if err := json.Unmarshal(raw, &n); err != nil {
			return out, badImageRequest("n must be an integer")
		}
	}
	if n < 1 {
		return out, badImageRequest("n must be at least 1")
	}
	if n > 1 {
		return out, badImageRequest("Gemini image generation supports n=1; send separate requests for more images")
	}
	if string(body["stream"]) == "true" || r.Stream {
		return out, badImageRequest("Gemini image generation does not support streaming")
	}
	var size string
	if raw, ok := body["size"]; ok && string(raw) != "null" {
		if err := json.Unmarshal(raw, &size); err != nil {
			return out, badImageRequest("size must be a string")
		}
	}
	ratio, err := geminiImageAspectRatio(size)
	if err != nil {
		return out, err
	}
	var parts []imagesPart
	if r.Native.Format == llm.FormatOpenAIImagesEdits {
		if parts, err = editInputs(body); err != nil {
			return out, err
		}
	}
	out.Contents = append(out.Contents, imagesContent{Parts: append(parts, imagesPart{Text: prompt})})
	out.GenerationConfig.ResponseModalities = []string{"IMAGE"}
	if ratio != "" {
		out.GenerationConfig.ImageConfig = &imagesImageConfig{AspectRatio: ratio}
	}
	return out, nil
}

func editInputs(body map[string]json.RawMessage) ([]imagesPart, error) {
	for _, field := range []string{"mask", "markup"} {
		if hasNonEmptyField(body[field]) {
			return nil, badImageRequest(field + ": Gemini edits an image from the prompt alone; describe the change in prompt")
		}
	}
	var images []struct {
		ImageURL string `json:"image_url"`
		FileID   string `json:"file_id"`
	}
	if raw, ok := body["images"]; ok && json.Unmarshal(raw, &images) != nil {
		return nil, badImageRequest("images must be a list of objects with an image_url")
	}
	if len(images) == 0 {
		return nil, badImageRequest("images is required")
	}
	parts := make([]imagesPart, 0, len(images))
	for i, image := range images {
		if image.FileID != "" {
			return nil, badImageRequest(fmt.Sprintf("images[%d]: Gemini cannot read an OpenAI file_id; send the image itself", i))
		}
		mediaType, data, problem := geminigenerate.InlineImage(sniffed(image.ImageURL))
		if problem != "" {
			return nil, badImageRequest(fmt.Sprintf("images[%d]: Gemini cannot take this image: %s", i, problem))
		}
		parts = append(parts, imagesPart{InlineData: &inlineData{MIMEType: mediaType, Data: data}})
	}
	if err := unappliedEditField(body); err != nil {
		return nil, err
	}
	return parts, nil
}

func unappliedEditField(body map[string]json.RawMessage) error {
	for _, f := range []struct {
		name   string
		served []string
	}{
		{"input_fidelity", []string{"low"}},
		{"quality", []string{"auto"}},
		{"background", []string{"auto", "opaque"}},
		{"output_format", []string{"png"}},
		{"response_format", []string{"b64_json"}},
	} {
		raw, ok := body[f.name]
		if !ok || string(raw) == "null" {
			continue
		}
		var v string
		if json.Unmarshal(raw, &v) == nil {
			v = strings.ToLower(strings.TrimSpace(v))
			if v == "" || slices.Contains(f.served, v) {
				continue
			}
		}
		return unsupportedImage(fmt.Sprintf("%s: Gemini image edits cannot apply %s; they serve %s", f.name, raw, strings.Join(f.served, " or ")))
	}
	return nil
}

func sniffed(url string) string {
	mediaType, data, ok := wirecase.DataURL(url)
	if !ok || !wirecase.IsMediaType(mediaType, "application/octet-stream") {
		return url
	}
	raw, err := base64.StdEncoding.DecodeString(data)
	if err != nil {
		return url
	}
	return "data:" + http.DetectContentType(raw) + ";base64," + data
}

func badImageRequest(message string) *llm.Error {
	return &llm.Error{Code: llm.CodeInvalidRequest, Status: http.StatusBadRequest, Scope: llm.ScopeRequest, Message: message}
}

func unsupportedImage(message string) *llm.Error {
	return &llm.Error{Code: llm.CodeUnsupported, Status: http.StatusBadRequest, Scope: llm.ScopeCredential, Retryable: true, Message: message}
}

func geminiImageAspectRatio(size string) (string, error) {
	size = strings.TrimSpace(size)
	if size == "" || strings.EqualFold(size, "auto") {
		return "", nil
	}
	widthText, heightText, ok := strings.Cut(strings.ToLower(size), "x")
	if !ok {
		return "", badImageRequest("size must be auto or WIDTHxHEIGHT")
	}
	width, err := strconv.Atoi(widthText)
	if err != nil || width <= 0 {
		return "", badImageRequest("size must be auto or WIDTHxHEIGHT")
	}
	height, err := strconv.Atoi(heightText)
	if err != nil || height <= 0 {
		return "", badImageRequest("size must be auto or WIDTHxHEIGHT")
	}
	want := float64(width) / float64(height)
	best := ""
	bestDistance := math.Inf(1)
	for _, ratio := range []struct {
		name  string
		value float64
	}{
		{"1:1", 1}, {"1:4", 1.0 / 4}, {"4:1", 4}, {"1:8", 1.0 / 8}, {"8:1", 8},
		{"2:3", 2.0 / 3}, {"3:2", 3.0 / 2}, {"3:4", 3.0 / 4}, {"4:3", 4.0 / 3},
		{"4:5", 4.0 / 5}, {"5:4", 5.0 / 4}, {"9:16", 9.0 / 16}, {"16:9", 16.0 / 9},
		{"21:9", 21.0 / 9},
	} {
		distance := math.Abs(math.Log(ratio.value / want))
		if distance < bestDistance {
			best, bestDistance = ratio.name, distance
		}
	}
	return best, nil
}

func imagesData(raw []byte) ([]imageData, error) {
	var reply struct {
		Candidates []struct {
			Content *struct {
				Parts []struct {
					InlineData *struct {
						Data string `json:"data"`
					} `json:"inlineData"`
				} `json:"parts"`
			} `json:"content"`
		} `json:"candidates"`
	}
	if err := json.Unmarshal(raw, &reply); err != nil {
		return nil, &llm.Error{Code: llm.CodeUpstream, Status: http.StatusBadGateway, Scope: llm.ScopeEndpoint, Message: "Gemini's image reply is not JSON"}
	}
	var data []imageData
	for _, candidate := range reply.Candidates {
		if candidate.Content == nil {
			continue
		}
		for _, part := range candidate.Content.Parts {
			if part.InlineData != nil && part.InlineData.Data != "" {
				data = append(data, imageData{B64JSON: part.InlineData.Data})
			}
		}
	}
	return data, nil
}
