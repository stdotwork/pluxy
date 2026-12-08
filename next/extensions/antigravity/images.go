package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/stdotwork/pluxy/next/bounded"
	"github.com/stdotwork/pluxy/next/format/geminigenerate"
	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/sdk"
	"github.com/stdotwork/pluxy/next/wirecase"
)

const maxImagesReply = 64 << 20

type imageEnvelope struct {
	Project     string            `json:"project"`
	RequestID   string            `json:"requestId"`
	Request     imageInnerRequest `json:"request"`
	Model       string            `json:"model"`
	UserAgent   string            `json:"userAgent"`
	RequestType string            `json:"requestType"`
}

type imageInnerRequest struct {
	Contents         []imageContent        `json:"contents"`
	GenerationConfig imageGenerationConfig `json:"generationConfig"`
}

type imageContent struct {
	Role  string      `json:"role"`
	Parts []imagePart `json:"parts"`
}

type imagePart struct {
	Text string `json:"text"`
}

type imageGenerationConfig struct {
	CandidateCount int         `json:"candidateCount"`
	ImageConfig    imageConfig `json:"imageConfig"`
}

type imageConfig struct {
	AspectRatio string `json:"aspectRatio"`
}

type imageData struct {
	B64JSON string `json:"b64_json"`
}

type imagesGenerationReply struct {
	Created int64       `json:"created"`
	Data    []imageData `json:"data"`
}

func endpoint(ctx context.Context, call sdk.Call, out *sdk.Stream) error {
	format := ""
	if call.Request.Native != nil {
		format = call.Request.Native.Format
	}
	if format != llm.FormatOpenAIImagesGenerations {
		return &llm.Error{
			Code:      llm.CodeUnsupported,
			Scope:     llm.ScopeCredential,
			Retryable: true,
			Message:   fmt.Sprintf("the Antigravity extension does not serve %q", format),
		}
	}
	s, c, data, err := signedInAccount(call)
	if err != nil {
		return err
	}
	meta := metaFor(call.Account.ID, data.ProjectID, s.BaseURL, call.Request.Model)
	if meta.Retired {
		return retiredModel(call.Request.Model, meta.ReplacedBy)
	}
	if !meta.Image {
		return &llm.Error{
			Code:      llm.CodeUnsupported,
			Status:    http.StatusBadRequest,
			Scope:     llm.ScopeCredential,
			Retryable: true,
			Message:   fmt.Sprintf("model %q does not support image generation", call.Request.Model),
		}
	}
	inner, err := readImagesRequest(call.Request)
	if err != nil {
		return err
	}
	env := imageEnvelope{
		Project:     data.ProjectID,
		RequestID:   fmt.Sprintf("image_gen/%d/%s/1", time.Now().UnixMilli(), newUUID()),
		Request:     inner,
		Model:       call.Request.Model,
		UserAgent:   "antigravity",
		RequestType: "image_gen",
	}
	body, err := json.Marshal(env)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(sdk.WithPayloadRoot(ctx, "request"), http.MethodPost, s.BaseURL+"/v1internal:generateContent", bytes.NewReader(body))
	if err != nil {
		return &llm.Error{Code: llm.CodeInvalidRequest, Message: "bad base_url: " + err.Error(), Scope: llm.ScopeCredential}
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+c.AccessToken)
	req.Header.Set("User-Agent", s.UserAgent)

	resp, err := client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return &llm.Error{Code: llm.CodeUnavailable, Message: "upstream unreachable: " + err.Error(), Scope: llm.ScopeEndpoint, Retryable: sdk.Retryable(err)}
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return upstreamError(resp, call.Request.Model)
	}
	if wirecase.IsEventStream(resp.Header.Get("Content-Type")) {
		return &llm.Error{Code: llm.CodeUpstream, Scope: llm.ScopeEndpoint, Message: "Antigravity streamed an image generation reply"}
	}
	raw, err := bounded.ReadAll(resp.Body, maxImagesReply)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if errors.Is(err, bounded.ErrTooLarge) {
			return &llm.Error{Code: llm.CodeUpstream, Scope: llm.ScopeEndpoint, Message: fmt.Sprintf("the upstream's reply is larger than %d MiB", maxImagesReply>>20)}
		}
		return &llm.Error{Code: llm.CodeUpstream, Scope: llm.ScopeEndpoint, Message: "reading upstream response: " + err.Error()}
	}
	unwrapped := unwrap(raw)
	events, err := geminigenerate.DecodeResponse(unwrapped)
	if err != nil {
		return err
	}
	var usage *llm.Usage
	var rawReason string
	for i := len(events) - 1; i >= 0; i-- {
		if events[i].Type == llm.EventFinish {
			usage = events[i].Usage
			if events[i].Finish != nil {
				rawReason = events[i].Finish.RawReason
			}
			break
		}
	}
	images, finishReason, finishMessage, err := extractImages(unwrapped)
	if err != nil {
		return err
	}
	if finishReason == "" {
		finishReason = rawReason
	}
	if len(images) == 0 {
		msg := "Antigravity returned no image"
		switch {
		case finishReason != "" && finishMessage != "":
			msg += fmt.Sprintf(" (finish reason %s: %s)", finishReason, finishMessage)
		case finishReason != "":
			msg += " (finish reason " + finishReason + ")"
		case finishMessage != "":
			msg += " (" + finishMessage + ")"
		}
		return &llm.Error{Code: llm.CodeUpstream, Status: http.StatusBadGateway, Scope: llm.ScopeRequest, Message: msg, Usage: usage}
	}
	reply, err := json.Marshal(imagesGenerationReply{Created: time.Now().Unix(), Data: images})
	if err != nil {
		return err
	}
	if err := out.StartBody(llm.FormatOpenAIImagesGenerations, "application/json"); err != nil {
		return err
	}
	if err := out.Body(string(reply)); err != nil {
		return err
	}
	return out.Finish(llm.Finish{Reason: llm.FinishStop}, usage)
}

func readImagesRequest(r llm.Request) (imageInnerRequest, error) {
	var out imageInnerRequest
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
		return out, badImageRequest("Antigravity image generation supports n=1; send separate requests for more images")
	}
	if string(body["stream"]) == "true" || r.Stream {
		return out, badImageRequest("Antigravity image generation does not support streaming")
	}
	if raw, ok := body["response_format"]; ok && string(raw) != "null" {
		var rf string
		if err := json.Unmarshal(raw, &rf); err != nil {
			return out, badImageRequest("response_format must be a string")
		}
		rf = strings.TrimSpace(rf)
		if rf != "" && rf != "b64_json" {
			return out, badImageRequest("Antigravity image generation only supports response_format b64_json")
		}
	}
	var size string
	if raw, ok := body["size"]; ok && string(raw) != "null" {
		if err := json.Unmarshal(raw, &size); err != nil {
			return out, badImageRequest("size must be a string")
		}
	}
	ratio, err := imageAspectRatio(size)
	if err != nil {
		return out, err
	}
	if ratio == "" {
		ratio = "1:1"
	}
	out.Contents = []imageContent{{Role: "user", Parts: []imagePart{{Text: prompt}}}}
	out.GenerationConfig = imageGenerationConfig{
		CandidateCount: 1,
		ImageConfig:    imageConfig{AspectRatio: ratio},
	}
	return out, nil
}

func badImageRequest(message string) *llm.Error {
	return &llm.Error{Code: llm.CodeInvalidRequest, Status: http.StatusBadRequest, Scope: llm.ScopeRequest, Message: message}
}

func imageAspectRatio(size string) (string, error) {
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

func extractImages(raw []byte) ([]imageData, string, string, error) {
	var reply struct {
		Candidates []struct {
			Content *struct {
				Parts []struct {
					Thought    bool `json:"thought"`
					InlineData *struct {
						Data string `json:"data"`
					} `json:"inlineData"`
				} `json:"parts"`
			} `json:"content"`
			FinishReason  string `json:"finishReason"`
			FinishMessage string `json:"finishMessage"`
		} `json:"candidates"`
	}
	if err := json.Unmarshal(raw, &reply); err != nil {
		return nil, "", "", &llm.Error{Code: llm.CodeUpstream, Status: http.StatusBadGateway, Scope: llm.ScopeEndpoint, Message: "Antigravity's image reply is not JSON"}
	}
	var data []imageData
	var finishReason, finishMessage string
	for _, candidate := range reply.Candidates {
		if finishReason == "" && candidate.FinishReason != "" {
			finishReason = candidate.FinishReason
		}
		if finishMessage == "" && candidate.FinishMessage != "" {
			finishMessage = candidate.FinishMessage
		}
		if candidate.Content == nil {
			continue
		}
		for _, part := range candidate.Content.Parts {
			if part.Thought {
				continue
			}
			if part.InlineData != nil && part.InlineData.Data != "" {
				data = append(data, imageData{B64JSON: part.InlineData.Data})
			}
		}
	}
	return data, finishReason, finishMessage, nil
}
