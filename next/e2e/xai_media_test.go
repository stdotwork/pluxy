package e2e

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
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/next/extensions/xai/xaitest"
	"github.com/stdotwork/pluxy/next/wirecase"
)

func xaiMediaPost(t *testing.T, base, path, contentType string, body []byte) (int, http.Header, []byte) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+path, bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+clientKey)
	req.Header.Set("Content-Type", contentType)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	reply, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp.StatusCode, resp.Header, reply
}

func xaiFormFile(t *testing.T, w *multipart.Writer, field, filename, contentType string, data []byte) {
	t.Helper()
	h := make(textproto.MIMEHeader)
	h.Set("Content-Disposition", fmt.Sprintf(`form-data; name="%s"; filename="%s"`, field, filename))
	h.Set("Content-Type", contentType)
	part, err := w.CreatePart(h)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := part.Write(data); err != nil {
		t.Fatal(err)
	}
}

func TestXAIMediaEndpoints(t *testing.T) {
	t.Parallel()
	srv := xaitest.New(t)
	key := srv.Key()
	base := runCore(t, map[string]any{
		"listen":         "127.0.0.1:0",
		"client_keys":    []string{clientKey},
		"management_key": managementKeyHash,
		"extension": map[string]any{
			"manifest": filepath.Join(binDir, "xai", "pluxy-extension.json"),
			"accounts": []any{map[string]any{
				"id":         "xai-media",
				"models":     []string{"grok-imagine-image", "grok-tts", "grok-voice-transcribe-2.0"},
				"settings":   map[string]any{"base_url": srv.URL + "/v1"},
				"credential": map[string]any{"kind": "api_key", "api_key": key},
			}},
		},
	})
	last := func() xaitest.Request {
		t.Helper()
		reqs := srv.Requests()
		if len(reqs) == 0 {
			t.Fatal("the upstream got no request")
		}
		return reqs[len(reqs)-1]
	}

	t.Run("image generation", func(t *testing.T) {
		status, header, reply := xaiMediaPost(t, base, "/v1/images/generations", "application/json",
			[]byte(`{"model":"grok-imagine-image","prompt":"a cat","size":"1792x1024","response_format":"b64_json"}`))
		if status != http.StatusOK || !strings.HasPrefix(header.Get("Content-Type"), "application/json") {
			t.Fatalf("status %d %s: %s", status, header.Get("Content-Type"), reply)
		}
		var got struct {
			Data []struct {
				B64JSON string `json:"b64_json"`
			} `json:"data"`
		}
		if err := json.Unmarshal(reply, &got); err != nil || len(got.Data) != 1 || got.Data[0].B64JSON != xaitest.ImageB64 {
			t.Fatalf("reply %s: %v", reply, err)
		}
		up := last()
		if up.Path != "/v1/images/generations" || up.Header.Get("Authorization") != "Bearer "+key {
			t.Errorf("upstream request = %s, %v", up.Path, up.Header)
		}
		var sent map[string]any
		if err := json.Unmarshal(up.Body, &sent); err != nil || sent["aspect_ratio"] != "16:9" || sent["resolution"] != "1k" || sent["model"] != "grok-imagine-image" {
			t.Errorf("upstream body = %s", up.Body)
		}
	})

	t.Run("image edit upload", func(t *testing.T) {
		var form bytes.Buffer
		w := multipart.NewWriter(&form)
		for k, v := range map[string]string{"model": "grok-imagine-image", "prompt": "make it night", "size": "1024x1536", "n": "1"} {
			if err := w.WriteField(k, v); err != nil {
				t.Fatal(err)
			}
		}
		xaiFormFile(t, w, "image", "in.png", "image/png", []byte("png-bytes"))
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
		status, _, reply := xaiMediaPost(t, base, "/v1/images/edits", w.FormDataContentType(), form.Bytes())
		if status != http.StatusOK {
			t.Fatalf("status %d: %s", status, reply)
		}
		up := last()
		if up.Path != "/v1/images/edits" {
			t.Errorf("upstream path = %s", up.Path)
		}
		var sent struct {
			Image struct {
				Type string `json:"type"`
				URL  string `json:"url"`
			} `json:"image"`
			AspectRatio string `json:"aspect_ratio"`
			N           int    `json:"n"`
		}
		if err := json.Unmarshal(up.Body, &sent); err != nil {
			t.Fatal(err)
		}
		if want := "data:image/png;base64," + base64.StdEncoding.EncodeToString([]byte("png-bytes")); sent.Image.URL != want || sent.Image.Type != "image_url" || sent.AspectRatio != "2:3" || sent.N != 1 {
			t.Errorf("upstream body = %s", up.Body)
		}
	})

	t.Run("image stream", func(t *testing.T) {
		status, header, reply := xaiMediaPost(t, base, "/v1/images/generations", "application/json",
			[]byte(`{"model":"grok-imagine-image","prompt":"a cat","stream":true}`))
		if status != http.StatusOK || !strings.HasPrefix(header.Get("Content-Type"), "text/event-stream") {
			t.Fatalf("status %d %s: %s", status, header.Get("Content-Type"), reply)
		}
		if !strings.Contains(string(reply), "event: image_generation.completed\ndata: {") || !strings.Contains(string(reply), xaitest.ImageB64) {
			t.Errorf("stream = %q", reply)
		}
	})

	t.Run("speech", func(t *testing.T) {
		status, header, reply := xaiMediaPost(t, base, "/v1/audio/speech", "application/json",
			[]byte(`{"model":"grok-tts","input":"hello there","voice":"alloy","response_format":"wav"}`))
		if status != http.StatusOK || !wirecase.IsMediaType(header.Get("Content-Type"), "audio/wav") || string(reply) != xaitest.AudioBytes("wav") {
			t.Fatalf("status %d %s: %q", status, header.Get("Content-Type"), reply)
		}
		up := last()
		var sent struct {
			Text         string `json:"text"`
			VoiceID      string `json:"voice_id"`
			OutputFormat struct {
				Codec string `json:"codec"`
			} `json:"output_format"`
		}
		if err := json.Unmarshal(up.Body, &sent); err != nil || up.Path != "/v1/tts" || sent.Text != "hello there" || sent.VoiceID != "ara" || sent.OutputFormat.Codec != "wav" {
			t.Errorf("upstream %s body = %s", up.Path, up.Body)
		}
		status, _, reply = xaiMediaPost(t, base, "/v1/audio/speech", "application/json", []byte(`{"model":"grok-tts","input":"hi","response_format":"opus"}`))
		if status != http.StatusBadRequest {
			t.Errorf("an unsupported codec got status %d: %s", status, reply)
		}

		audio := strings.Repeat("\x00\x00\x31", 256)
		if encoded := base64.StdEncoding.EncodeToString([]byte(audio)); encoded[len(encoded)-1] != key[0] {
			t.Fatalf("the audio's base64 ends in %q, not the key's first character", encoded[len(encoded)-1])
		}
		srv.Media = func(w http.ResponseWriter, _ *http.Request, _ xaitest.Request) {
			w.Header().Set("Content-Type", "audio/mpeg")
			_, _ = io.WriteString(w, audio)
		}
		defer func() { srv.Media = nil }()
		status, _, reply = xaiMediaPost(t, base, "/v1/audio/speech", "application/json", []byte(`{"model":"grok-tts","input":"hi"}`))
		if status != http.StatusOK || string(reply) != audio {
			t.Errorf("audio whose base64 ends on the key's first character: status %d, %d of %d bytes", status, len(reply), len(audio))
		}
	})

	t.Run("transcription", func(t *testing.T) {
		var form bytes.Buffer
		w := multipart.NewWriter(&form)
		for k, v := range map[string]string{"model": "grok-voice-transcribe-2.0", "language": "en", "response_format": "verbose_json"} {
			if err := w.WriteField(k, v); err != nil {
				t.Fatal(err)
			}
		}
		xaiFormFile(t, w, "file", "clip.wav", "audio/wav", []byte("RIFFclip"))
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
		status, _, reply := xaiMediaPost(t, base, "/v1/audio/transcriptions", w.FormDataContentType(), form.Bytes())
		if status != http.StatusOK {
			t.Fatalf("status %d: %s", status, reply)
		}
		var got struct {
			Task     string  `json:"task"`
			Text     string  `json:"text"`
			Language string  `json:"language"`
			Duration float64 `json:"duration"`
			Words    []struct {
				Word string `json:"word"`
			} `json:"words"`
		}
		if err := json.Unmarshal(reply, &got); err != nil || got.Task != "transcribe" || got.Text != "hello from xaitest" || got.Language != "en" || got.Duration != 1.5 || len(got.Words) != 3 {
			t.Fatalf("reply %s: %v", reply, err)
		}
		up := last()
		mediaType, params, err := mime.ParseMediaType(up.Header.Get("Content-Type"))
		if err != nil || mediaType != "multipart/form-data" || up.Path != "/v1/stt" {
			t.Fatalf("upstream %s %q", up.Path, up.Header.Get("Content-Type"))
		}
		files := 0
		mr := multipart.NewReader(bytes.NewReader(up.Body), params["boundary"])
		for {
			part, err := mr.NextPart()
			if err == io.EOF {
				break
			}
			if err != nil {
				t.Fatal(err)
			}
			if data, _ := io.ReadAll(part); part.FormName() == "file" && string(data) == "RIFFclip" && part.FileName() == "clip.wav" {
				files++
			}
		}
		if files != 1 {
			t.Errorf("the upstream form did not carry the file: %q", up.Body)
		}
	})
}

func TestXAIEmbeddings(t *testing.T) {
	t.Parallel()
	srv := xaitest.New(t)
	srv.ListModels = true
	key := srv.Key()
	base := runCore(t, map[string]any{
		"listen":         "127.0.0.1:0",
		"client_keys":    []string{clientKey},
		"management_key": managementKeyHash,
		"extension": map[string]any{
			"manifest": filepath.Join(binDir, "xai", "pluxy-extension.json"),
			"accounts": []any{map[string]any{
				"id":         "xai-embed",
				"settings":   map[string]any{"base_url": srv.URL + "/v1"},
				"credential": map[string]any{"kind": "api_key", "api_key": key},
			}},
		},
	})
	status, header, reply := xaiMediaPost(t, base, "/v1/embeddings", "application/json",
		[]byte(`{"model":"grok-embedding-1","input":["query: hello world","passage: a second text"],"encoding_format":"float"}`))
	if status != http.StatusOK || !strings.HasPrefix(header.Get("Content-Type"), "application/json") {
		t.Fatalf("status %d %s: %s", status, header.Get("Content-Type"), reply)
	}
	var got struct {
		Object string `json:"object"`
		Data   []struct {
			Index     int       `json:"index"`
			Embedding []float64 `json:"embedding"`
		} `json:"data"`
		Usage struct {
			PromptTokens int `json:"prompt_tokens"`
		} `json:"usage"`
	}
	if err := json.Unmarshal(reply, &got); err != nil || got.Object != "list" || len(got.Data) != 2 || got.Data[1].Index != 1 || len(got.Data[0].Embedding) == 0 || got.Usage.PromptTokens != 7 {
		t.Fatalf("reply %s: %v", reply, err)
	}
	reqs := srv.Requests()
	up := reqs[len(reqs)-1]
	var sent map[string]any
	if up.Path != "/v1/embeddings" || up.Header.Get("Authorization") != "Bearer "+key || json.Unmarshal(up.Body, &sent) != nil ||
		sent["model"] != "grok-embedding-1" || sent["encoding_format"] != "float" {
		t.Errorf("upstream request = %s %v: %s", up.Path, up.Header, up.Body)
	}
}
