package main

import (
	"encoding/base64"
	"encoding/json"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/extensions/xai/xaitest"
	"github.com/stdotwork/pluxy/sdk"
	"github.com/stdotwork/pluxy/sdk/llm"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

func decodeAudio(t *testing.T, body string) string {
	t.Helper()
	raw, err := base64.StdEncoding.DecodeString(body)
	if err != nil {
		t.Fatalf("audio body is not base64: %v", err)
	}
	return string(raw)
}

func TestSpeech(t *testing.T) {
	r := newMediaRig(t)
	for _, tc := range []struct {
		name, body, upstream, codec string
	}{
		{"wav and a mapped voice", `{"model":"grok-tts","input":"hello there","voice":"alloy","response_format":"wav","speed":1.25}`,
			`{"text":"hello there","voice_id":"ara","language":"auto","speed":1.25,"output_format":{"codec":"wav","sample_rate":24000}}`, "wav"},
		{"mp3 by default", `{"model":"grok-tts","input":"hello"}`,
			`{"text":"hello","voice_id":"eve","language":"auto"}`, "mp3"},
		{"pcm", `{"model":"grok-tts","input":"hello","voice":"nova","response_format":"pcm"}`,
			`{"text":"hello","voice_id":"eve","language":"auto","output_format":{"codec":"pcm","sample_rate":24000}}`, "pcm"},
		{"mulaw with a rate", `{"model":"grok-tts","input":"hello","response_format":"mulaw","output_format":{"sample_rate":8000}}`,
			`{"text":"hello","voice_id":"eve","language":"auto","output_format":{"codec":"mulaw","sample_rate":8000}}`, "mulaw"},
		{"alaw", `{"model":"grok-tts","input":"hello","response_format":"ALAW"}`,
			`{"text":"hello","voice_id":"eve","language":"auto","output_format":{"codec":"alaw"}}`, "alaw"},
		{"native output format and own voice and language", `{"model":"grok-tts","text":"hola","voice_id":"Rex","language":"es-MX","output_format":{"codec":"mp3","sample_rate":44100,"bit_rate":192000}}`,
			`{"text":"hola","voice_id":"rex","language":"es-MX","output_format":{"codec":"mp3","sample_rate":44100,"bit_rate":192000}}`, "mp3"},
		{"custom voice object", `{"model":"grok-tts","input":"hello","voice":{"id":"Custom-123"}}`,
			`{"text":"hello","voice_id":"custom-123","language":"auto"}`, "mp3"},
		{"audio stream format", `{"model":"grok-tts","input":"hello","stream_format":"audio"}`,
			`{"text":"hello","voice_id":"eve","language":"auto"}`, "mp3"},
	} {
		for _, kind := range []string{protocol.CredentialAPIKey, protocol.CredentialOAuth} {
			t.Run(tc.name+"/"+kind, func(t *testing.T) {
				res := r.call(kind, llm.FormatOpenAIAudioSpeech, "grok-tts", false, tc.body)
				if res.err != nil {
					t.Fatalf("error: %+v", res.err)
				}
				if !strings.EqualFold(res.contentType, xaitest.AudioContentTypes[tc.codec]) {
					t.Errorf("content type = %q, want %q", res.contentType, xaitest.AudioContentTypes[tc.codec])
				}
				if got := decodeAudio(t, res.body); got != xaitest.AudioBytes(tc.codec) {
					t.Errorf("audio = %q", got)
				}
				req := r.lastRequest()
				if req.Method != http.MethodPost || req.Path != "/v1/tts" {
					t.Errorf("upstream request = %s %s", req.Method, req.Path)
				}
				sameJSON(t, "upstream body", req.Body, tc.upstream)
				if req.Header.Get("Accept") != "*/*" || req.Header.Get("User-Agent") != "pluxy-xai/"+version || req.Header.Get("X-XAI-Token-Auth") != "" {
					t.Errorf("headers = %v", req.Header)
				}
				if res.usage != nil {
					t.Errorf("usage = %+v", res.usage)
				}
			})
		}
	}
}

func TestSpeechContentTypeDefaults(t *testing.T) {
	r := newMediaRig(t)
	for _, upstream := range []string{"", "application/json", "application/octet-stream", "text/event-stream"} {
		t.Run(upstream, func(t *testing.T) {
			r.srv.Media = func(w http.ResponseWriter, _ *http.Request, _ xaitest.Request) {
				if upstream != "" {
					w.Header().Set("Content-Type", upstream)
				}
				_, _ = w.Write([]byte("RIFF-bytes"))
			}
			res := r.call(protocol.CredentialAPIKey, llm.FormatOpenAIAudioSpeech, "grok-tts", false, `{"input":"hi","response_format":"wav"}`)
			if res.err != nil || res.contentType != "audio/wav" || decodeAudio(t, res.body) != "RIFF-bytes" {
				t.Errorf("result = %+v", res)
			}
		})
	}
	r.srv.Media = func(w http.ResponseWriter, _ *http.Request, _ xaitest.Request) {
		w.Header().Set("Content-Type", "audio/x-wav; charset=binary")
		_, _ = w.Write([]byte("x"))
	}
	res := r.call(protocol.CredentialAPIKey, llm.FormatOpenAIAudioSpeech, "grok-tts", false, `{"input":"hi"}`)
	if !strings.EqualFold(res.contentType, "audio/x-wav; charset=binary") {
		t.Errorf("content type = %q, want the upstream's", res.contentType)
	}
}

func TestSpeechLargeReply(t *testing.T) {
	r := newMediaRig(t)
	audio := strings.Repeat("\x00\xff\x80", 400000)
	r.srv.Media = func(w http.ResponseWriter, _ *http.Request, _ xaitest.Request) {
		w.Header().Set("Content-Type", "audio/mpeg")
		_, _ = w.Write([]byte(audio))
	}
	res := r.call(protocol.CredentialAPIKey, llm.FormatOpenAIAudioSpeech, "grok-tts", false, `{"input":"hi"}`)
	if res.err != nil || decodeAudio(t, res.body) != audio {
		t.Fatalf("a %d byte reply did not arrive whole: %+v", len(audio), res.err)
	}
}

func TestSpeechReplyOverTheCap(t *testing.T) {
	r := newMediaRig(t)
	r.srv.Media = func(w http.ResponseWriter, _ *http.Request, _ xaitest.Request) {
		w.Header().Set("Content-Type", "audio/mpeg")
		pad := make([]byte, 1<<20)
		for written := 0; written <= llm.MaxNonStreamedReplyBytes; written += len(pad) {
			if _, err := w.Write(pad); err != nil {
				return
			}
		}
	}
	req := llm.Request{Model: "grok-tts", Native: &llm.Native{Format: llm.FormatOpenAIAudioSpeech, Body: json.RawMessage(`{"input":"hi"}`)}}
	s := r.ext.Endpoint(t.Context(), protocol.Account{ID: "xai", Settings: r.srv.Settings(), Credential: r.cred[protocol.CredentialAPIKey]}, req)
	defer s.Close()
	for {
		ev := s.Next()
		if ev.Terminal() {
			wantError(t, endpointResult{err: ev.Error}, llm.CodeUpstream, llm.ScopeEndpoint, false)
			return
		}
	}
}

func TestSpeechRequestErrors(t *testing.T) {
	r := newMediaRig(t)
	for _, tc := range []struct {
		name, body  string
		stream      bool
		code, scope string
		retry       bool
	}{
		{"no input", `{"input":"  "}`, false, llm.CodeInvalidRequest, llm.ScopeRequest, false},
		{"too long", `{"input":"` + strings.Repeat("é", 60001) + `"}`, false, llm.CodeInvalidRequest, llm.ScopeRequest, false},
		{"output format not an object", `{"input":"hi","output_format":"mp3"}`, false, llm.CodeInvalidRequest, llm.ScopeRequest, false},
		{"opus", `{"input":"hi","response_format":"opus"}`, false, llm.CodeUnsupported, llm.ScopeCredential, true},
		{"flac", `{"input":"hi","response_format":"flac"}`, false, llm.CodeUnsupported, llm.ScopeCredential, true},
		{"stream", `{"input":"hi","stream":true}`, true, llm.CodeUnsupported, llm.ScopeCredential, true},
		{"sse stream format", `{"input":"hi","stream_format":"sse"}`, false, llm.CodeUnsupported, llm.ScopeCredential, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			wantError(t, r.call(protocol.CredentialAPIKey, llm.FormatOpenAIAudioSpeech, "grok-tts", tc.stream, tc.body), tc.code, tc.scope, tc.retry)
		})
	}
	if n := len(r.srv.Requests()); n != 0 {
		t.Errorf("the upstream got %d requests for refused ones", n)
	}
}

func TestSpeechUpstreamErrors(t *testing.T) {
	for _, tc := range []struct {
		name        string
		status      int
		reply       string
		code, scope string
		retry       bool
	}{
		{"unknown voice", 404, `{"error":"voice 'nobody' not found"}`, llm.CodeNotFound, llm.ScopeRequest, false},
		{"model missing", 404, `{"error":"The model grok-tts does not exist"}`, llm.CodeNotFound, llm.ScopeModel, true},
		{"bad key", 401, `{"error":"Incorrect API key"}`, llm.CodeAuth, llm.ScopeCredential, true},
		{"no credits", 403, `{"error":"You have run out of credits. [WKE=personal-team-blocked:spending-limit]"}`, llm.CodeQuota, llm.ScopeCredential, true},
		{"language", 400, `{"error":"unsupported language"}`, llm.CodeInvalidRequest, llm.ScopeRequest, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newMediaRig(t)
			r.srv.Media = func(w http.ResponseWriter, _ *http.Request, _ xaitest.Request) {
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.reply))
			}
			wantError(t, r.call(protocol.CredentialAPIKey, llm.FormatOpenAIAudioSpeech, "grok-tts", false, `{"input":"hi","voice":"nobody"}`), tc.code, tc.scope, tc.retry)
		})
	}
}

func TestSpeechIsNeverSentToTheCLIProxy(t *testing.T) {
	for name, tc := range map[string]struct {
		cred     *protocol.Credential
		settings string
		want     string
	}{
		"sign-in, default base": {&protocol.Credential{Kind: protocol.CredentialOAuth, AccessToken: "t"}, `{}`, "https://api.x.ai/v1/tts"},
		"sign-in, proxy base":   {&protocol.Credential{Kind: protocol.CredentialOAuth, AccessToken: "t"}, `{"base_url":"` + cliChatBaseURL + `"}`, "https://api.x.ai/v1/tts"},
		"sign-in, own base":     {&protocol.Credential{Kind: protocol.CredentialOAuth, AccessToken: "t"}, `{"base_url":"https://own.example/v1/"}`, "https://own.example/v1/tts"},
		"key, default base":     {&protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: "k"}, `{}`, "https://api.x.ai/v1/tts"},
	} {
		t.Run(name, func(t *testing.T) {
			req, err := officialRequest(t.Context(), sdk.Call{Account: protocol.Account{Settings: json.RawMessage(tc.settings), Credential: tc.cred}}, "/tts", []byte(`{}`), "application/json", "*/*")
			if err != nil {
				t.Fatal(err)
			}
			if req.URL.String() != tc.want || req.Header.Get("X-XAI-Token-Auth") != "" {
				t.Errorf("request = %s %v", req.URL, req.Header)
			}
		})
	}
}

func transcriptionBody(extra string) string {
	file := `{"filename":"clip.wav","content_type":"audio/wav","data":"` + base64.StdEncoding.EncodeToString([]byte("RIFFfake-audio")) + `"}`
	return `{"model":"grok-voice-transcribe-2.0","file":` + file + extra + `}`
}

func TestTranscriptions(t *testing.T) {
	r := newMediaRig(t)
	for _, tc := range []struct {
		name, extra, contentType, want string
	}{
		{"json by default", ``, "application/json", `{"text":"hello from xaitest"}`},
		{"json", `,"response_format":"json"`, "application/json", `{"text":"hello from xaitest"}`},
		{"text", `,"response_format":"text"`, "text/plain; charset=utf-8", `hello from xaitest`},
		{"verbose json", `,"response_format":"verbose_json","timestamp_granularities[]":["word"]`, "application/json",
			`{"task":"transcribe","language":"en","duration":1.5,"text":"hello from xaitest","words":[{"word":"hello","start":0,"end":0.5},{"word":"from","start":0.5,"end":0.9},{"word":"xaitest","start":0.9,"end":1.5}]}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			res := r.call(protocol.CredentialAPIKey, llm.FormatOpenAIAudioTranscriptions, "grok-voice-transcribe-2.0", false, transcriptionBody(`,"language":"en","prompt":"ignored","temperature":0.2`+tc.extra))
			if res.err != nil {
				t.Fatalf("error: %+v", res.err)
			}
			if res.contentType != tc.contentType {
				t.Errorf("content type = %q", res.contentType)
			}
			if strings.HasPrefix(tc.contentType, "application/json") {
				sameJSON(t, "reply", []byte(res.body), tc.want)
			} else if res.body != tc.want {
				t.Errorf("reply = %q", res.body)
			}
			req := r.lastRequest()
			if req.Method != http.MethodPost || req.Path != "/v1/stt" {
				t.Errorf("upstream request = %s %s", req.Method, req.Path)
			}
			if req.Header.Get("Accept") != "application/json" || req.Header.Get("User-Agent") != "pluxy-xai/"+version {
				t.Errorf("headers = %v", req.Header)
			}
			mediaType, params, err := mime.ParseMediaType(req.Header.Get("Content-Type"))
			if err != nil || mediaType != "multipart/form-data" {
				t.Fatalf("content type = %q", req.Header.Get("Content-Type"))
			}
			mr := multipart.NewReader(strings.NewReader(string(req.Body)), params["boundary"])
			var order []string
			for {
				part, err := mr.NextPart()
				if err == io.EOF {
					break
				}
				if err != nil {
					t.Fatal(err)
				}
				data, _ := io.ReadAll(part)
				order = append(order, part.FormName())
				switch part.FormName() {
				case "model":
					if string(data) != "grok-voice-transcribe-2.0" {
						t.Errorf("model = %q", data)
					}
				case "language":
					if string(data) != "en" {
						t.Errorf("language = %q", data)
					}
				case "file":
					if string(data) != "RIFFfake-audio" || part.FileName() != "clip.wav" || part.Header.Get("Content-Type") != "audio/wav" {
						t.Errorf("file = %q %q %q", data, part.FileName(), part.Header.Get("Content-Type"))
					}
				}
			}
			if strings.Join(order, ",") != "model,language,file" {
				t.Errorf("form fields = %v, want the file last and nothing else", order)
			}
		})
	}
}

func TestTranscriptionWithoutLanguage(t *testing.T) {
	r := newMediaRig(t)
	if res := r.call(protocol.CredentialAPIKey, llm.FormatOpenAIAudioTranscriptions, "", false, `{"file":{"filename":"a.mp3","data":"QUJD"}}`); res.err != nil {
		t.Fatalf("error: %+v", res.err)
	}
	req := r.lastRequest()
	if strings.Contains(string(req.Body), `name="model"`) || strings.Contains(string(req.Body), `name="language"`) {
		t.Errorf("form = %s", req.Body)
	}
}

func TestTranscriptionErrors(t *testing.T) {
	r := newMediaRig(t)
	for _, tc := range []struct {
		name, body  string
		stream      bool
		code, scope string
		retry       bool
	}{
		{"no file", `{"model":"m"}`, false, llm.CodeInvalidRequest, llm.ScopeRequest, false},
		{"file not base64", `{"file":{"filename":"a.wav","data":"***"}}`, false, llm.CodeInvalidRequest, llm.ScopeRequest, false},
		{"srt", transcriptionBody(`,"response_format":"srt"`), false, llm.CodeUnsupported, llm.ScopeCredential, true},
		{"vtt", transcriptionBody(`,"response_format":"vtt"`), false, llm.CodeUnsupported, llm.ScopeCredential, true},
		{"stream", transcriptionBody(`,"stream":true`), true, llm.CodeUnsupported, llm.ScopeCredential, true},
		{"diarization names", transcriptionBody(`,"known_speaker_names[]":["a"]`), false, llm.CodeUnsupported, llm.ScopeCredential, true},
		{"logprobs", transcriptionBody(`,"include":["logprobs"]`), false, llm.CodeUnsupported, llm.ScopeCredential, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			wantError(t, r.call(protocol.CredentialAPIKey, llm.FormatOpenAIAudioTranscriptions, "grok-voice-transcribe-2.0", tc.stream, tc.body), tc.code, tc.scope, tc.retry)
		})
	}
	if n := len(r.srv.Requests()); n != 0 {
		t.Errorf("the upstream got %d requests for refused ones", n)
	}
	r.srv.Media = func(w http.ResponseWriter, _ *http.Request, _ xaitest.Request) { io.WriteString(w, "null") }
	for _, format := range []string{"json", "text", "verbose_json"} {
		t.Run("null/"+format, func(t *testing.T) {
			wantError(t, r.call(protocol.CredentialAPIKey, llm.FormatOpenAIAudioTranscriptions, "grok-voice-transcribe-2.0", false, transcriptionBody(`,"response_format":"`+format+`"`)), llm.CodeUpstream, llm.ScopeEndpoint, false)
		})
	}
	r.srv.Media = func(w http.ResponseWriter, _ *http.Request, _ xaitest.Request) { io.WriteString(w, `{"text":""}`) }
	res := r.call(protocol.CredentialAPIKey, llm.FormatOpenAIAudioTranscriptions, "grok-voice-transcribe-2.0", false, transcriptionBody(""))
	if res.err != nil {
		t.Fatal(res.err)
	}
	sameJSON(t, "silence", []byte(res.body), `{"text":""}`)
	r.srv.Media = func(w http.ResponseWriter, _ *http.Request, _ xaitest.Request) { _, _ = w.Write([]byte(`<html>`)) }
	wantError(t, r.call(protocol.CredentialAPIKey, llm.FormatOpenAIAudioTranscriptions, "grok-voice-transcribe-2.0", false, transcriptionBody(``)), llm.CodeUpstream, llm.ScopeEndpoint, false)
	r.srv.Media = func(w http.ResponseWriter, _ *http.Request, _ xaitest.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"error":"unsupported audio format"}`))
	}
	wantError(t, r.call(protocol.CredentialAPIKey, llm.FormatOpenAIAudioTranscriptions, "grok-voice-transcribe-2.0", false, transcriptionBody(``)), llm.CodeInvalidRequest, llm.ScopeRequest, false)
}

func TestEndpointDoesNotServeTheRest(t *testing.T) {
	r := newMediaRig(t)
	for _, format := range []string{llm.FormatOpenAIAudioTranslations, llm.FormatCodexAlphaSearch} {
		t.Run(format, func(t *testing.T) {
			wantError(t, r.call(protocol.CredentialAPIKey, format, "grok-4.7", false, `{"model":"grok-4.7"}`), llm.CodeUnsupported, llm.ScopeCredential, true)
		})
	}
}
