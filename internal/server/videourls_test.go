package server

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/internal/route"
	"github.com/stdotwork/pluxy/sdk/llm"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

const (
	remoteVideo = "https://openrouter.ai/api/v1/videos/abc123"
	createdBody = `{"status":"pending","polling_url":"` + remoteVideo + `","id":"abc123","extra":{"polling_url":"` + remoteVideo + `"}}`
	polledBody  = `{"id":"abc123","status":"completed","unsigned_urls":["` + remoteVideo + `/content?index=0","https://elsewhere.example/videos/other/content"],` +
		`"urls":["https://signed.example/videos/abc123/content?sig=1"]}`
	listedBody = `{"object":"list","data":[{"id":"abc123","polling_url":"` + remoteVideo + `"},{"id":"zzz","polling_url":"` + remoteVideo + `"}]}`
)

func videoReplyHandler(t *testing.T, trusted []netip.Prefix, replies map[string]string) http.Handler {
	t.Helper()
	g := restGeneration(t, &restUpstream{}, nil, route.NewState(), soraAccount("a", 0))
	g.Config.trusted = trusted
	g.Endpoint = func(_ context.Context, _ string, _ protocol.Account, req llm.Request) route.Stream {
		key := req.Native.Format
		if key == llm.FormatOpenAIREST {
			var call llm.OpenAIREST
			_ = json.Unmarshal(req.Native.Body, &call)
			key = call.Method + " " + call.Path
		}
		body, ok := replies[key]
		if !ok {
			t.Errorf("the fake host has no reply for %s", key)
		}
		evs := bodyReply("application/json", body)
		evs[0].Response.Format = req.Native.Format
		return &events{evs: evs}
	}
	src := &swapSource{}
	src.g.Store(g)
	return NewHandler(src, nil)
}

func videoReplies() map[string]string {
	return map[string]string{
		"POST videos":                  createdBody,
		"POST videos/abc123/remix":     createdBody,
		"GET videos":                   listedBody,
		llm.FormatXAIVideosRetrieve:    polledBody,
		llm.FormatXAIVideosEdits:       createdBody,
		llm.FormatXAIVideosExtensions:  createdBody,
		"GET files/f1/content":         createdBody,
		"GET files/f1":                 createdBody,
		"POST batches":                 createdBody,
		"GET videos/abc123/content":    createdBody,
		llm.FormatXAIVideosGenerations: createdBody,
	}
}

func TestVideoURLsInRepliesPointAtCore(t *testing.T) {
	h := videoReplyHandler(t, nil, videoReplies())
	created := `{"status":"pending","polling_url":"http://example.com/v1/videos/abc123","id":"abc123","extra":{"polling_url":"` + remoteVideo + `"}}`
	polled := `{"id":"abc123","status":"completed","unsigned_urls":["http://example.com/v1/videos/abc123/content?index=0","https://elsewhere.example/videos/other/content"],` +
		`"urls":["https://signed.example/videos/abc123/content?sig=1"]}`
	for _, c := range []struct {
		name, method, path, body, want string
	}{
		{"a create keeps its key order and rewrites the top-level polling_url only", http.MethodPost, "/v1/videos", `{"model":"sora-test"}`, created},
		{"a remix", http.MethodPost, "/v1/videos/abc123/remix", `{"prompt":"x"}`, created},
		{"an edit", http.MethodPost, "/v1/videos/edits", `{"model":"sora-test","prompt":"x"}`, created},
		{"an extension", http.MethodPost, "/v1/videos/extensions", `{"model":"sora-test","prompt":"x"}`, created},
		{"a poll rewrites unsigned_urls and leaves urls and another job's URL", http.MethodGet, "/v1/videos/abc123", "", polled},
		{"a list rewrites each element by its own id", http.MethodGet, "/v1/videos", "",
			`{"object":"list","data":[{"id":"abc123","polling_url":"http://example.com/v1/videos/abc123"},{"id":"zzz","polling_url":"` + remoteVideo + `"}]}`},
		{"a video's content call is not read", http.MethodGet, "/v1/videos/abc123/content", "", createdBody},
		{"a file's content", http.MethodGet, "/v1/files/f1/content", "", createdBody},
		{"a file", http.MethodGet, "/v1/files/f1", "", createdBody},
		{"a batch", http.MethodPost, "/v1/batches", `{"input_file_id":"f1"}`, createdBody},
		{"a generation", http.MethodPost, "/v1/videos/generations", `{"model":"sora-test"}`, createdBody},
	} {
		w := restCall(h, c.method, c.path, "application/json", []byte(c.body), nil)
		if w.Code != http.StatusOK || w.Body.String() != c.want {
			t.Errorf("%s: got %d %s\nwant %s", c.name, w.Code, w.Body, c.want)
		}
	}
}

func TestVideoURLsUseTheClientsScheme(t *testing.T) {
	trusted := []netip.Prefix{netip.MustParsePrefix("192.0.2.0/24")}
	for _, c := range []struct {
		name    string
		trusted []netip.Prefix
		headers map[string]string
		want    string
	}{
		{"a trusted proxy's scheme and host", trusted, map[string]string{"X-Forwarded-Proto": "https", "X-Forwarded-Host": "pluxy.example.net"}, "https://pluxy.example.net"},
		{"a proxy that is not listed sets https", nil, map[string]string{"X-Forwarded-Proto": "https"}, "https://example.com"},
		{"an unlisted proxy's host is not used", nil, map[string]string{"X-Forwarded-Proto": "https", "X-Forwarded-Host": "pluxy.example.net"}, "https://example.com"},
		{"https is read from the first entry, in any case", nil, map[string]string{"X-Forwarded-Proto": "HTTPS, http"}, "https://example.com"},
		{"http never downgrades", trusted, map[string]string{"X-Forwarded-Proto": "http"}, "http://example.com"},
		{"no header", nil, nil, "http://example.com"},
	} {
		w := restCall(videoReplyHandler(t, c.trusted, videoReplies()), http.MethodPost, "/v1/videos", "application/json", []byte(`{"model":"sora-test"}`), c.headers)
		if want := `"polling_url":"` + c.want + `/v1/videos/abc123"`; !strings.Contains(w.Body.String(), want) {
			t.Errorf("%s: %s, want %s", c.name, w.Body, want)
		}
	}
}

func TestClientOriginSchemeIsSharedWithTheGeminiUploadURL(t *testing.T) {
	for _, c := range []struct {
		name  string
		tls   bool
		proto string
		want  string
	}{
		{"behind a proxy core does not list", false, "https", "https://ai.example.test"},
		{"TLS to core itself", true, "", "https://ai.example.test"},
		{"plain", false, "", "http://ai.example.test"},
		{"a proxy that says http", true, "http", "https://ai.example.test"},
	} {
		r := httptest.NewRequest(http.MethodGet, "/", nil)
		r.Host = "ai.example.test"
		r.RemoteAddr = "203.0.113.9:1234"
		if c.tls {
			r.TLS = &tls.ConnectionState{}
		}
		if c.proto != "" {
			r.Header.Set("X-Forwarded-Proto", c.proto)
		}
		if got := clientOrigin(nil, r); got != c.want {
			t.Errorf("%s: %s, want %s", c.name, got, c.want)
		}
	}
}

func TestVideoRepliesToARequestWithoutAHostAreLeftAlone(t *testing.T) {
	h := videoReplyHandler(t, nil, videoReplies())
	r := httptest.NewRequest(http.MethodPost, "/v1/videos", strings.NewReader(`{"model":"sora-test"}`))
	r.Host = ""
	r.Header.Set("Authorization", "Bearer k")
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != http.StatusOK || w.Body.String() != createdBody {
		t.Errorf("got %d %s, want the reply as it came", w.Code, w.Body)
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
	t.Parallel()
	atTest := func(body []byte) []byte { return videoURLsAtCore(body, "http://core.test/v1") }
	b := newReplyBody("", atTest, "application/json")
	head, tail := `{"id":"x","polling_url":"https://h.example/videos/x","pad":"`+strings.Repeat("a", replyLimit), `"}`
	if got := string(b.add([]byte(head))) + string(b.add([]byte(tail))) + string(b.rest()); got != head+tail {
		t.Errorf("%d bytes came out changed, want the %d that went in", len(got), len(head+tail))
	}
	if newReplyBody("", atTest, "text/event-stream") != nil || newReplyBody("", atTest, "video/mp4") != nil {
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

func TestVideoURLsAtCoreCollectEveryMember(t *testing.T) {
	const base = "http://core.test/v1"
	for _, c := range []struct{ name, in, want string }{
		{"duplicate unsigned_urls", `{"id":"x","unsigned_urls":["https://h/videos/x/content"],"unsigned_urls":["https://h/videos/x/content?index=1"]}`,
			`{"id":"x","unsigned_urls":["http://core.test/v1/videos/x/content"],"unsigned_urls":["http://core.test/v1/videos/x/content?index=1"]}`},
		{"duplicate polling_url", `{"id":"x","polling_url":"https://h/videos/x","polling_url":"https://i/videos/x"}`,
			`{"id":"x","polling_url":"http://core.test/v1/videos/x","polling_url":"http://core.test/v1/videos/x"}`},
		{"a list is read one level deep", `{"data":[{"id":"x","polling_url":"https://h/videos/x","data":[{"id":"y","polling_url":"https://h/videos/y"}]}]}`,
			`{"data":[{"id":"x","polling_url":"http://core.test/v1/videos/x","data":[{"id":"y","polling_url":"https://h/videos/y"}]}]}`},
		{"a non-string entry", `{"id":"x","unsigned_urls":[1,null,"https://h/videos/x/content"]}`, `{"id":"x","unsigned_urls":[1,null,"http://core.test/v1/videos/x/content"]}`},
		{"a query keeps its ampersand", `{"id":"x","polling_url":"https://h/videos/x/content?a=1&b=<2>"}`, `{"id":"x","polling_url":"http://core.test/v1/videos/x/content?a=1&b=<2>"}`},
		{"a query in the host part", `{"id":"x","polling_url":"https://h?q=/videos/x"}`, `{"id":"x","polling_url":"https://h?q=/videos/x"}`},
		{"a path that climbs out", `{"id":"x","polling_url":"https://h/videos/x/../../admin"}`, `{"id":"x","polling_url":"https://h/videos/x/../../admin"}`},
		{"another call under the video", `{"id":"x","polling_url":"https://h/videos/x/remix"}`, `{"id":"x","polling_url":"https://h/videos/x/remix"}`},
		{"no scheme", `{"id":"x","polling_url":"/videos/x"}`, `{"id":"x","polling_url":"/videos/x"}`},
		{"a fragment", `{"id":"x","polling_url":"https://h/api/videos/x#top"}`, `{"id":"x","polling_url":"http://core.test/v1/videos/x#top"}`},
	} {
		if got := string(videoURLsAtCore([]byte(c.in), base)); got != c.want {
			t.Errorf("%s: got %s, want %s", c.name, got, c.want)
		}
	}
}

func TestVideoURLsAtCoreReadEscapedKeys(t *testing.T) {
	body := `{"id":"abc123","polling\u005furl":"` + remoteVideo + `"}`
	want := `{"id":"abc123","polling\u005furl":"http://core.example/v1/videos/abc123"}`
	if got := string(videoURLsAtCore([]byte(body), "http://core.example/v1")); got != want {
		t.Errorf("got %s, want %s", got, want)
	}
}
