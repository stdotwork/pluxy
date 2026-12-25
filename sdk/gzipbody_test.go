package sdk

import (
	"bytes"
	"compress/gzip"
	"context"
	"fmt"
	"io"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/sdk/payload"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

type receivedBody struct {
	encoding string
	sent     int
	body     string
}

func gzipUpstream(t *testing.T, refuse bool) (string, func() []receivedBody) {
	t.Helper()
	var mu sync.Mutex
	var got []receivedBody
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, err := io.ReadAll(r.Body)
		if err != nil || int64(len(raw)) != r.ContentLength {
			t.Errorf("read %d bytes of a Content-Length of %d: %v", len(raw), r.ContentLength, err)
		}
		rec := receivedBody{encoding: r.Header.Get("Content-Encoding"), sent: len(raw)}
		plain := raw
		if rec.encoding == "gzip" {
			zr, err := gzip.NewReader(bytes.NewReader(raw))
			if err != nil {
				t.Errorf("the body is not gzip: %v", err)
				return
			}
			if plain, err = io.ReadAll(zr); err != nil {
				t.Errorf("the gzip body does not decode: %v", err)
			}
		}
		rec.body = string(plain)
		mu.Lock()
		got = append(got, rec)
		mu.Unlock()
		if refuse && rec.encoding != "" {
			w.WriteHeader(http.StatusUnsupportedMediaType)
		}
	}))
	t.Cleanup(srv.Close)
	return srv.URL, func() []receivedBody {
		mu.Lock()
		defer mu.Unlock()
		return got
	}
}

func jsonOfSize(n int) string {
	const open, end = `{"text":"`, `"}`
	return open + strings.Repeat("the same words ", n/15+1)[:n-len(open)-len(end)] + end
}

func sendBody(t *testing.T, c *http.Client, ctx context.Context, url, body string, change func(*http.Request)) int {
	t.Helper()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	if change != nil {
		change(req)
	}
	resp, err := c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	return resp.StatusCode
}

func TestGzipBodyCompressesLargeJSON(t *testing.T) {
	incompressible := make([]byte, minGzipBody)
	rng := rand.NewChaCha8([32]byte{1})
	_, _ = rng.Read(incompressible)
	for name, tc := range map[string]struct {
		body   string
		off    bool
		change func(*http.Request)
		gzip   bool
	}{
		"at the limit":        {body: jsonOfSize(minGzipBody), gzip: true},
		"large":               {body: jsonOfSize(300 << 10), gzip: true},
		"below the limit":     {body: jsonOfSize(minGzipBody - 1)},
		"not asked for":       {body: jsonOfSize(300 << 10), off: true},
		"does not compress":   {body: string(incompressible)},
		"not JSON":            {body: jsonOfSize(300 << 10), change: func(r *http.Request) { r.Header.Set("Content-Type", "text/plain") }},
		"already encoded":     {body: jsonOfSize(300 << 10), change: func(r *http.Request) { r.Header.Set("Content-Encoding", "br") }},
		"encoded as identity": {body: jsonOfSize(300 << 10), change: func(r *http.Request) { r.Header.Set("Content-Encoding", "identity") }},
		"cannot be read anew": {body: jsonOfSize(300 << 10), change: func(r *http.Request) { r.GetBody = nil }},
	} {
		t.Run(name, func(t *testing.T) {
			url, received := gzipUpstream(t, false)
			ctx := context.Background()
			if !tc.off {
				ctx = WithGzipBody(ctx)
			}
			var header http.Header
			sendBody(t, NewClient(), ctx, url, tc.body, func(r *http.Request) {
				if tc.change != nil {
					tc.change(r)
				}
				header = r.Header
			})
			got := received()
			if len(got) != 1 || got[0].body != tc.body {
				t.Fatalf("the upstream got %d requests, or another body", len(got))
			}
			if (got[0].encoding == "gzip") != tc.gzip {
				t.Fatalf("Content-Encoding %q, want gzip: %v", got[0].encoding, tc.gzip)
			}
			if tc.gzip && got[0].sent > len(tc.body)/2 {
				t.Errorf("sent %d of %d bytes", got[0].sent, len(tc.body))
			}
			if header.Get("Content-Encoding") == "gzip" {
				t.Error("the caller's headers were changed")
			}
		})
	}
}

func TestGzipBodyRefusedIsSentPlainFromThenOn(t *testing.T) {
	url, received := gzipUpstream(t, true)
	c := NewClient()
	body := jsonOfSize(100 << 10)
	for range 2 {
		if status := sendBody(t, c, WithGzipBody(context.Background()), url, body, nil); status != http.StatusOK {
			t.Fatalf("status %d", status)
		}
	}
	var encodings []string
	for _, r := range received() {
		if r.body != body {
			t.Fatal("the upstream got another body")
		}
		encodings = append(encodings, r.encoding)
	}
	if fmt.Sprint(encodings) != "[gzip  ]" {
		t.Fatalf("encodings %q, want one gzip attempt, its plain resend and a plain second request", encodings)
	}
}

func TestGzipBodyTimeoutsCoverEachSendOnItsOwn(t *testing.T) {
	const limit, answer = 500 * time.Millisecond, 300 * time.Millisecond
	sends := make(chan string, 4)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sends <- r.Header.Get("Content-Encoding")
		_, _ = io.Copy(io.Discard, r.Body)
		time.Sleep(answer)
		if r.Header.Get("Content-Encoding") != "" {
			w.WriteHeader(http.StatusUnsupportedMediaType)
		}
	}))
	t.Cleanup(srv.Close)
	ctx := callCtx("acct", true, &protocol.Timeouts{HeaderMS: msPtr(limit.Milliseconds())})
	if status := sendBody(t, NewClient(), WithGzipBody(ctx), srv.URL, jsonOfSize(100<<10), nil); status != http.StatusOK {
		t.Fatalf("status %d", status)
	}
	if first, second, more := <-sends, <-sends, len(sends); first != "gzip" || second != "" || more != 0 {
		t.Fatalf("sent with Content-Encoding %q, then %q, then %d more times; want gzip, then plain", first, second, more)
	}
}

func TestGzipBodyComesAfterPayloadRulesAndCaptureStaysReadable(t *testing.T) {
	url, received := gzipUpstream(t, false)
	body := jsonOfSize(100 << 10)
	rules := &payload.Rules{Override: []payload.Rule{{Models: []payload.Model{{}}, Params: map[string]any{"added": true}}}}
	ruled, _ := payload.Apply(rules, []byte(body), payload.Input{Selected: true})
	want := string(ruled)
	if !strings.Contains(want, `"added"`) {
		t.Fatal("the payload rule changed nothing")
	}
	ctx, capture := withUpstreamInfo(context.Background(), protocol.Call{Op: protocol.OpGenerate, Capture: true, Payload: rules})
	sendBody(t, NewClient(), WithGzipBody(ctx), url, body, nil)
	got := received()
	if len(got) != 1 || got[0].encoding != "gzip" || got[0].body != want {
		t.Fatalf("the upstream got %d requests, want one gzip body with the payload rule applied", len(got))
	}
	d := capture.take()
	if d == nil || len(d.Upstream) != 1 {
		t.Fatal("nothing captured")
	}
	r := d.Upstream[0].Request
	if r.BodySize != int64(len(want)) || r.BodyStopped || !strings.HasPrefix(want, r.Body) || !strings.HasSuffix(want, r.BodyEnd) {
		t.Fatalf("captured %d bytes (stopped: %v) starting %.40q, want the %d plain bytes", r.BodySize, r.BodyStopped, r.Body, len(want))
	}
}

func TestGzipBodyConcurrentRequestsKeepTheirOwnBodies(t *testing.T) {
	url, received := gzipUpstream(t, false)
	c := NewClient()
	var wg sync.WaitGroup
	want := map[string]bool{}
	for i := range 16 {
		body := fmt.Sprintf(`{"n":%d,"text":%q}`, i, strings.Repeat(fmt.Sprintf("words of %d ", i), 5000))
		want[body] = true
		wg.Go(func() { sendBody(t, c, WithGzipBody(context.Background()), url, body, nil) })
	}
	wg.Wait()
	for _, r := range received() {
		if r.encoding != "gzip" || !want[r.body] {
			t.Fatal("a request arrived with another request's body, or uncompressed")
		}
		delete(want, r.body)
	}
	if len(want) != 0 {
		t.Fatalf("%d bodies never arrived", len(want))
	}
}
