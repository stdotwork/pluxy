package server

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/internal/route"
	"github.com/stdotwork/pluxy/next/internal/usage"
	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
)

func TestAudioEndpoints(t *testing.T) {
	h, _, seen := endpointHandler(t, func(_ string, req llm.Request) []llm.Event {
		if req.Native.Format == llm.FormatOpenAIAudioSpeech {
			encoded := base64.StdEncoding.EncodeToString([]byte("ID3\x00\xff"))
			evs := bodyReply("audio/mpeg", encoded[:5], encoded[5:6], encoded[6:])
			evs[0].Response.Format = req.Native.Format
			return evs
		}
		evs := bodyReply("application/json", `{"text":"hello"}`)
		evs[0].Response.Format = req.Native.Format
		return evs
	})

	const file = "RIFF\x00\xffWAVE"
	b := "--x\r\nContent-Disposition: form-data; name=\"model\"\r\n\r\nwhisper-1\r\n" +
		"--x\r\nContent-Disposition: form-data; name=\"response_format\"\r\n\r\nverbose_json\r\n" +
		"--x\r\nContent-Disposition: form-data; name=\"timestamp_granularities[]\"\r\n\r\nword\r\n" +
		"--x\r\nContent-Disposition: form-data; name=\"timestamp_granularities[]\"\r\n\r\nsegment\r\n" +
		"--x\r\nContent-Disposition: form-data; name=\"file\"; filename=\"sample.wav\"\r\nContent-Type: audio/wav\r\n\r\n" + file + "\r\n--x--\r\n"
	w := postEndpoint(h, "/v1/audio/transcriptions", b, map[string]string{"Content-Type": "multipart/form-data; boundary=x"})
	if w.Code != http.StatusOK || w.Header().Get("Content-Type") != "application/json" || w.Body.String() != `{"text":"hello"}` {
		t.Fatalf("transcription: got %d %q %s", w.Code, w.Header().Get("Content-Type"), w.Body)
	}
	req := (*seen)[0]
	if req.Model != "whisper-1" || req.Native.Format != llm.FormatOpenAIAudioTranscriptions {
		t.Fatalf("transcription request = %+v", req)
	}
	var form struct {
		Model       string   `json:"model"`
		Format      string   `json:"response_format"`
		Granularity []string `json:"timestamp_granularities[]"`
		File        struct {
			Filename    string `json:"filename"`
			ContentType string `json:"content_type"`
			Data        string `json:"data"`
		} `json:"file"`
	}
	if err := json.Unmarshal(req.Native.Body, &form); err != nil {
		t.Fatal(err)
	}
	data, _ := base64.StdEncoding.DecodeString(form.File.Data)
	if form.Model != "whisper-1" || form.Format != "verbose_json" || strings.Join(form.Granularity, ",") != "word,segment" ||
		form.File.Filename != "sample.wav" || form.File.ContentType != "audio/wav" || !bytes.Equal(data, []byte(file)) {
		t.Fatalf("transcription form = %+v, file bytes %q", form, data)
	}

	w = postEndpoint(h, "/v1/audio/speech", `{"model":"tts-1","input":"hi","voice":"alloy"}`, nil)
	if w.Code != http.StatusOK || w.Header().Get("Content-Type") != "audio/mpeg" || w.Body.String() != "ID3\x00\xff" {
		t.Fatalf("speech: got %d %q %q", w.Code, w.Header().Get("Content-Type"), w.Body)
	}
	if got := (*seen)[1].Native.Format; got != llm.FormatOpenAIAudioSpeech {
		t.Fatalf("speech format = %q", got)
	}
}

func TestAudioTranscriptionNeedsFile(t *testing.T) {
	h, accounts, _ := endpointHandler(t, func(string, llm.Request) []llm.Event { return nil })
	b := "--x\r\nContent-Disposition: form-data; name=\"model\"\r\n\r\nwhisper-1\r\n--x--\r\n"
	w := postEndpoint(h, "/v1/audio/transcriptions", b, map[string]string{"Content-Type": "multipart/form-data; boundary=x"})
	if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "file is required") || len(*accounts) != 0 {
		t.Fatalf("got %d %s after %v", w.Code, w.Body, *accounts)
	}
}

func TestAudioSpeechEndingInsideABase64GroupFails(t *testing.T) {
	encoded := base64.StdEncoding.EncodeToString([]byte("ID3\x00\xff"))
	ep := func(_ context.Context, _ string, _ protocol.Account, req llm.Request) route.Stream {
		evs := bodyReply("audio/mpeg", encoded[:5], encoded[5:len(encoded)-1])
		evs[0].Response.Format = req.Native.Format
		return &events{evs: evs}
	}
	gen := func(context.Context, string, protocol.Account, llm.Request) route.Stream {
		t.Error("an endpoint request went to generate")
		return &events{evs: []llm.Event{{Type: llm.EventError, Error: &llm.Error{Code: llm.CodeInternal}}}}
	}
	router, err := route.New(route.Config{}, []route.Account{{ID: "a"}}, gen, nil)
	if err != nil {
		t.Fatal(err)
	}
	store, err := usage.Open(usage.Options{Dir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	h := NewHandler(fixedSource{&Generation{Config: &Config{ClientKeys: []string{"k"}}, Router: router, Attempt: gen, Endpoint: ep, Usage: store}}, nil)

	w := postEndpoint(h, "/v1/audio/speech", `{"model":"tts-1","input":"hi","voice":"alloy"}`, nil)
	if w.Code != http.StatusOK || w.Body.String() != "ID3" {
		t.Fatalf("speech: got %d %q, want 200 with the whole groups only", w.Code, w.Body)
	}
	evs := store.Events(usage.Filter{}, 0, 10).Events
	if len(evs) != 1 || !evs[0].Failed || evs[0].ErrorCode != llm.CodeExtensionProtocol {
		t.Fatalf("usage events = %+v, want one failed with %s", evs, llm.CodeExtensionProtocol)
	}
}
