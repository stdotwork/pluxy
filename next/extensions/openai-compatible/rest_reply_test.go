package main

import (
	"encoding/json"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/llm"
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
			if !reflect.DeepEqual(rec.reply, tc.want) {
				t.Fatalf("reply = %+v, want %+v", rec.reply, tc.want)
			}
		})
	}
}
