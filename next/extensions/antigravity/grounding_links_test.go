package main

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/next/extensions/antigravity/agtest"
	"github.com/stdotwork/pluxy/next/format/openairesponses"
	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
	"github.com/stdotwork/pluxy/next/sdk"
)

func useGroundingRedirectHost(t *testing.T, scheme, host string) {
	t.Helper()
	oldScheme, oldHost := groundingRedirectScheme, groundingRedirectHost
	groundingRedirectScheme, groundingRedirectHost = scheme, host
	t.Cleanup(func() {
		groundingRedirectScheme, groundingRedirectHost = oldScheme, oldHost
	})
}

func useGroundingRedirectServer(t *testing.T, srv *httptest.Server) {
	t.Helper()
	u, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	useGroundingRedirectHost(t, u.Scheme, u.Host)
}

func useGroundingRedirectTimeout(t *testing.T, d time.Duration) {
	t.Helper()
	old := groundingRedirectTimeout
	groundingRedirectTimeout = d
	t.Cleanup(func() {
		groundingRedirectTimeout = old
	})
}

func webSearchRequest(t *testing.T) llm.Request {
	t.Helper()
	body := `{
		"model": "gemini-3.8-flash-high",
		"input": "latest go docs",
		"tools": [{"type": "web_search"}]
	}`
	req, err := openairesponses.ParseRequest([]byte(body))
	if err != nil {
		t.Fatal(err)
	}
	return req
}

func groundedReplyJSON(chunks []map[string]any, supports []map[string]any) []byte {
	resp := map[string]any{
		"response": map[string]any{
			"candidates": []any{
				map[string]any{
					"content": map[string]any{
						"role":  "model",
						"parts": []any{map[string]any{"text": "Hello world"}},
					},
					"finishReason": "STOP",
					"groundingMetadata": map[string]any{
						"webSearchQueries":  []string{"go docs"},
						"groundingChunks":   chunks,
						"groundingSupports": supports,
					},
				},
			},
			"usageMetadata": map[string]any{
				"promptTokenCount":     5,
				"candidatesTokenCount": 2,
			},
			"modelVersion": "gemini-3.8-flash-high",
		},
	}
	raw, _ := json.Marshal(resp)
	return raw
}

func collectCitationsAndSources(events []llm.Event) ([]llm.Citation, []llm.Source) {
	var citations []llm.Citation
	var sources []llm.Source
	for _, ev := range events {
		if ev.Type == llm.EventItemEnd && len(ev.Citations) > 0 {
			citations = append(citations, ev.Citations...)
		}
		if ev.Type == llm.EventFinish && len(ev.Sources) > 0 {
			sources = append(sources, ev.Sources...)
		}
	}
	return citations, sources
}

func runGroundedReply(t *testing.T, req llm.Request, reply []byte) []llm.Event {
	t.Helper()
	srv := agtest.New(t)
	srv.Generate = func(w http.ResponseWriter, r *http.Request, upstream agtest.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(reply)
	}
	access, refresh := srv.Grant()
	account := protocol.Account{ID: "grounding", Settings: srv.Settings(), Credential: signedIn(access, refresh)}
	var c collect
	if err := generateTo(context.Background(), sdk.Call{Account: account, Request: req}, &c); err != nil {
		t.Fatalf("generateTo: %v", err)
	}
	return c.events
}

func TestGroundingRedirectLinksResolvedAndFailedKept(t *testing.T) {
	var badMethod atomic.Bool
	redirectSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodHead {
			badMethod.Store(true)
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		switch r.URL.Path {
		case "/grounding-api-redirect/ok":
			w.Header().Set("Location", "https://go.dev/doc/")
			w.WriteHeader(http.StatusFound)
		case "/grounding-api-redirect/missing":
			w.WriteHeader(http.StatusNotFound)
		default:
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
	t.Cleanup(redirectSrv.Close)
	useGroundingRedirectServer(t, redirectSrv)

	okLink := redirectSrv.URL + "/grounding-api-redirect/ok"
	missingLink := redirectSrv.URL + "/grounding-api-redirect/missing"
	reply := groundedReplyJSON(
		[]map[string]any{
			{"web": map[string]any{"uri": okLink, "title": "Go Docs"}},
			{"web": map[string]any{"uri": missingLink, "title": "Missing"}},
		},
		[]map[string]any{
			{
				"segment":               map[string]any{"startIndex": 0, "endIndex": 11, "text": "Hello world"},
				"groundingChunkIndices": []int{0, 1},
			},
		},
	)

	events := runGroundedReply(t, webSearchRequest(t), reply)
	if badMethod.Load() {
		t.Fatal("redirect server received a non-HEAD request")
	}

	citations, sources := collectCitationsAndSources(events)
	if len(citations) != 2 || citations[0].URL != "https://go.dev/doc/" || citations[1].URL != missingLink {
		t.Fatalf("citations = %+v, want [https://go.dev/doc/, %s]", citations, missingLink)
	}
	if len(sources) != 2 || sources[0].URL != "https://go.dev/doc/" || sources[1].URL != missingLink {
		t.Fatalf("sources = %+v, want [https://go.dev/doc/, %s]", sources, missingLink)
	}
}

func startGenerateDispatcher(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "ag-*")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	socket := filepath.Join(dir, "ext.sock")
	inR, inW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	outR, outW, err := os.Pipe()
	if err != nil {
		inR.Close()
		inW.Close()
		t.Fatal(err)
	}
	t.Setenv(protocol.EnvProtocolVersions, strconv.Itoa(protocol.Version))
	t.Setenv(protocol.EnvSocket, socket)
	oldIn, oldOut := os.Stdin, os.Stdout
	os.Stdin, os.Stdout = inR, outW
	restored := false
	restore := func() {
		if !restored {
			os.Stdin, os.Stdout, restored = oldIn, oldOut, true
		}
	}
	defer restore()

	done := make(chan error, 1)
	go func() {
		done <- sdk.Serve(sdk.Extension{
			ID:       id,
			Version:  version,
			Generate: generate,
		})
	}()

	type handshake struct {
		line string
		err  error
	}
	lines := make(chan handshake, 1)
	go func() {
		line, err := bufio.NewReader(outR).ReadString('\n')
		lines <- handshake{line, err}
	}()
	var line string
	select {
	case h := <-lines:
		line, err = h.line, h.err
	case err = <-done:
		restore()
		outW.Close()
		outR.Close()
		inW.Close()
		inR.Close()
		t.Fatalf("sdk.Serve returned before its handshake: %v", err)
	case <-time.After(10 * time.Second):
		restore()
		t.Fatal("no sdk handshake within 10s")
	}
	restore()
	outR.Close()
	outW.Close()
	if err != nil || !strings.Contains(line, socket) {
		inW.Close()
		<-done
		inR.Close()
		t.Fatalf("sdk handshake %q: %v", line, err)
	}
	t.Cleanup(func() {
		inW.Close()
		<-done
		inR.Close()
	})
	return socket
}

func TestGroundingRedirectLookupUsesProxyWithoutAccountHeaders(t *testing.T) {
	const redirectHost = "redirect.invalid"
	useGroundingRedirectHost(t, "http", redirectHost)

	redirectLink := "http://" + redirectHost + "/grounding-api-redirect/proxied"
	reply := groundedReplyJSON(
		[]map[string]any{
			{"web": map[string]any{"uri": redirectLink, "title": "Go Docs"}},
		},
		[]map[string]any{
			{
				"segment":               map[string]any{"startIndex": 0, "endIndex": 11, "text": "Hello world"},
				"groundingChunkIndices": []int{0},
			},
		},
	)

	srv := agtest.New(t)
	srv.Generate = func(w http.ResponseWriter, r *http.Request, upstream agtest.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(reply)
	}

	var mu sync.Mutex
	var postAuth, postSecret string
	var redirectHits int
	var redirectMethod, redirectURL, redirectAuth, redirectSecret string
	forwarder := &http.Transport{}
	t.Cleanup(forwarder.CloseIdleConnections)

	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host == redirectHost {
			mu.Lock()
			redirectHits++
			redirectMethod = r.Method
			redirectURL = r.URL.String()
			redirectAuth = r.Header.Get("Authorization")
			redirectSecret = r.Header.Get("X-Account-Secret")
			mu.Unlock()
			w.Header().Set("Location", "https://go.dev/doc/")
			w.WriteHeader(http.StatusFound)
			return
		}
		mu.Lock()
		postAuth = r.Header.Get("Authorization")
		postSecret = r.Header.Get("X-Account-Secret")
		mu.Unlock()
		outReq := r.Clone(r.Context())
		outReq.RequestURI = ""
		resp, err := forwarder.RoundTrip(outReq)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		defer resp.Body.Close()
		for k, vals := range resp.Header {
			for _, v := range vals {
				w.Header().Add(k, v)
			}
		}
		w.WriteHeader(resp.StatusCode)
		_, _ = io.Copy(w, resp.Body)
	}))
	t.Cleanup(proxy.Close)

	socket := startGenerateDispatcher(t)
	access, refresh := srv.Grant()
	req := webSearchRequest(t)

	conn, err := net.Dial("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()

	call := protocol.Call{
		Type: protocol.TypeCall,
		ID:   "g",
		Op:   protocol.OpGenerate,
		Account: &protocol.Account{
			ID:         "a",
			ProxyURL:   proxy.URL,
			Headers:    map[string]string{"X-Account-Secret": "for-cloud-code-only"},
			Settings:   srv.Settings(),
			Credential: signedIn(access, refresh),
		},
		Request: &req,
	}
	if err := protocol.WriteFrame(conn, call); err != nil {
		t.Fatal(err)
	}

	var events []llm.Event
	for {
		var ev llm.Event
		if err := protocol.ReadFrame(conn, &ev); err != nil {
			t.Fatal(err)
		}
		events = append(events, ev)
		if ev.Terminal() {
			break
		}
	}

	mu.Lock()
	defer mu.Unlock()
	if postAuth == "" || postSecret != "for-cloud-code-only" {
		t.Fatalf("upstream POST saw Authorization=%q X-Account-Secret=%q, want both set", postAuth, postSecret)
	}
	if redirectHits != 1 {
		t.Fatalf("proxy saw %d redirect requests, want 1", redirectHits)
	}
	if redirectMethod != http.MethodHead || redirectURL != redirectLink {
		t.Errorf("proxy redirect = %s %q, want HEAD %q", redirectMethod, redirectURL, redirectLink)
	}
	if redirectAuth != "" || redirectSecret != "" {
		t.Errorf("redirect HEAD leaked headers: Authorization=%q X-Account-Secret=%q", redirectAuth, redirectSecret)
	}

	citations, sources := collectCitationsAndSources(events)
	if len(citations) != 1 || citations[0].URL != "https://go.dev/doc/" {
		t.Errorf("citations = %+v, want https://go.dev/doc/", citations)
	}
	if len(sources) != 1 || sources[0].URL != "https://go.dev/doc/" {
		t.Errorf("sources = %+v, want https://go.dev/doc/", sources)
	}
}

func TestGroundingRedirectDeduplicatesAcrossCitationsAndSources(t *testing.T) {
	var hits atomic.Int32
	redirectSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Location", "https://go.dev/doc/")
		w.WriteHeader(http.StatusFound)
	}))
	t.Cleanup(redirectSrv.Close)
	useGroundingRedirectServer(t, redirectSrv)

	link := redirectSrv.URL + "/grounding-api-redirect/shared"
	reply := groundedReplyJSON(
		[]map[string]any{
			{"web": map[string]any{"uri": link, "title": "Go Docs"}},
		},
		[]map[string]any{
			{
				"segment":               map[string]any{"startIndex": 0, "endIndex": 5, "text": "Hello"},
				"groundingChunkIndices": []int{0},
			},
			{
				"segment":               map[string]any{"startIndex": 6, "endIndex": 11, "text": "world"},
				"groundingChunkIndices": []int{0},
			},
		},
	)

	events := runGroundedReply(t, webSearchRequest(t), reply)
	if n := hits.Load(); n != 1 {
		t.Fatalf("redirect server saw %d HEAD requests, want 1", n)
	}
	citations, sources := collectCitationsAndSources(events)
	if len(citations) != 2 || citations[0].URL != "https://go.dev/doc/" || citations[1].URL != "https://go.dev/doc/" {
		t.Errorf("citations = %+v, want both resolved to https://go.dev/doc/", citations)
	}
	if len(sources) != 1 || sources[0].URL != "https://go.dev/doc/" {
		t.Errorf("sources = %+v, want resolved to https://go.dev/doc/", sources)
	}
}

func TestGroundingRedirectSkipsOtherHostsAndNonWebSearchCalls(t *testing.T) {
	var redirectHits atomic.Int32
	redirectSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		redirectHits.Add(1)
		w.Header().Set("Location", "https://go.dev/doc/")
		w.WriteHeader(http.StatusFound)
	}))
	t.Cleanup(redirectSrv.Close)
	useGroundingRedirectServer(t, redirectSrv)

	var otherHits atomic.Int32
	otherSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		otherHits.Add(1)
		w.Header().Set("Location", "https://go.dev/doc/")
		w.WriteHeader(http.StatusFound)
	}))
	t.Cleanup(otherSrv.Close)

	t.Run("other host and non-redirect path", func(t *testing.T) {
		otherHostLink := otherSrv.URL + "/grounding-api-redirect/other"
		otherPathLink := redirectSrv.URL + "/other/path"
		reply := groundedReplyJSON(
			[]map[string]any{
				{"web": map[string]any{"uri": otherHostLink, "title": "Other Host"}},
				{"web": map[string]any{"uri": otherPathLink, "title": "Other Path"}},
			},
			[]map[string]any{
				{
					"segment":               map[string]any{"startIndex": 0, "endIndex": 11, "text": "Hello world"},
					"groundingChunkIndices": []int{0, 1},
				},
			},
		)
		events := runGroundedReply(t, webSearchRequest(t), reply)
		if redirectHits.Load() != 0 || otherHits.Load() != 0 {
			t.Fatalf("hits = (redirect=%d, other=%d), want (0, 0)", redirectHits.Load(), otherHits.Load())
		}
		citations, sources := collectCitationsAndSources(events)
		if len(citations) != 2 || citations[0].URL != otherHostLink || citations[1].URL != otherPathLink {
			t.Errorf("citations = %+v, want unchanged", citations)
		}
		if len(sources) != 2 || sources[0].URL != otherHostLink || sources[1].URL != otherPathLink {
			t.Errorf("sources = %+v, want unchanged", sources)
		}
	})

	t.Run("native Gemini passthrough", func(t *testing.T) {
		redirectLink := redirectSrv.URL + "/grounding-api-redirect/pass"
		reply := groundedReplyJSON(
			[]map[string]any{
				{"web": map[string]any{"uri": redirectLink, "title": "Pass"}},
			},
			[]map[string]any{
				{
					"segment":               map[string]any{"startIndex": 0, "endIndex": 11, "text": "Hello world"},
					"groundingChunkIndices": []int{0},
				},
			},
		)
		nativeReq := llm.Request{
			Model: "gemini-3.8-flash-high",
			Native: &llm.Native{
				Format: llm.FormatGeminiGenerate,
				Body:   json.RawMessage(`{"contents":[{"role":"user","parts":[{"text":"latest go docs"}]}],"tools":[{"googleSearch":{}}]}`),
			},
		}
		events := runGroundedReply(t, nativeReq, reply)
		if redirectHits.Load() != 0 {
			t.Fatalf("passthrough call made %d redirect lookups, want 0", redirectHits.Load())
		}
		citations, sources := collectCitationsAndSources(events)
		if len(citations) != 1 || citations[0].URL != redirectLink {
			t.Errorf("citations = %+v, want unchanged %s", citations, redirectLink)
		}
		if len(sources) != 1 || sources[0].URL != redirectLink {
			t.Errorf("sources = %+v, want unchanged %s", sources, redirectLink)
		}
	})
}

func TestGroundingRedirectHangingServerKeepsOriginalLink(t *testing.T) {
	release := make(chan struct{})
	entered := make(chan struct{}, 2)
	hangingSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		entered <- struct{}{}
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	t.Cleanup(func() {
		close(release)
		hangingSrv.Close()
	})
	useGroundingRedirectServer(t, hangingSrv)
	useGroundingRedirectTimeout(t, 50*time.Millisecond)

	link := hangingSrv.URL + "/grounding-api-redirect/slow"
	reply := groundedReplyJSON(
		[]map[string]any{
			{"web": map[string]any{"uri": link, "title": "Slow"}},
		},
		[]map[string]any{
			{
				"segment":               map[string]any{"startIndex": 0, "endIndex": 11, "text": "Hello world"},
				"groundingChunkIndices": []int{0},
			},
		},
	)

	start := time.Now()
	events := runGroundedReply(t, webSearchRequest(t), reply)
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("hanging redirect took %v, want fast timeout", elapsed)
	}
	<-entered
	if extra := len(entered); extra != 0 {
		t.Fatalf("hanging server saw %d more lookups, want 1 in all", extra)
	}
	citations, sources := collectCitationsAndSources(events)
	if len(citations) != 1 || citations[0].URL != link {
		t.Errorf("citations = %+v, want original %s", citations, link)
	}
	if len(sources) != 1 || sources[0].URL != link {
		t.Errorf("sources = %+v, want original %s", sources, link)
	}
}

func TestGroundingRedirectCapAndInvalidLocations(t *testing.T) {
	var hits atomic.Int32
	redirectSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		switch r.URL.Path {
		case "/grounding-api-redirect/relative":
			w.Header().Set("Location", "/local/path")
			w.WriteHeader(http.StatusFound)
		case "/grounding-api-redirect/bad-scheme":
			w.Header().Set("Location", "javascript:alert(1)")
			w.WriteHeader(http.StatusFound)
		case "/grounding-api-redirect/credentials":
			w.Header().Set("Location", "https://user:secret@example.com/")
			w.WriteHeader(http.StatusFound)
		case "/grounding-api-redirect/script-with-host":
			w.Header().Set("Location", "javascript://example.com/%0Aalert(1)")
			w.WriteHeader(http.StatusFound)
		case "/grounding-api-redirect/no-host":
			w.Header().Set("Location", "https:///x")
			w.WriteHeader(http.StatusFound)
		case "/grounding-api-redirect/plain-http":
			w.Header().Set("Location", "http://example.com/plain")
			w.WriteHeader(http.StatusFound)
		case "/grounding-api-redirect/not-a-redirect":
			w.Header().Set("Location", "https://example.com/ok-but-200")
			w.WriteHeader(http.StatusOK)
		case "/grounding-api-redirect/too-long":
			w.Header().Set("Location", "https://example.com/"+strings.Repeat("a", maxGroundingTargetLen))
			w.WriteHeader(http.StatusFound)
		default:
			idx := strings.TrimPrefix(r.URL.Path, "/grounding-api-redirect/")
			w.Header().Set("Location", "https://example.com/"+idx)
			w.WriteHeader(http.StatusFound)
		}
	}))
	t.Cleanup(redirectSrv.Close)
	useGroundingRedirectServer(t, redirectSrv)

	t.Run("caps at 16 distinct links", func(t *testing.T) {
		hits.Store(0)
		var chunks []map[string]any
		var indices []int
		for i := range maxGroundingRedirectLookups + 2 {
			u := fmt.Sprintf("%s/grounding-api-redirect/%d", redirectSrv.URL, i)
			chunks = append(chunks, map[string]any{"web": map[string]any{"uri": u, "title": fmt.Sprintf("T%d", i)}})
			indices = append(indices, i)
		}
		reply := groundedReplyJSON(chunks, []map[string]any{
			{
				"segment":               map[string]any{"startIndex": 0, "endIndex": 11, "text": "Hello world"},
				"groundingChunkIndices": indices,
			},
		})
		events := runGroundedReply(t, webSearchRequest(t), reply)
		if got := hits.Load(); got != maxGroundingRedirectLookups {
			t.Fatalf("redirect lookups = %d, want %d", got, maxGroundingRedirectLookups)
		}
		_, sources := collectCitationsAndSources(events)
		if len(sources) != maxGroundingRedirectLookups+2 {
			t.Fatalf("sources count = %d, want %d", len(sources), maxGroundingRedirectLookups+2)
		}
		for i := range maxGroundingRedirectLookups {
			want := fmt.Sprintf("https://example.com/%d", i)
			if sources[i].URL != want {
				t.Errorf("source[%d] = %q, want %q", i, sources[i].URL, want)
			}
		}
		for i := maxGroundingRedirectLookups; i < maxGroundingRedirectLookups+2; i++ {
			want := fmt.Sprintf("%s/grounding-api-redirect/%d", redirectSrv.URL, i)
			if sources[i].URL != want {
				t.Errorf("source[%d] = %q, want unchanged %q", i, sources[i].URL, want)
			}
		}
	})

	t.Run("keeps the link unless Location is an absolute https URL of sane length", func(t *testing.T) {
		hits.Store(0)
		var links []string
		var chunks []map[string]any
		var indices []int
		for i, name := range []string{"relative", "bad-scheme", "credentials", "script-with-host", "no-host", "plain-http", "not-a-redirect", "too-long"} {
			link := redirectSrv.URL + "/grounding-api-redirect/" + name
			links = append(links, link)
			chunks = append(chunks, map[string]any{"web": map[string]any{"uri": link, "title": name}})
			indices = append(indices, i)
		}
		reply := groundedReplyJSON(chunks, []map[string]any{
			{
				"segment":               map[string]any{"startIndex": 0, "endIndex": 11, "text": "Hello world"},
				"groundingChunkIndices": indices,
			},
		})
		events := runGroundedReply(t, webSearchRequest(t), reply)
		if got := int(hits.Load()); got != len(links) {
			t.Errorf("redirect lookups = %d, want %d", got, len(links))
		}
		_, sources := collectCitationsAndSources(events)
		if len(sources) != len(links) {
			t.Fatalf("sources = %+v, want %d", sources, len(links))
		}
		for i, link := range links {
			if sources[i].URL != link {
				t.Errorf("source[%d] = %q, want unchanged %q", i, sources[i].URL, link)
			}
		}
	})
}

func TestGroundingLookupsStayUnderTheIdleLimit(t *testing.T) {
	useGroundingRedirectTimeout(t, time.Second)
	hanging := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { <-r.Context().Done() }))
	t.Cleanup(hanging.Close)
	useGroundingRedirectServer(t, hanging)
	link := hanging.URL + "/grounding-api-redirect/slow"
	gm := map[string]any{
		"groundingChunks": []any{map[string]any{"web": map[string]any{"uri": link, "title": "Slow"}}},
		"groundingSupports": []any{map[string]any{
			"segment":               map[string]any{"startIndex": 0, "endIndex": 11, "text": "Hello world"},
			"groundingChunkIndices": []int{0},
		}},
	}
	chunk := func(resp map[string]any) []byte {
		raw, _ := json.Marshal(map[string]any{"response": resp})
		return []byte("data: " + string(raw) + "\n\n")
	}
	srv := agtest.New(t)
	srv.Generate = func(w http.ResponseWriter, r *http.Request, upstream agtest.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		fl := w.(http.Flusher)
		_, _ = w.Write(chunk(map[string]any{"candidates": []any{map[string]any{"content": map[string]any{"role": "model", "parts": []any{map[string]any{"text": "Hello world"}}}}}}))
		fl.Flush()
		_, _ = w.Write(chunk(map[string]any{"candidates": []any{map[string]any{"content": map[string]any{"role": "model", "parts": []any{}}, "finishReason": "STOP", "groundingMetadata": gm}}}))
		fl.Flush()
		time.Sleep(50 * time.Millisecond)
		_, _ = w.Write(chunk(map[string]any{"usageMetadata": map[string]any{"promptTokenCount": 5, "candidatesTokenCount": 2}}))
		fl.Flush()
	}
	socket := startGenerateDispatcher(t)
	access, refresh := srv.Grant()
	req := webSearchRequest(t)
	req.Stream = true
	conn, err := net.Dial("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	idle := int64(300)
	call := protocol.Call{Type: protocol.TypeCall, ID: "g", Op: protocol.OpGenerate,
		Account: &protocol.Account{ID: "a", Settings: srv.Settings(), Credential: signedIn(access, refresh), Timeouts: &protocol.Timeouts{IdleMS: &idle}},
		Request: &req}
	if err := protocol.WriteFrame(conn, call); err != nil {
		t.Fatal(err)
	}
	var last llm.Event
	for !last.Terminal() {
		last = llm.Event{}
		if err := protocol.ReadFrame(conn, &last); err != nil {
			t.Fatal(err)
		}
	}
	if last.Type == llm.EventError {
		t.Errorf("reply failed after its text was streamed: %+v", last.Error)
	}
}
