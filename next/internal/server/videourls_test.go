package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/netip"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/internal/route"
	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
)

const (
	remoteVideo = "https://openrouter.ai/api/v1/videos/abc123"
	createdBody = `{"status":"pending","polling_url":"` + remoteVideo + `","id":"abc123","extra":{"polling_url":"` + remoteVideo + `"}}`
	polledBody  = `{"id":"abc123","status":"completed","unsigned_urls":["` + remoteVideo + `/content?index=0","https://elsewhere.example/videos/other/content"],` +
		`"urls":["https://signed.example/videos/abc123/content?sig=1"]}`
	listedBody = `{"object":"list","data":[{"id":"abc123","polling_url":"` + remoteVideo + `"},{"id":"zzz","polling_url":"` + remoteVideo + `"}]}`
)

func videoReplyHandler(t *testing.T, trusted []netip.Prefix) http.Handler {
	t.Helper()
	g := restGeneration(t, &restUpstream{}, nil, route.NewState(), soraAccount("a", 0))
	g.Config.trusted = trusted
	g.Endpoint = func(_ context.Context, _ string, _ protocol.Account, req llm.Request) route.Stream {
		var call llm.OpenAIREST
		body := polledBody
		if req.Native.Format == llm.FormatOpenAIREST {
			_ = json.Unmarshal(req.Native.Body, &call)
			body = createdBody
			if call.Method == http.MethodGet {
				body = listedBody
			}
		}
		evs := bodyReply("application/json", body)
		evs[0].Response.Format = req.Native.Format
		return &events{evs: evs}
	}
	src := &swapSource{}
	src.g.Store(g)
	return NewHandler(src)
}

func TestVideoURLsInRepliesPointAtCore(t *testing.T) {
	h := videoReplyHandler(t, nil)
	for _, c := range []struct {
		name, method, path, want string
	}{
		{"a create keeps its key order and rewrites the top-level polling_url only", http.MethodPost, "/v1/videos",
			`{"status":"pending","polling_url":"http://example.com/v1/videos/abc123","id":"abc123","extra":{"polling_url":"` + remoteVideo + `"}}`},
		{"a poll rewrites unsigned_urls and leaves urls and another job's URL", http.MethodGet, "/v1/videos/abc123",
			`{"id":"abc123","status":"completed","unsigned_urls":["http://example.com/v1/videos/abc123/content?index=0","https://elsewhere.example/videos/other/content"],` +
				`"urls":["https://signed.example/videos/abc123/content?sig=1"]}`},
		{"a list rewrites each element by its own id", http.MethodGet, "/v1/videos",
			`{"object":"list","data":[{"id":"abc123","polling_url":"http://example.com/v1/videos/abc123"},{"id":"zzz","polling_url":"` + remoteVideo + `"}]}`},
	} {
		w := restCall(h, c.method, c.path, "application/json", nil, nil)
		if w.Code != http.StatusOK || w.Body.String() != c.want {
			t.Errorf("%s: got %d %s\nwant %s", c.name, w.Code, w.Body, c.want)
		}
	}
}

func TestVideoURLsUseTheForwardedOriginOnlyFromTrustedProxies(t *testing.T) {
	headers := map[string]string{"X-Forwarded-Proto": "https", "X-Forwarded-Host": "pluxy.example.net"}
	want := `"polling_url":"https://pluxy.example.net/v1/videos/abc123"`
	trusted := []netip.Prefix{netip.MustParsePrefix("192.0.2.0/24")}
	if w := restCall(videoReplyHandler(t, trusted), http.MethodPost, "/v1/videos", "application/json", nil, headers); !strings.Contains(w.Body.String(), want) {
		t.Errorf("behind a trusted proxy: %s, want %s", w.Body, want)
	}
	if w := restCall(videoReplyHandler(t, nil), http.MethodPost, "/v1/videos", "application/json", nil, headers); !strings.Contains(w.Body.String(), `"polling_url":"http://example.com/v1/videos/abc123"`) {
		t.Errorf("from an untrusted peer: %s, want the request's own origin", w.Body)
	}
}

func TestVideoURLsAtCoreLeaveWhatTheyCannotNameAlone(t *testing.T) {
	const base = "http://core.test/v1"
	long := strings.Repeat("a", 513)
	for _, c := range []struct{ name, in, want string }{
		{"an id core would refuse", `{"id":"a/b","polling_url":"https://h.example/v1/videos/a%2Fb"}`, `{"id":"a/b","polling_url":"https://h.example/v1/videos/a%2Fb"}`},
		{"a dot id", `{"id":"..","polling_url":"https://h.example/v1/videos/.."}`, `{"id":"..","polling_url":"https://h.example/v1/videos/.."}`},
		{"an id past the limit", `{"id":"` + long + `","polling_url":"https://h.example/v1/videos/` + long + `"}`, `{"id":"` + long + `","polling_url":"https://h.example/v1/videos/` + long + `"}`},
		{"no id", `{"polling_url":"https://h.example/v1/videos/x"}`, `{"polling_url":"https://h.example/v1/videos/x"}`},
		{"a URL that is not the job's", `{"id":"x","polling_url":"https://h.example/v1/files/x"}`, `{"id":"x","polling_url":"https://h.example/v1/files/x"}`},
		{"an id that needs escaping", `{"id":"a b","polling_url":"https://h.example/api/videos/a%20b/content#f"}`, `{"id":"a b","polling_url":"http://core.test/v1/videos/a%20b/content#f"}`},
		{"the id after the object's members", `{"polling_url":"https://h.example/api/v1/videos/x","id":"x"}`, `{"polling_url":"http://core.test/v1/videos/x","id":"x"}`},
		{"not JSON", `{"id":"x","polling_url":`, `{"id":"x","polling_url":`},
		{"a bare array", `[{"id":"x","polling_url":"https://h.example/videos/x"}]`, `[{"id":"x","polling_url":"https://h.example/videos/x"}]`},
	} {
		if got := string(videoURLsAtCore([]byte(c.in), base)); got != c.want {
			t.Errorf("%s: got %s, want %s", c.name, got, c.want)
		}
	}
}

func TestVideoRepliesPastTheLimitPassUnchanged(t *testing.T) {
	b := newReplyBody("", "http://core.test/v1", "application/json")
	head, tail := `{"id":"x","polling_url":"https://h.example/videos/x","pad":"`+strings.Repeat("a", MaxResponseBody), `"}`
	if got := string(b.add([]byte(head))) + string(b.add([]byte(tail))) + string(b.rest()); got != head+tail {
		t.Errorf("%d bytes came out changed, want the %d that went in", len(got), len(head+tail))
	}
	if newReplyBody("", "http://core.test/v1", "text/event-stream") != nil || newReplyBody("", "http://core.test/v1", "video/mp4") != nil {
		t.Errorf("a stream or a binary body is held for URLs")
	}
}

func TestVideoURLsAtCoreInAnyMemberOrder(t *testing.T) {
	body := `{"unsigned_urls":["` + remoteVideo + `/content?index=0"],"id":"abc123","polling_url":"` + remoteVideo + `"}`
	want := `{"unsigned_urls":["http://core.example/v1/videos/abc123/content?index=0"],"id":"abc123","polling_url":"http://core.example/v1/videos/abc123"}`
	if got := string(videoURLsAtCore([]byte(body), "http://core.example/v1")); got != want {
		t.Errorf("got %s, want %s", got, want)
	}
}
