package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/wirecase"
)

func TestOpenAIRESTReplyCarriesTheUpstreamsStatusAndContentDisposition(t *testing.T) {
	disposition := `attachment; filename="a.mp4"`
	base, _ := restUpstream(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Set-Cookie", "x")
		if strings.HasSuffix(r.URL.Path, "/content") {
			w.Header().Set("Content-Type", "video/mp4")
			w.Header().Set("Content-Disposition", disposition)
			_, _ = io.WriteString(w, "mp4")
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusAccepted)
		_, _ = io.WriteString(w, `{"id":"job-1"}`)
	})
	for _, tc := range []struct {
		name string
		call llm.OpenAIREST
		want llm.EndpointReply
	}{
		{"create", llm.OpenAIREST{Method: http.MethodPost, Path: "videos", Body: json.RawMessage(`{"prompt":"rain"}`)},
			llm.EndpointReply{ContentType: "application/json", Status: http.StatusAccepted}},
		{"content", llm.OpenAIREST{Method: http.MethodGet, Path: "files/file-1/content"},
			llm.EndpointReply{ContentType: "video/mp4", Status: http.StatusOK, Headers: map[string]string{"content-disposition": disposition}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec, _, err := runREST(t, restTestCall(base+"/v1", wireResponses, "", false, tc.call))
			if err != nil {
				t.Fatal(err)
			}
			if !sameReply(rec.reply, tc.want) {
				t.Fatalf("reply = %+v, want %+v", rec.reply, tc.want)
			}
		})
	}
}

func TestAudioReplyCarriesTheUpstreamsStatusAndContentDisposition(t *testing.T) {
	disposition := `attachment; filename="speech.mp3"`
	for _, c := range []struct {
		name   string
		status int
		want   int
	}{{"200", 200, 200}, {"201", 201, 201}, {"206 is left to core's 200", 206, 0}} {
		t.Run(c.name, func(t *testing.T) {
			srv, _ := newCompactUpstream(t, func(w http.ResponseWriter, _ *http.Request, _ []byte) {
				w.Header().Set("Content-Type", "audio/mpeg")
				w.Header().Set("Content-Disposition", disposition)
				w.WriteHeader(c.status)
				_, _ = io.WriteString(w, "mp3")
			})
			out := &bodyRecorder{}
			call := usageCall(llm.FormatOpenAIAudioSpeech, "m", `{"model":"m","input":"hi"}`, srv.URL)
			if err := audioTo(context.Background(), call, out); err != nil {
				t.Fatal(err)
			}
			want := llm.EndpointReply{ContentType: "audio/mpeg", Status: c.want, Headers: map[string]string{"content-disposition": disposition}}
			if !sameReply(out.reply, want) {
				t.Fatalf("reply = %+v, want %+v", out.reply, want)
			}
		})
	}
}

func sameReply(got, want llm.EndpointReply) bool {
	return wirecase.IsMediaType(got.ContentType, want.ContentType) && got.Status == want.Status && reflect.DeepEqual(got.Headers, want.Headers)
}
