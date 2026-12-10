package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
	"github.com/stdotwork/pluxy/next/sdk"
)

type bodyRecorder struct {
	format      string
	contentType string
	reply       llm.EndpointReply
	body        strings.Builder
	finished    bool
	usage       *llm.Usage
}

func (r *bodyRecorder) StartBody(format, contentType string) error {
	return r.StartReply(format, llm.EndpointReply{ContentType: contentType})
}

func (r *bodyRecorder) StartReply(format string, reply llm.EndpointReply) error {
	r.format, r.contentType, r.reply = format, reply.ContentType, reply
	return nil
}

func (r *bodyRecorder) Body(chunk string) error {
	r.body.WriteString(chunk)
	return nil
}

func (r *bodyRecorder) Finish(_ llm.Finish, usage *llm.Usage) error {
	r.finished, r.usage = true, usage
	return nil
}

func (r *bodyRecorder) BodyWriter() io.WriteCloser { return recorderWriter{r} }

type recorderWriter struct{ r *bodyRecorder }

func (w recorderWriter) Write(p []byte) (int, error) { return len(p), w.r.Body(string(p)) }
func (recorderWriter) Close() error                  { return nil }

func usageCall(format, model, body, upstream string) sdk.Call {
	return sdk.Call{
		Account: protocol.Account{
			ID:         "compat-usage",
			Settings:   json.RawMessage(`{"base_url":"` + upstream + `/v1"}`),
			Credential: &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: "sk-test"},
		},
		Request: llm.Request{Model: model, Native: &llm.Native{Format: format, Body: json.RawMessage(body)}},
	}
}

func i64(v int64) *int64 { return &v }

func TestEndpointRepliesFinishWithTheirUsage(t *testing.T) {
	const tokens = `{"type":"tokens","input_tokens":14,"input_token_details":{"text_tokens":10,"audio_tokens":4},"output_tokens":31,"total_tokens":45}`
	cases := []struct {
		name        string
		format      string
		body        string
		contentType string
		reply       string
		run         func(context.Context, sdk.Call, bodyOut) error
		input       *int64
		output      *int64
	}{
		{
			name: "embeddings", format: llm.FormatOpenAIEmbeddings, body: `{"model":"m","input":"hi"}`,
			contentType: "application/json", run: embeddingsTo, input: i64(8),
			reply: `{"object":"list","data":[{"object":"embedding","index":0,"embedding":[0.1]}],"model":"m","usage":{"prompt_tokens":8,"total_tokens":8}}`,
		},
		{
			name: "image generation", format: llm.FormatOpenAIImagesGenerations, body: `{"model":"gpt-image-1","prompt":"a cat"}`,
			contentType: "application/json", run: imagesTo, input: i64(50), output: i64(1056),
			reply: `{"created":1,"data":[{"b64_json":"AAAA"}],"usage":{"total_tokens":1106,"input_tokens":50,"output_tokens":1056,"input_tokens_details":{"text_tokens":10,"image_tokens":40}}}`,
		},
		{
			name: "image generation stream", format: llm.FormatOpenAIImagesGenerations, body: `{"model":"gpt-image-1","prompt":"a cat","stream":true}`,
			contentType: "text/event-stream", run: imagesTo, input: i64(50), output: i64(50),
			reply: "event: image_generation.partial_image\ndata: {\"type\":\"image_generation.partial_image\",\"partial_image_index\":0,\"b64_json\":\"AA\"}\n\n" +
				"event: image_generation.completed\r\ndata: {\"type\":\"image_generation.completed\",\"b64_json\":\"AAAA\",\"usage\":{\"total_tokens\":100,\"input_tokens\":50,\"output_tokens\":50,\"input_tokens_details\":{\"text_tokens\":10,\"image_tokens\":40}}}\r\n\r\n",
		},
		{
			name: "transcription stream framed by bare CR", format: llm.FormatOpenAIAudioTranscriptions, body: `{"model":"gpt-4o-transcribe","stream":true,"file":{"filename":"a.wav","data":"AAAA"}}`,
			contentType: "text/event-stream", run: audioTo, input: i64(3), output: i64(4),
			reply: "data: {\"type\":\"transcript.text.done\",\"usage\":{\"input_tokens\":3,\"output_tokens\":4}}\rdata: {\"type\":\"done\"}\r\r",
		},
		{
			name: "transcription by tokens", format: llm.FormatOpenAIAudioTranscriptions, body: `{"model":"gpt-4o-transcribe","file":{"filename":"a.wav","data":"AAAA"}}`,
			contentType: "application/json", run: audioTo, input: i64(14), output: i64(31),
			reply: `{"text":"hello","usage":` + tokens + `}`,
		},
		{
			name: "transcription stream", format: llm.FormatOpenAIAudioTranscriptions, body: `{"model":"gpt-4o-transcribe","stream":true,"file":{"filename":"a.wav","data":"AAAA"}}`,
			contentType: "text/event-stream", run: audioTo, input: i64(14), output: i64(31),
			reply: "data: {\"type\":\"transcript.text.delta\",\"delta\":\"he\"}\n\ndata: {\"type\":\"transcript.text.done\",\"text\":\"hello\",\"usage\":" + tokens + "}\n\n",
		},
		{
			name: "speech stream", format: llm.FormatOpenAIAudioSpeech, body: `{"model":"gpt-4o-mini-tts","input":"hi","stream_format":"sse"}`,
			contentType: "text/event-stream", run: audioTo, input: i64(14), output: i64(101),
			reply: "data: {\"type\":\"speech.audio.delta\",\"audio\":\"AA\"}\n\ndata: {\"type\":\"speech.audio.done\",\"usage\":{\"input_tokens\":14,\"output_tokens\":101,\"total_tokens\":115}}\n\n",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			srv, _ := newCompactUpstream(t, func(w http.ResponseWriter, _ *http.Request, _ []byte) {
				w.Header().Set("Content-Type", c.contentType)
				_, _ = io.WriteString(w, c.reply)
			})
			out := &bodyRecorder{}
			if err := c.run(context.Background(), usageCall(c.format, "m", c.body, srv.URL), out); err != nil {
				t.Fatal(err)
			}
			if got := out.body.String(); got != c.reply {
				t.Errorf("client body = %q, want the upstream's %q", got, c.reply)
			}
			if !out.finished || out.usage == nil {
				t.Fatalf("finished = %v, usage = %+v; want a finish with usage", out.finished, out.usage)
			}
			if !equalCount(out.usage.InputTokens, c.input) || !equalCount(out.usage.OutputTokens, c.output) {
				t.Errorf("usage = %s, want input %v output %v", mustJSON(out.usage), deref(c.input), deref(c.output))
			}
			if len(out.usage.Raw) == 0 {
				t.Error("usage has no raw")
			}
		})
	}
}

func TestEndpointRepliesWithoutUsageFinishWithNone(t *testing.T) {
	cases := []struct {
		name        string
		format      string
		body        string
		contentType string
		reply       string
		run         func(context.Context, sdk.Call, bodyOut) error
	}{
		{"embeddings without usage", llm.FormatOpenAIEmbeddings, `{"model":"m","input":"hi"}`, "application/json", `{"object":"list","data":[]}`, embeddingsTo},
		{"embeddings that are not JSON", llm.FormatOpenAIEmbeddings, `{"model":"m","input":"hi"}`, "application/json", `not json`, embeddingsTo},
		{"image without usage", llm.FormatOpenAIImagesGenerations, `{"model":"dall-e-3","prompt":"a cat"}`, "application/json", `{"created":1,"data":[{"url":"https://x"}]}`, imagesTo},
		{"image with a null usage", llm.FormatOpenAIImagesGenerations, `{"model":"m","prompt":"a cat"}`, "application/json", `{"created":1,"data":[],"usage":null}`, imagesTo},
		{"transcription billed by duration", llm.FormatOpenAIAudioTranscriptions, `{"model":"whisper-1","file":{"filename":"a.wav","data":"AAAA"}}`, "application/json", `{"text":"hi","usage":{"type":"duration","seconds":12}}`, audioTo},
		{"transcription as text", llm.FormatOpenAIAudioTranscriptions, `{"model":"whisper-1","file":{"filename":"a.wav","data":"AAAA"}}`, "text/plain", `hello "usage": {"input_tokens": 3}`, audioTo},
		{"speech audio", llm.FormatOpenAIAudioSpeech, `{"model":"tts-1","input":"hi"}`, "audio/mpeg", `ID3 "usage":{"input_tokens":3,"output_tokens":4}`, audioTo},
		{"embeddings with negative counts", llm.FormatOpenAIEmbeddings, `{"model":"m","input":"hi"}`, "application/json", `{"object":"list","data":[],"usage":{"prompt_tokens":-5,"output_tokens":-2}}`, embeddingsTo},
		{"embeddings with one negative count", llm.FormatOpenAIEmbeddings, `{"model":"m","input":"hi"}`, "application/json", `{"object":"list","data":[],"usage":{"prompt_tokens":5,"output_tokens":-2}}`, embeddingsTo},
		{"image whose counts overflow", llm.FormatOpenAIImagesGenerations, `{"model":"m","prompt":"a cat"}`, "application/json", `{"created":1,"data":[],"usage":{"input_tokens":9223372036854775807,"output_tokens":1}}`, imagesTo},
		{"stream without usage", llm.FormatOpenAIImagesGenerations, `{"model":"m","prompt":"a","stream":true}`, "text/event-stream", "data: {\"type\":\"image_generation.partial_image\"}\n\n", imagesTo},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			srv, _ := newCompactUpstream(t, func(w http.ResponseWriter, _ *http.Request, _ []byte) {
				w.Header().Set("Content-Type", c.contentType)
				_, _ = io.WriteString(w, c.reply)
			})
			out := &bodyRecorder{}
			if err := c.run(context.Background(), usageCall(c.format, "m", c.body, srv.URL), out); err != nil {
				t.Fatal(err)
			}
			if !out.finished || out.usage != nil {
				t.Errorf("finished = %v, usage = %+v; want a finish with no usage", out.finished, out.usage)
			}
			if c.format != llm.FormatOpenAIAudioSpeech && out.body.String() != c.reply {
				t.Errorf("client body = %q, want the upstream's %q", out.body.String(), c.reply)
			}
		})
	}
}

func TestLargeEndpointReplyIsRelayedWholeWithBoundedUsageParsing(t *testing.T) {
	old := maxUsageBody
	maxUsageBody = 64 << 10
	t.Cleanup(func() { maxUsageBody = old })

	pad := strings.Repeat("A", 1<<20)
	reply := `{"created":1,"data":[{"b64_json":"` + pad + `"}],"usage":{"input_tokens":5,"output_tokens":6}}`
	srv, _ := newCompactUpstream(t, func(w http.ResponseWriter, _ *http.Request, _ []byte) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, reply)
	})
	out := &bodyRecorder{}
	call := usageCall(llm.FormatOpenAIImagesGenerations, "m", `{"model":"gpt-image-1","prompt":"a"}`, srv.URL)
	if err := imagesTo(context.Background(), call, out); err != nil {
		t.Fatal(err)
	}
	if out.body.String() != reply {
		t.Errorf("client body is %d bytes, want the upstream's %d unchanged", out.body.Len(), len(reply))
	}
	if !out.finished || out.usage != nil {
		t.Errorf("finished = %v, usage = %+v; want a finish with no usage for a reply past the limit", out.finished, out.usage)
	}

	tap := newUsageTap(false)
	for range 64 {
		if _, err := tap.Write([]byte(pad[:1<<14])); err != nil {
			t.Fatal(err)
		}
		if len(tap.buf) > maxUsageBody {
			t.Fatalf("tap holds %d bytes, over its %d limit", len(tap.buf), maxUsageBody)
		}
	}

	stream := newUsageTap(true)
	line := "data: " + pad + "\n"
	for range 3 {
		if _, err := stream.Write([]byte(line)); err != nil {
			t.Fatal(err)
		}
		if len(stream.buf) > maxUsageBody {
			t.Fatalf("stream tap holds %d bytes, over its %d limit", len(stream.buf), maxUsageBody)
		}
	}
	if _, err := stream.Write([]byte("data: {\"usage\":{\"input_tokens\":1,\"output_tokens\":2}}\n")); err != nil {
		t.Fatal(err)
	}
	if u := stream.Usage(); u == nil || !equalCount(u.InputTokens, i64(1)) || !equalCount(u.OutputTokens, i64(2)) {
		t.Errorf("usage after oversized lines = %+v, want the later event's 1 and 2", u)
	}
}

func TestUsageTapSplitsSSELinesOnAnyLineEnd(t *testing.T) {
	const event = `data: {"usage":{"input_tokens":3,"output_tokens":4}}`
	cases := []struct {
		name   string
		chunks []string
	}{
		{"LF", []string{event + "\n\n"}},
		{"CRLF", []string{event + "\r\n\r\n"}},
		{"CRLF split between writes", []string{event + "\r", "\ndata: {\"type\":\"done\"}\r\n"}},
		{"bare CR", []string{event + "\rdata: {\"type\":\"done\"}\r"}},
		{"bare CR split between writes", []string{event + "\r", "data: {\"type\":\"done\"}\r"}},
		{"event split mid-line", []string{event[:20], event[20:] + "\r\n"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			tap := newUsageTap(true)
			for _, chunk := range c.chunks {
				if _, err := tap.Write([]byte(chunk)); err != nil {
					t.Fatal(err)
				}
			}
			u := tap.Usage()
			if u == nil || !equalCount(u.InputTokens, i64(3)) || !equalCount(u.OutputTokens, i64(4)) {
				t.Errorf("usage = %s, want input 3 output 4", mustJSON(u))
			}
		})
	}
}

func equalCount(a, b *int64) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

func deref(p *int64) any {
	if p == nil {
		return nil
	}
	return *p
}

func mustJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}
