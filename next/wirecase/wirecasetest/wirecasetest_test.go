package wirecasetest

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/coder/websocket"
	"github.com/stdotwork/pluxy/next/wirecase"
)

func TestMix(t *testing.T) {
	for in, want := range map[string]string{
		"text/event-stream": "TeXt/EvEnT-sTrEaM",
		"Bearer":            "BeArEr",
		"gzip, br":          "GzIp, Br",
		"":                  "",
	} {
		if got := Mix(in); got != want {
			t.Errorf("Mix(%q) = %q, want %q", in, got, want)
		}
	}
}

func rawIsEventStream(ct string) bool { return strings.HasPrefix(ct, "text/event-stream") }

func TestHandlerRecasesReplyValuesSoRawChecksFail(t *testing.T) {
	srv := httptest.NewServer(Handler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream; charset=utf-8; boundary=AbC")
		w.Header().Set("Www-Authenticate", `Bearer realm="api"`)
		w.Header().Set("X-Request-Id", "Req-1")
		w.WriteHeader(http.StatusOK)
		io.WriteString(w, "data: one\n\n")
		w.(http.Flusher).Flush()
		io.WriteString(w, "data: two\n\n")
	})))
	defer srv.Close()
	resp, err := http.Get(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	ct := resp.Header.Get("Content-Type")
	if ct != "TeXt/EvEnT-sTrEaM; charset=utf-8; boundary=AbC" {
		t.Errorf("Content-Type = %q", ct)
	}
	if rawIsEventStream(ct) {
		t.Error("a raw prefix check still matched the re-cased type: the handler hides nothing")
	}
	if !wirecase.IsEventStream(ct) {
		t.Error("wirecase.IsEventStream refused the re-cased type")
	}
	if got := resp.Header.Get("Www-Authenticate"); got != `BeArEr realm="api"` {
		t.Errorf("Www-Authenticate = %q", got)
	}
	if got := resp.Header.Get("X-Request-Id"); got != "Req-1" {
		t.Errorf("an unrelated header changed: %q", got)
	}
	body, _ := io.ReadAll(resp.Body)
	if string(body) != "data: one\n\ndata: two\n\n" {
		t.Errorf("body = %q", body)
	}
}

func TestHandlerRecasesWithoutAnExplicitWriteHeader(t *testing.T) {
	rec := httptest.NewRecorder()
	Handler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Content-Encoding", "gzip")
		w.Write([]byte("{}"))
	})).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	if got := rec.Header().Get("Content-Type"); got != "ApPlIcAtIoN/jSoN" {
		t.Errorf("Content-Type = %q", got)
	}
	if got := rec.Header().Get("Content-Encoding"); got != "GzIp" {
		t.Errorf("Content-Encoding = %q", got)
	}
}

func TestHandlerKeepsInformationalRepliesAndHijack(t *testing.T) {
	srv := httptest.NewServer(Handler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			t.Error(err)
			return
		}
		defer c.CloseNow()
		typ, msg, err := c.Read(r.Context())
		if err == nil {
			err = c.Write(r.Context(), typ, msg)
		}
		if err != nil {
			t.Error(err)
		}
	})))
	defer srv.Close()
	ctx := context.Background()
	c, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(srv.URL, "http"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer c.CloseNow()
	if err := c.Write(ctx, websocket.MessageText, []byte("ping")); err != nil {
		t.Fatal(err)
	}
	if _, msg, err := c.Read(ctx); err != nil || string(msg) != "ping" {
		t.Fatalf("echo = %q, %v", msg, err)
	}
}

func TestTransportRecasesTheRequest(t *testing.T) {
	var auth, ct string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth, ct = r.Header.Get("Authorization"), r.Header.Get("Content-Type")
	}))
	defer srv.Close()
	req, err := http.NewRequest(http.MethodPost, srv.URL, strings.NewReader("{}"))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer sk-Test-1")
	req.Header.Set("Content-Type", "application/json; charset=UTF-8")
	resp, err := (&http.Client{Transport: Transport(nil)}).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if auth != "BeArEr sk-Test-1" {
		t.Errorf("Authorization = %q", auth)
	}
	if ct != "ApPlIcAtIoN/jSoN; charset=UTF-8" {
		t.Errorf("Content-Type = %q", ct)
	}
	if tok, ok := wirecase.Bearer(auth); !ok || tok != "sk-Test-1" {
		t.Errorf("wirecase.Bearer(%q) = %q, %v", auth, tok, ok)
	}
	if req.Header.Get("Authorization") != "Bearer sk-Test-1" {
		t.Error("Transport changed the caller's request")
	}
}
