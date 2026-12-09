package server

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/llm"
)

func replyWith(reply llm.EndpointReply, pieces ...string) []llm.Event {
	evs := bodyReply(reply.ContentType, pieces...)
	evs[0].Response.Raw, _ = json.Marshal(reply)
	return evs
}

func TestEndpointReplyCarriesItsStatusAndAllowedHeaders(t *testing.T) {
	h, _, _ := endpointHandler(t, func(string, llm.Request) []llm.Event {
		return replyWith(llm.EndpointReply{
			ContentType: "application/json",
			Status:      http.StatusAccepted,
			Headers: map[string]string{
				"content-disposition": `attachment; filename="a.mp4"`,
				"set-cookie":          "x",
			},
		}, `{"id":"job-1"}`)
	})
	w := postEndpoint(h, "/v1/responses/compact", `{"model":"gpt-x","input":"hi"}`, nil)
	if w.Code != http.StatusAccepted || w.Header().Get("Content-Disposition") != `attachment; filename="a.mp4"` || w.Header().Get("Set-Cookie") != "" || w.Body.String() != `{"id":"job-1"}` {
		t.Fatalf("got %d %q %q %s", w.Code, w.Header().Get("Content-Disposition"), w.Header().Get("Set-Cookie"), w.Body)
	}
}

func TestEndpointReplyDropsHeaderValuesThatAreUnsafe(t *testing.T) {
	for name, value := range map[string]string{
		"a line break": "attachment; filename=\"a\"\r\nSet-Cookie: x",
		"too long":     "attachment; filename=\"" + strings.Repeat("a", 1024) + "\"",
	} {
		h, _, _ := endpointHandler(t, func(string, llm.Request) []llm.Event {
			return replyWith(llm.EndpointReply{ContentType: "application/json", Headers: map[string]string{"Content-Disposition": value}}, `{}`)
		})
		w := postEndpoint(h, "/v1/responses/compact", `{"model":"gpt-x","input":"hi"}`, nil)
		if w.Code != http.StatusOK || len(w.Header().Values("Content-Disposition")) != 0 || w.Header().Get("Set-Cookie") != "" {
			t.Fatalf("%s: got %d %v", name, w.Code, w.Header())
		}
	}
}

func TestEndpointReplyWithoutStatusIs200(t *testing.T) {
	h, _, _ := endpointHandler(t, func(string, llm.Request) []llm.Event {
		return bodyReply("application/json", `{}`)
	})
	if w := postEndpoint(h, "/v1/responses/compact", `{"model":"gpt-x","input":"hi"}`, nil); w.Code != http.StatusOK {
		t.Fatalf("got %d", w.Code)
	}
}

func TestEndpointReplyStatusOutsideTheSuccessRangeIsRefused(t *testing.T) {
	for _, status := range []int{http.StatusInternalServerError, http.StatusFound, http.StatusBadRequest, 100, 600} {
		h, _, _ := endpointHandler(t, func(string, llm.Request) []llm.Event {
			return replyWith(llm.EndpointReply{ContentType: "application/json", Status: status}, `{}`)
		})
		w := postEndpoint(h, "/v1/responses/compact", `{"model":"gpt-x","input":"hi"}`, nil)
		if w.Code == status || w.Code < 500 || !strings.Contains(w.Body.String(), "not a 2xx") {
			t.Fatalf("status %d: got %d %s", status, w.Code, w.Body)
		}
	}
}
