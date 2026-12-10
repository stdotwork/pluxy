package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/internal/route"
	"github.com/stdotwork/pluxy/next/internal/usage"
	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
)

func replyWith(reply llm.EndpointReply, pieces ...string) []llm.Event {
	evs := bodyReply(reply.ContentType, pieces...)
	evs[0].Response.Raw, _ = json.Marshal(reply)
	return evs
}

func postMetered(t *testing.T, evs []llm.Event) (*httptest.ResponseRecorder, usage.Event) {
	t.Helper()
	gen := func(context.Context, string, protocol.Account, llm.Request) route.Stream {
		return &events{evs: []llm.Event{{Type: llm.EventError, Error: &llm.Error{Code: llm.CodeInternal}}}}
	}
	ep := func(context.Context, string, protocol.Account, llm.Request) route.Stream { return &events{evs: evs} }
	router, err := route.New(route.Config{}, []route.Account{{ID: "a", Extension: "ext"}}, gen, nil)
	if err != nil {
		t.Fatal(err)
	}
	store, err := usage.Open(usage.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	g := &Generation{Config: &Config{ClientKeys: []string{"k"}}, Router: router, Attempt: gen, Endpoint: ep, Usage: store}
	w := postEndpoint(NewHandler(fixedSource{g}, nil), "/v1/responses/compact", `{"model":"gpt-x","input":"hi"}`, nil)
	return w, onlyEvent(t, store)
}

func TestEndpointReplyCarriesItsStatusAndContentDisposition(t *testing.T) {
	w, e := postMetered(t, replyWith(llm.EndpointReply{
		ContentType: "application/json",
		Status:      http.StatusAccepted,
		Headers:     map[string]string{"content-disposition": `attachment; filename="a.mp4"`, "set-cookie": "x"},
	}, `{"id":"job-1"}`))
	if w.Code != http.StatusAccepted || w.Header().Get("Content-Disposition") != `attachment; filename="a.mp4"` || w.Header().Get("Set-Cookie") != "" || w.Body.String() != `{"id":"job-1"}` {
		t.Fatalf("got %d %q %q %s", w.Code, w.Header().Get("Content-Disposition"), w.Header().Get("Set-Cookie"), w.Body)
	}
	if e.Status != http.StatusAccepted || e.Failed {
		t.Fatalf("usage status %d failed %v, want 202 not failed", e.Status, e.Failed)
	}
}

func TestEndpointReplyStatusIsOneCoreSends(t *testing.T) {
	for status, want := range map[int]int{0: 200, 200: 200, 201: 201, 202: 202, 203: 200, 205: 200, 206: 200, 299: 200} {
		w, e := postMetered(t, replyWith(llm.EndpointReply{ContentType: "application/json", Status: status}, `{}`))
		if w.Code != want || e.Status != want || e.Failed {
			t.Errorf("reply status %d: got %d, usage %d failed %v, want %d", status, w.Code, e.Status, e.Failed, want)
		}
	}
}

func TestEndpointReplyNoContentDropsItsBody(t *testing.T) {
	for _, contentType := range []string{"application/json", "text/event-stream"} {
		w, e := postMetered(t, replyWith(llm.EndpointReply{ContentType: contentType, Status: http.StatusNoContent}, `{"a":`, `1}`))
		if w.Code != http.StatusNoContent || w.Body.Len() != 0 || e.Failed || e.Status != http.StatusNoContent {
			t.Errorf("%s: got %d %q, usage %d failed %v %q", contentType, w.Code, w.Body, e.Status, e.Failed, e.ErrorCode)
		}
	}
}

func TestEndpointReplyContentDispositionValues(t *testing.T) {
	long := func(n int) string {
		return "attachment; filename=\"" + strings.Repeat("a", n-len("attachment; filename=\"\"")) + "\""
	}
	for _, c := range []struct {
		name, value string
		kept        bool
	}{
		{"plain", `attachment; filename="a.mp4"`, true},
		{"tab", "attachment;\tfilename=\"a\"", true},
		{"1024 bytes", long(1024), true},
		{"1025 bytes", long(1025), false},
		{"line break", "attachment; filename=\"a\"\r\nSet-Cookie: x", false},
		{"NUL", "attachment; filename=\"a\x00b\"", false},
		{"control", "attachment; filename=\"a\x1fb\"", false},
		{"DEL", "attachment; filename=\"a\x7fb\"", false},
	} {
		w, _ := postMetered(t, replyWith(llm.EndpointReply{ContentType: "application/json", Headers: map[string]string{"content-disposition": c.value}}, `{}`))
		got := w.Header().Get("Content-Disposition")
		if w.Code != http.StatusOK || w.Header().Get("Set-Cookie") != "" || (got == c.value) != c.kept || (!c.kept && got != "") {
			t.Errorf("%s: got %d %q, kept want %v", c.name, w.Code, got, c.kept)
		}
	}
}

func TestEndpointReplyOnlyLowerCaseContentDispositionPasses(t *testing.T) {
	w, _ := postMetered(t, replyWith(llm.EndpointReply{ContentType: "application/json", Headers: map[string]string{"Content-Disposition": "attachment"}}, `{}`))
	if got := w.Header().Get("Content-Disposition"); got != "" {
		t.Fatalf("a mixed-case name passed: %q", got)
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
