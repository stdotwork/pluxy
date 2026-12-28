package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"strings"
	"unicode/utf8"

	"github.com/stdotwork/pluxy/sdk"
	"github.com/stdotwork/pluxy/sdk/llm"
)

const (
	defaultSpeechVoice      = "eve"
	defaultSpeechSampleRate = 24000
	maxSpeechRunes          = 60000
)

var openAISpeechVoices = map[string]string{
	"alloy":   "ara",
	"ash":     "orion",
	"ballad":  "luna",
	"coral":   "celeste",
	"echo":    "rex",
	"fable":   "sal",
	"onyx":    "leo",
	"nova":    "eve",
	"sage":    "iris",
	"shimmer": "aurora",
	"verse":   "lumen",
}

var speechContentTypes = map[string]string{
	"mp3":   "audio/mpeg",
	"wav":   "audio/wav",
	"pcm":   "audio/pcm",
	"mulaw": "audio/basic",
	"alaw":  "audio/alaw",
}

type xaiOutputFormat struct {
	Codec      string `json:"codec"`
	SampleRate int    `json:"sample_rate,omitempty"`
	BitRate    int    `json:"bit_rate,omitempty"`
}

type xaiSpeechRequest struct {
	Text         string           `json:"text"`
	VoiceID      string           `json:"voice_id"`
	Language     string           `json:"language"`
	Speed        float64          `json:"speed,omitempty"`
	OutputFormat *xaiOutputFormat `json:"output_format,omitempty"`
}

func speech(ctx context.Context, call sdk.Call, out *sdk.Stream) error {
	xreq, codec, err := buildSpeechRequest(call.Request)
	if err != nil {
		return err
	}
	body, err := json.Marshal(xreq)
	if err != nil {
		return err
	}
	hreq, err := officialRequest(ctx, call, "/tts", body, "application/json", "*/*")
	if err != nil {
		return err
	}
	resp, err := sendEndpointRequest(ctx, hreq, call.Request.Model)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	contentType := resp.Header.Get("Content-Type")
	if speechContentTypeNeedsDefault(contentType) {
		contentType = speechContentTypes[codec]
	}
	if err := out.StartBody(llm.FormatOpenAIAudioSpeech, contentType); err != nil {
		return err
	}
	bw := out.BodyWriter()
	enc := base64.NewEncoder(base64.StdEncoding, bw)
	n, err := io.Copy(enc, io.LimitReader(resp.Body, llm.MaxNonStreamedReplyBytes))
	tooLarge := false
	if err == nil && n == llm.MaxNonStreamedReplyBytes {
		extra, _ := io.ReadFull(resp.Body, make([]byte, 1))
		tooLarge = extra > 0
	}
	if err != nil || tooLarge {
		_ = enc.Close()
		_ = bw.Close()
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if tooLarge {
			return &llm.Error{Code: llm.CodeUpstream, Scope: llm.ScopeEndpoint, Message: fmt.Sprintf("the upstream's speech reply is larger than %d MiB", llm.MaxNonStreamedReplyBytes>>20)}
		}
		return &llm.Error{Code: llm.CodeUpstream, Scope: llm.ScopeEndpoint, Message: "reading upstream response: " + err.Error()}
	}
	if err := enc.Close(); err != nil {
		return err
	}
	if err := bw.Close(); err != nil {
		return err
	}
	return out.Finish(llm.Finish{Reason: llm.FinishStop}, nil)
}

func speechContentTypeNeedsDefault(contentType string) bool {
	mediaType, _, _ := strings.Cut(contentType, ";")
	switch strings.ToLower(strings.TrimSpace(mediaType)) {
	case "", "application/json", "application/octet-stream", "text/plain", "text/event-stream":
		return true
	}
	return false
}

func buildSpeechRequest(r llm.Request) (xaiSpeechRequest, string, error) {
	var fields map[string]json.RawMessage
	if json.Unmarshal(r.Native.Body, &fields) != nil || fields == nil {
		return xaiSpeechRequest{}, "", badRequest("the request body is not a JSON object")
	}
	if r.Stream || string(fields["stream"]) == "true" || strings.EqualFold(stringField(fields["stream_format"]), "sse") {
		return xaiSpeechRequest{}, "", unsupportedEndpoint("streaming is not supported for /audio/speech")
	}
	text := strings.TrimSpace(stringField(fields["input"]))
	if text == "" {
		text = strings.TrimSpace(stringField(fields["text"]))
	}
	if text == "" {
		return xaiSpeechRequest{}, "", badRequest("input is required")
	}
	if utf8.RuneCountInString(text) > maxSpeechRunes {
		return xaiSpeechRequest{}, "", badRequest("input is longer than 60000 characters")
	}
	voice := speechVoice(fields["voice"])
	if voice == "" {
		voice = speechVoice(fields["voice_id"])
	}
	req := xaiSpeechRequest{Text: text, VoiceID: mapSpeechVoice(voice), Language: strings.TrimSpace(stringField(fields["language"]))}
	if req.Language == "" {
		req.Language = "auto"
	}
	if speed, ok := numberField(fields["speed"]); ok && speed > 0 {
		req.Speed = speed
	}
	format, err := speechOutputFormat(fields)
	if err != nil {
		return xaiSpeechRequest{}, "", err
	}
	if format.Codec != "mp3" || format.SampleRate != 0 || format.BitRate != 0 {
		req.OutputFormat = &format
	}
	return req, format.Codec, nil
}

func speechVoice(raw json.RawMessage) string {
	if s := strings.TrimSpace(stringField(raw)); s != "" {
		return s
	}
	var obj struct {
		ID string `json:"id"`
	}
	if json.Unmarshal(raw, &obj) == nil {
		return strings.TrimSpace(obj.ID)
	}
	return ""
}

func mapSpeechVoice(voice string) string {
	voice = strings.ToLower(strings.TrimSpace(voice))
	if voice == "" {
		return defaultSpeechVoice
	}
	if mapped, ok := openAISpeechVoices[voice]; ok {
		return mapped
	}
	return voice
}

func speechOutputFormat(fields map[string]json.RawMessage) (xaiOutputFormat, error) {
	var native xaiOutputFormat
	if raw := fields["output_format"]; len(raw) > 0 && string(raw) != "null" {
		if json.Unmarshal(raw, &native) != nil {
			return xaiOutputFormat{}, badRequest("output_format must be an object")
		}
	}
	codec := strings.ToLower(strings.TrimSpace(stringField(fields["response_format"])))
	if codec == "" {
		codec = strings.ToLower(strings.TrimSpace(native.Codec))
	}
	format := xaiOutputFormat{Codec: codec, SampleRate: native.SampleRate, BitRate: native.BitRate}
	switch codec {
	case "", "mp3":
		format.Codec = "mp3"
	case "wav", "pcm":
		if format.SampleRate <= 0 {
			format.SampleRate = defaultSpeechSampleRate
		}
	case "mulaw", "alaw":
	default:
		return xaiOutputFormat{}, unsupportedEndpoint("response_format must be mp3, wav, pcm, mulaw or alaw")
	}
	if format.Codec != "mp3" {
		format.BitRate = 0
	}
	return format, nil
}

func transcription(ctx context.Context, call sdk.Call, out *sdk.Stream) error {
	form, responseFormat, err := buildTranscriptionRequest(call.Request)
	if err != nil {
		return err
	}
	hreq, err := officialRequest(ctx, call, "/stt", form.body, form.contentType, "application/json")
	if err != nil {
		return err
	}
	resp, err := sendEndpointRequest(ctx, hreq, call.Request.Model)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	raw, err := sdk.ReadReply(ctx, resp)
	if err != nil {
		return err
	}
	var reply *struct {
		Text     string  `json:"text"`
		Language string  `json:"language"`
		Duration float64 `json:"duration"`
		Words    []struct {
			Text  string  `json:"text"`
			Start float64 `json:"start"`
			End   float64 `json:"end"`
		} `json:"words"`
	}
	if json.Unmarshal(raw, &reply) != nil || reply == nil {
		return &llm.Error{Code: llm.CodeUpstream, Status: http.StatusBadGateway, Scope: llm.ScopeEndpoint, Message: "the upstream transcription reply is not a JSON object"}
	}
	contentType, encoded := "application/json", []byte(nil)
	switch responseFormat {
	case "text":
		contentType, encoded = "text/plain; charset=utf-8", []byte(reply.Text)
	case "verbose_json":
		type word struct {
			Word  string  `json:"word"`
			Start float64 `json:"start"`
			End   float64 `json:"end"`
		}
		verbose := struct {
			Task     string  `json:"task"`
			Language string  `json:"language"`
			Duration float64 `json:"duration"`
			Text     string  `json:"text"`
			Words    []word  `json:"words,omitempty"`
		}{Task: "transcribe", Language: reply.Language, Duration: reply.Duration, Text: reply.Text}
		for _, w := range reply.Words {
			verbose.Words = append(verbose.Words, word{Word: w.Text, Start: w.Start, End: w.End})
		}
		encoded, err = json.Marshal(verbose)
	default:
		encoded, err = json.Marshal(struct {
			Text string `json:"text"`
		}{reply.Text})
	}
	if err != nil {
		return err
	}
	if err := out.StartBody(llm.FormatOpenAIAudioTranscriptions, contentType); err != nil {
		return err
	}
	if err := out.Body(string(encoded)); err != nil {
		return err
	}
	return out.Finish(llm.Finish{Reason: llm.FinishStop}, nil)
}

type transcriptionForm struct {
	body        []byte
	contentType string
}

func buildTranscriptionRequest(r llm.Request) (transcriptionForm, string, error) {
	var fields map[string]json.RawMessage
	if json.Unmarshal(r.Native.Body, &fields) != nil || fields == nil {
		return transcriptionForm{}, "", badRequest("the request body is not a JSON object")
	}
	if r.Stream || string(fields["stream"]) == "true" {
		return transcriptionForm{}, "", unsupportedEndpoint("streaming is not supported for /audio/transcriptions")
	}
	responseFormat := strings.ToLower(strings.TrimSpace(stringField(fields["response_format"])))
	switch responseFormat {
	case "":
		responseFormat = "json"
	case "json", "text", "verbose_json":
	default:
		return transcriptionForm{}, "", unsupportedEndpoint("response_format must be json, text or verbose_json, not " + responseFormat)
	}
	for _, name := range []string{"include", "known_speaker_names", "known_speaker_references", "chunking_strategy"} {
		for _, key := range []string{name, name + "[]"} {
			if raw := fields[key]; len(raw) > 0 && string(raw) != "null" && string(raw) != `""` && string(raw) != "[]" {
				return transcriptionForm{}, "", unsupportedEndpoint(name + " is not supported for /audio/transcriptions")
			}
		}
	}
	var file struct {
		Filename    string `json:"filename"`
		ContentType string `json:"content_type"`
		Data        string `json:"data"`
	}
	if json.Unmarshal(fields["file"], &file) != nil || file.Data == "" {
		return transcriptionForm{}, "", badRequest("file is required")
	}
	data, err := base64.StdEncoding.DecodeString(file.Data)
	if err != nil {
		return transcriptionForm{}, "", badRequest("file is not base64")
	}

	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	for _, field := range []struct{ name, value string }{
		{"model", r.Model},
		{"language", strings.TrimSpace(stringField(fields["language"]))},
	} {
		if field.value == "" {
			continue
		}
		if err := mw.WriteField(field.name, field.value); err != nil {
			return transcriptionForm{}, "", &llm.Error{Code: llm.CodeInternal, Message: "building the transcription request: " + err.Error()}
		}
	}
	header := make(textproto.MIMEHeader)
	disposition := mime.FormatMediaType("form-data", map[string]string{"name": "file", "filename": file.Filename})
	if disposition == "" {
		return transcriptionForm{}, "", badRequest("file name is invalid")
	}
	header.Set("Content-Disposition", disposition)
	if file.ContentType != "" {
		header.Set("Content-Type", file.ContentType)
	}
	part, err := mw.CreatePart(header)
	if err == nil {
		_, err = part.Write(data)
	}
	if err == nil {
		err = mw.Close()
	}
	if err != nil {
		return transcriptionForm{}, "", &llm.Error{Code: llm.CodeInternal, Message: "building the transcription request: " + err.Error()}
	}
	return transcriptionForm{body: buf.Bytes(), contentType: mw.FormDataContentType()}, responseFormat, nil
}
