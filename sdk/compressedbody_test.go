package sdk

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/tls"
	"encoding/hex"
	"fmt"
	"io"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/internal/zstd"
	"github.com/stdotwork/pluxy/sdk/payload"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

type receivedBody struct {
	encoding string
	sent     int
	body     string
}

func compressedUpstream(t *testing.T, refuse bool) (string, func() []receivedBody) {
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
		switch rec.encoding {
		case "gzip":
			zr, err := gzip.NewReader(bytes.NewReader(raw))
			if err != nil {
				t.Errorf("the body is not gzip: %v", err)
				return
			}
			if plain, err = io.ReadAll(zr); err != nil {
				t.Errorf("the gzip body does not decode: %v", err)
			}
		case "zstd":
			zr, err := zstd.NewReader(raw)
			if err != nil {
				t.Errorf("the body is not zstd: %v", err)
				return
			}
			if plain, err = io.ReadAll(zr); err != nil {
				t.Errorf("the zstd body does not decode: %v", err)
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

func eachCoding(t *testing.T, test func(t *testing.T, name string, with func(context.Context) context.Context)) {
	for name, with := range map[string]func(context.Context) context.Context{"gzip": WithGzipBody, "zstd": WithZstdBody} {
		t.Run(name, func(t *testing.T) { test(t, name, with) })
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

func TestLargeJSONIsCompressed(t *testing.T) {
	eachCoding(t, func(t *testing.T, coding string, with func(context.Context) context.Context) {
		incompressible := make([]byte, minCompressedBody)
		rng := rand.NewChaCha8([32]byte{1})
		_, _ = rng.Read(incompressible)
		for name, tc := range map[string]struct {
			body       string
			off        bool
			change     func(*http.Request)
			compressed bool
		}{
			"at the limit":        {body: jsonOfSize(minCompressedBody), compressed: true},
			"large":               {body: jsonOfSize(300 << 10), compressed: true},
			"below the limit":     {body: jsonOfSize(minCompressedBody - 1)},
			"not asked for":       {body: jsonOfSize(300 << 10), off: true},
			"does not compress":   {body: string(incompressible)},
			"not JSON":            {body: jsonOfSize(300 << 10), change: func(r *http.Request) { r.Header.Set("Content-Type", "text/plain") }},
			"already encoded":     {body: jsonOfSize(300 << 10), change: func(r *http.Request) { r.Header.Set("Content-Encoding", "br") }},
			"encoded as identity": {body: jsonOfSize(300 << 10), change: func(r *http.Request) { r.Header.Set("Content-Encoding", "identity") }},
			"cannot be read anew": {body: jsonOfSize(300 << 10), change: func(r *http.Request) { r.GetBody = nil }},
		} {
			t.Run(name, func(t *testing.T) {
				url, received := compressedUpstream(t, false)
				ctx := context.Background()
				if !tc.off {
					ctx = with(ctx)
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
				if (got[0].encoding == coding) != tc.compressed {
					t.Fatalf("Content-Encoding %q, want %s: %v", got[0].encoding, coding, tc.compressed)
				}
				if tc.compressed && got[0].sent > len(tc.body)/2 {
					t.Errorf("sent %d of %d bytes", got[0].sent, len(tc.body))
				}
				if header.Get("Content-Encoding") == coding {
					t.Error("the caller's headers were changed")
				}
			})
		}
	})
}

func TestRefusedCompressedBodyIsSentPlainFromThenOn(t *testing.T) {
	eachCoding(t, func(t *testing.T, coding string, with func(context.Context) context.Context) {
		url, received := compressedUpstream(t, true)
		c := NewClient()
		body := jsonOfSize(100 << 10)
		for range 2 {
			if status := sendBody(t, c, with(context.Background()), url, body, nil); status != http.StatusOK {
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
		if fmt.Sprint(encodings) != "["+coding+"  ]" {
			t.Fatalf("encodings %q, want one compressed attempt, its plain resend and a plain second request", encodings)
		}
	})
}

func TestRefusingOneCodingLeavesTheOther(t *testing.T) {
	eachCoding(t, func(t *testing.T, coding string, with func(context.Context) context.Context) {
		var got []string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.Copy(io.Discard, r.Body)
			encoding := r.Header.Get("Content-Encoding")
			got = append(got, encoding)
			if encoding == coding {
				w.WriteHeader(http.StatusUnsupportedMediaType)
			}
		}))
		t.Cleanup(srv.Close)
		other, withOther := "gzip", WithGzipBody
		if coding == "gzip" {
			other, withOther = "zstd", WithZstdBody
		}
		c, body := NewClient(), jsonOfSize(100<<10)
		for _, ctx := range []context.Context{with(context.Background()), withOther(context.Background()), with(context.Background())} {
			if status := sendBody(t, c, ctx, srv.URL, body, nil); status != http.StatusOK {
				t.Fatalf("status %d", status)
			}
		}
		if want := []string{coding, "", other, ""}; !slices.Equal(got, want) {
			t.Fatalf("encodings %q, want %q", got, want)
		}
	})
}

func answeringUpstream(t *testing.T, status func(encoding string, sent int) int) (string, func() []string) {
	t.Helper()
	var mu sync.Mutex
	var got []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		encoding := r.Header.Get("Content-Encoding")
		mu.Lock()
		got = append(got, encoding)
		code := status(encoding, len(got))
		mu.Unlock()
		w.WriteHeader(code)
		_, _ = fmt.Fprintf(w, "secret reply to %q", encoding)
	}))
	t.Cleanup(srv.Close)
	return srv.URL, func() []string {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(got)
	}
}

func captureCodingLog(t *testing.T) *bytes.Buffer {
	t.Helper()
	var b bytes.Buffer
	codingLogMu.Lock()
	defer codingLogMu.Unlock()
	original := codingLog
	codingLog = &b
	t.Cleanup(func() {
		codingLogMu.Lock()
		defer codingLogMu.Unlock()
		codingLog = original
	})
	return &b
}

func TestBadRequestIsSentOnceAndTheNextRequestGoesPlain(t *testing.T) {
	eachCoding(t, func(t *testing.T, coding string, with func(context.Context) context.Context) {
		log := captureCodingLog(t)
		url, received := answeringUpstream(t, func(encoding string, _ int) int {
			if encoding == coding {
				return http.StatusBadRequest
			}
			return http.StatusOK
		})
		c, body := NewClient(), jsonOfSize(100<<10)
		req, err := http.NewRequestWithContext(with(context.Background()), http.MethodPost, url, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		resp, err := c.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		reply, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		if want := fmt.Sprintf("secret reply to %q", coding); err != nil || resp.StatusCode != http.StatusBadRequest || string(reply) != want {
			t.Fatalf("status %d, reply %q, %v; want the 400 as the upstream sent it", resp.StatusCode, reply, err)
		}
		if got := received(); !slices.Equal(got, []string{coding}) {
			t.Fatalf("encodings %q after the 400, want one send", got)
		}
		other, withOther := "gzip", WithGzipBody
		if coding == "gzip" {
			other, withOther = "zstd", WithZstdBody
		}
		for _, ctx := range []context.Context{with(context.Background()), with(context.Background()), withOther(context.Background())} {
			if status := sendBody(t, c, ctx, url, body, nil); status != http.StatusOK {
				t.Fatalf("status %d", status)
			}
		}
		if got, want := received(), []string{coding, "", "", other}; !slices.Equal(got, want) {
			t.Fatalf("encodings %q, want %q", got, want)
		}
		want := fmt.Sprintf("upstream compression: %q answered a %s request body with status 400, so it gets uncompressed ones\n",
			strings.TrimPrefix(url, "http://"), coding)
		if log.String() != want {
			t.Fatalf("logged %q, want %q", log, want)
		}
	})
}

func TestOnlyASuccessProvesACoding(t *testing.T) {
	eachCoding(t, func(t *testing.T, coding string, with func(context.Context) context.Context) {
		captureCodingLog(t)
		for first, third := range map[int]string{
			http.StatusOK:                  coding,
			http.StatusUnauthorized:        "",
			http.StatusForbidden:           "",
			http.StatusTooManyRequests:     "",
			http.StatusInternalServerError: "",
		} {
			url, received := answeringUpstream(t, func(_ string, sent int) int {
				switch sent {
				case 1:
					return first
				case 2:
					return http.StatusBadRequest
				}
				return http.StatusOK
			})
			c, body := NewClient(), jsonOfSize(100<<10)
			for _, want := range []int{first, http.StatusBadRequest, http.StatusOK} {
				if status := sendBody(t, c, with(context.Background()), url, body, nil); status != want {
					t.Fatalf("status %d, want %d", status, want)
				}
			}
			if got, want := received(), []string{coding, coding, third}; !slices.Equal(got, want) {
				t.Errorf("a %d and then a 400: encodings %q, want %q", first, got, want)
			}
		}
	})
}

func TestUnsupportedMediaTypeCountsAfterASuccess(t *testing.T) {
	eachCoding(t, func(t *testing.T, coding string, with func(context.Context) context.Context) {
		log := captureCodingLog(t)
		url, received := answeringUpstream(t, func(encoding string, sent int) int {
			if encoding != "" && sent > 1 {
				return http.StatusUnsupportedMediaType
			}
			return http.StatusOK
		})
		c, body := NewClient(), jsonOfSize(100<<10)
		for range 3 {
			if status := sendBody(t, c, with(context.Background()), url, body, nil); status != http.StatusOK {
				t.Fatalf("status %d", status)
			}
		}
		if got, want := received(), []string{coding, coding, "", ""}; !slices.Equal(got, want) {
			t.Fatalf("encodings %q, want %q", got, want)
		}
		if strings.Count(log.String(), "status 415") != 1 {
			t.Fatalf("logged %q, want one line", log)
		}
	})
}

func TestConcurrentFirstBadRequestsAreEachSentOnce(t *testing.T) {
	eachCoding(t, func(t *testing.T, coding string, with func(context.Context) context.Context) {
		log := captureCodingLog(t)
		url, received := answeringUpstream(t, func(encoding string, _ int) int {
			if encoding != "" {
				return http.StatusBadRequest
			}
			return http.StatusOK
		})
		c, body := NewClient(), jsonOfSize(100<<10)
		var wg sync.WaitGroup
		var refused atomic.Int64
		const requests = 16
		for range requests {
			wg.Go(func() {
				if sendBody(t, c, with(context.Background()), url, body, nil) == http.StatusBadRequest {
					refused.Add(1)
				}
			})
		}
		wg.Wait()
		compressed := 0
		for _, encoding := range received() {
			if encoding == coding {
				compressed++
			}
		}
		if sent := len(received()); sent != requests || compressed == 0 || int64(compressed) != refused.Load() {
			t.Fatalf("%d sends, %d of them compressed, and %d replies of 400; want %d sends and a 400 for each compressed one", sent, compressed, refused.Load(), requests)
		}
		if strings.Count(log.String(), "\n") != 1 {
			t.Fatalf("logged %q, want one line", log)
		}
	})
}

func TestOverlappingAnswersKeepTheStrongestProof(t *testing.T) {
	const bad, ok, unsupported = http.StatusBadRequest, http.StatusOK, http.StatusUnsupportedMediaType
	eachCoding(t, func(t *testing.T, coding string, with func(context.Context) context.Context) {
		for name, tc := range map[string]struct {
			answers [2]int
			want    []string
		}{
			"a 2xx, then a 400": {[2]int{ok, bad}, []string{coding, coding, coding}},
			"a 400, then a 2xx": {[2]int{bad, ok}, []string{coding, coding, coding}},
			"a 415, then a 2xx": {[2]int{unsupported, ok}, []string{coding, coding, "", ""}},
			"a 415, then a 400": {[2]int{unsupported, bad}, []string{coding, coding, "", ""}},
		} {
			t.Run(name, func(t *testing.T) {
				captureCodingLog(t)
				var mu sync.Mutex
				var got []string
				arrived := make(chan int)
				release := [2]chan struct{}{make(chan struct{}), make(chan struct{})}
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					_, _ = io.Copy(io.Discard, r.Body)
					mu.Lock()
					n := len(got)
					got = append(got, r.Header.Get("Content-Encoding"))
					mu.Unlock()
					if n < 2 {
						arrived <- n
						<-release[n]
						w.WriteHeader(tc.answers[n])
					}
				}))
				t.Cleanup(srv.Close)
				c, body := NewClient(), jsonOfSize(100<<10)
				var seen [2]chan int
				for i := range seen {
					seen[i] = make(chan int, 1)
					go func() { seen[i] <- sendBody(t, c, with(context.Background()), srv.URL, body, nil) }()
					<-arrived
				}
				for i, answer := range tc.answers {
					close(release[i])
					want := answer
					if answer == unsupported {
						want = ok
					}
					if status := <-seen[i]; status != want {
						t.Errorf("request %d: status %d, want %d", i+1, status, want)
					}
				}
				if status := sendBody(t, c, with(context.Background()), srv.URL, body, nil); status != ok {
					t.Errorf("the next request: status %d", status)
				}
				if !slices.Equal(got, tc.want) {
					t.Fatalf("encodings %q, want %q", got, tc.want)
				}
			})
		}
	})
}

func TestARefusalThatNeverEndsDelaysNothingAndKeepsHTTP2Open(t *testing.T) {
	eachCoding(t, func(t *testing.T, _ string, with func(context.Context) context.Context) {
		captureCodingLog(t)
		var mu sync.Mutex
		clients := map[string]bool{}
		srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.Copy(io.Discard, r.Body)
			mu.Lock()
			clients[r.Proto+" "+r.RemoteAddr] = true
			mu.Unlock()
			if r.Header.Get("Content-Encoding") != "" {
				w.WriteHeader(http.StatusUnsupportedMediaType)
				_, _ = io.WriteString(w, "no")
				w.(http.Flusher).Flush()
				<-r.Context().Done()
			}
		}))
		srv.EnableHTTP2 = true
		srv.StartTLS()
		t.Cleanup(srv.Close)
		trusted := srv.Client().Transport.(*http.Transport).TLSClientConfig.RootCAs
		c := NewClient(TuneTransport(func(t *http.Transport) { t.TLSClientConfig = &tls.Config{RootCAs: trusted} }))
		ctx, cancel := context.WithTimeout(with(context.Background()), 10*time.Second)
		if status := sendBody(t, c, ctx, srv.URL, jsonOfSize(100<<10), nil); status != http.StatusOK {
			t.Fatalf("status %d", status)
		}
		cancel()
		mu.Lock()
		if len(clients) != 1 {
			t.Errorf("connections %v, want one", clients)
		}
		for client := range clients {
			if !strings.HasPrefix(client, "HTTP/2.0 ") {
				t.Errorf("connection %s, want HTTP/2.0", client)
			}
		}
		mu.Unlock()
	})
}

func TestTimeoutsCoverEachCompressedSendOnItsOwn(t *testing.T) {
	eachCoding(t, func(t *testing.T, coding string, with func(context.Context) context.Context) {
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
		if status := sendBody(t, NewClient(), with(ctx), srv.URL, jsonOfSize(100<<10), nil); status != http.StatusOK {
			t.Fatalf("status %d", status)
		}
		if first, second, more := <-sends, <-sends, len(sends); first != coding || second != "" || more != 0 {
			t.Fatalf("sent with Content-Encoding %q, then %q, then %d more times; want %s, then plain", first, second, more, coding)
		}
	})
}

func TestHeaderLimitWaitsForACompressedUpload(t *testing.T) {
	const (
		limit = 500 * time.Millisecond
		chunk = 16 << 10
		pause = 5 * time.Millisecond
	)
	random := make([]byte, 4<<20)
	_, _ = rand.NewChaCha8([32]byte{}).Read(random)
	body := `{"text":"` + hex.EncodeToString(random) + `"}`
	eachCoding(t, func(t *testing.T, coding string, with func(context.Context) context.Context) {
		for _, p := range uploadProtocols {
			t.Run(p.name, func(t *testing.T) {
				srv, tr := p.start(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					start, buf := time.Now(), make([]byte, chunk)
					for {
						if _, err := io.ReadFull(r.Body, buf); err != nil {
							break
						}
						if time.Since(start) < 2*limit {
							time.Sleep(pause)
						}
					}
					if took := time.Since(start); took < 2*limit || r.Header.Get("Content-Encoding") != coding {
						t.Errorf("a %q body arrived in %s, want a %s one that takes over twice the %s limit", r.Header.Get("Content-Encoding"), took, coding, limit)
					}
				}))
				defer srv.Close()
				ctx := callCtx("acct", true, &protocol.Timeouts{HeaderMS: msPtr(limit.Milliseconds())})
				if status := sendBody(t, &http.Client{Transport: Upstream(tr)}, with(ctx), srv.URL, body, nil); status != http.StatusOK {
					t.Fatalf("status %d", status)
				}
			})
		}
	})
}

func TestCompressionComesAfterPayloadRulesAndCaptureStaysReadable(t *testing.T) {
	eachCoding(t, func(t *testing.T, coding string, with func(context.Context) context.Context) {
		url, received := compressedUpstream(t, false)
		body := jsonOfSize(100 << 10)
		rules := &payload.Rules{Override: []payload.Rule{{Models: []payload.Model{{}}, Params: map[string]any{"added": true}}}}
		ruled, _ := payload.Apply(rules, []byte(body), payload.Input{Selected: true})
		want := string(ruled)
		if !strings.Contains(want, `"added"`) {
			t.Fatal("the payload rule changed nothing")
		}
		ctx, capture := withUpstreamInfo(context.Background(), protocol.Call{Op: protocol.OpGenerate, Capture: true, Payload: rules})
		sendBody(t, NewClient(), with(ctx), url, body, nil)
		got := received()
		if len(got) != 1 || got[0].encoding != coding || got[0].body != want {
			t.Fatalf("the upstream got %d requests, want one compressed body with the payload rule applied", len(got))
		}
		d := capture.take()
		if d == nil || len(d.Upstream) != 1 {
			t.Fatal("nothing captured")
		}
		r := d.Upstream[0].Request
		if r.BodySize != int64(len(want)) || r.BodyStopped || !strings.HasPrefix(want, r.Body) || !strings.HasSuffix(want, r.BodyEnd) {
			t.Fatalf("captured %d bytes (stopped: %v) starting %.40q, want the %d plain bytes", r.BodySize, r.BodyStopped, r.Body, len(want))
		}
	})
}

func TestConcurrentCompressedRequestsKeepTheirOwnBodies(t *testing.T) {
	eachCoding(t, func(t *testing.T, coding string, with func(context.Context) context.Context) {
		url, received := compressedUpstream(t, false)
		c := NewClient()
		var wg sync.WaitGroup
		want := map[string]bool{}
		for i := range 16 {
			body := fmt.Sprintf(`{"n":%d,"text":%q}`, i, strings.Repeat(fmt.Sprintf("words of %d ", i), 5000))
			want[body] = true
			wg.Go(func() { sendBody(t, c, with(context.Background()), url, body, nil) })
		}
		wg.Wait()
		for _, r := range received() {
			if r.encoding != coding || !want[r.body] {
				t.Fatal("a request arrived with another request's body, or uncompressed")
			}
			delete(want, r.body)
		}
		if len(want) != 0 {
			t.Fatalf("%d bodies never arrived", len(want))
		}
	})
}
