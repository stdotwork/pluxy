package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/extensions/codex/codextest"
	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
	"github.com/stdotwork/pluxy/next/sdk"
)

type apiRecorder struct {
	format      string
	contentType string
	body        bytes.Buffer
	finished    bool
}

func (r *apiRecorder) StartBody(format, contentType string) error {
	r.format, r.contentType = format, contentType
	return nil
}

func (r *apiRecorder) StartReply(format string, reply llm.EndpointReply) error {
	return r.StartBody(format, reply.ContentType)
}

func (r *apiRecorder) Body(chunk string) error {
	r.body.WriteString(chunk)
	return nil
}

func (r *apiRecorder) Finish(llm.Finish, *llm.Usage) error {
	r.finished = true
	return nil
}

func (r *apiRecorder) BodyWriter() io.WriteCloser { return apiWriter{r} }

type apiWriter struct{ r *apiRecorder }

func (w apiWriter) Write(p []byte) (int, error) { return w.r.body.Write(p) }
func (apiWriter) Close() error                  { return nil }

func openAIAPICall(srv *codextest.Server, cred *protocol.Credential, format, body string) sdk.Call {
	acct := testAccount(srv, cred)
	acct.Settings, _ = json.Marshal(map[string]any{"base_url": srv.URL})
	return sdk.Call{
		Account: acct,
		Request: llm.Request{Model: "gpt-codextest", Native: &llm.Native{Format: format, Body: json.RawMessage(body)}},
	}
}

func TestAPIKeyServesOpenAIEndpoints(t *testing.T) {
	srv := codextest.New(t)
	key := srv.IssueToken("text")
	cred := &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: key}
	audio := base64.StdEncoding.EncodeToString([]byte("RIFF\x00\xffWAVE"))
	rest := func(v llm.OpenAIREST) string {
		b, _ := json.Marshal(v)
		return string(b)
	}
	for _, tc := range []struct {
		name, format, body, method, path, contentType string
		want                                          func(t *testing.T, got []byte)
	}{
		{
			name: "embeddings", format: llm.FormatOpenAIEmbeddings, body: `{"model":"client-alias","input":"hi"}`,
			method: "POST", path: "/embeddings", contentType: "application/json",
			want: func(t *testing.T, got []byte) {
				if !strings.Contains(string(got), `"embedding"`) {
					t.Errorf("reply = %s", got)
				}
			},
		},
		{
			name: "speech", format: llm.FormatOpenAIAudioSpeech, body: `{"model":"gpt-codextest","input":"hi","voice":"alloy"}`,
			method: "POST", path: "/audio/speech", contentType: "audio/mpeg",
			want: func(t *testing.T, got []byte) {
				if !bytes.Equal(got, base64Of(codextest.SpeechAudio)) {
					t.Errorf("reply = %q, want the audio base64-framed", got)
				}
			},
		},
		{
			name: "transcriptions", format: llm.FormatOpenAIAudioTranscriptions,
			body:   `{"model":"gpt-codextest","file":{"filename":"a.wav","content_type":"audio/wav","data":"` + audio + `"}}`,
			method: "POST", path: "/audio/transcriptions", contentType: "application/json",
			want: func(t *testing.T, got []byte) {
				if !strings.Contains(string(got), codextest.TranscribedAs) {
					t.Errorf("reply = %s", got)
				}
			},
		},
		{
			name: "files", format: llm.FormatOpenAIREST, body: rest(llm.OpenAIREST{Method: "GET", Path: "files/" + codextest.FileID + "/content"}),
			method: "GET", path: "/files/" + codextest.FileID + "/content", contentType: "application/octet-stream",
			want: func(t *testing.T, got []byte) {
				if !bytes.Equal(got, base64Of(codextest.FileContent)) {
					t.Errorf("reply = %q, want the file base64-framed", got)
				}
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before := len(srv.Requests())
			var rec apiRecorder
			if err := openAIAPI(context.Background(), openAIAPICall(srv, cred, tc.format, tc.body), &rec); err != nil {
				t.Fatal(err)
			}
			if !rec.finished || rec.format != tc.format || !strings.HasPrefix(strings.ToLower(rec.contentType), tc.contentType) {
				t.Errorf("reply format %q type %q finished %v", rec.format, rec.contentType, rec.finished)
			}
			tc.want(t, rec.body.Bytes())
			got := srv.Requests()[before:]
			if len(got) != 1 || got[0].Method != tc.method || got[0].Path != tc.path || got[0].Header.Get("Authorization") != "Bearer "+key {
				t.Fatalf("upstream requests = %+v, want one %s %s with the key", got, tc.method, tc.path)
			}
			if tc.format == llm.FormatOpenAIEmbeddings && got[0].Body["model"] != "gpt-codextest" {
				t.Errorf("upstream body = %v, want the routed model", got[0].Body)
			}
		})
	}
}

func base64Of(b []byte) []byte { return []byte(base64.StdEncoding.EncodeToString(b)) }

func TestSubscriptionAndSIWCRefuseOpenAIEndpoints(t *testing.T) {
	srv := codextest.New(t)
	access, refresh, _ := srv.Grant()
	for name, cred := range map[string]*protocol.Credential{
		"subscription": subscription(access, refresh),
		"siwc":         siwcCred(access, refresh),
	} {
		for _, format := range []string{llm.FormatOpenAIEmbeddings, llm.FormatOpenAIAudioSpeech, llm.FormatOpenAIAudioTranscriptions,
			llm.FormatOpenAIAudioTranslations, llm.FormatOpenAIREST} {
			t.Run(name+" "+format, func(t *testing.T) {
				before := len(srv.Log())
				err := endpoint(context.Background(), openAIAPICall(srv, cred, format, `{"model":"m","method":"GET","path":"files"}`), nil)
				var e *llm.Error
				if !asError(err, &e) || e.Code != llm.CodeUnsupported || e.Scope != llm.ScopeCredential || !e.Retryable || e.Status != 0 {
					t.Fatalf("error = %+v, want retryable credential-scoped unsupported with no status", err)
				}
				if n := len(srv.Log()) - before; n != 0 {
					t.Errorf("%d upstream requests, want none", n)
				}
			})
		}
	}
}
