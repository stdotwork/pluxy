package e2e

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/extensions/gemini/geminitest"
)

type geminiPool struct {
	srv          *geminitest.Server
	base         string
	other, maker string
}

func startGeminiPool(t *testing.T) geminiPool {
	t.Helper()
	return startGeminiPoolServing(t, "gemini-other")
}

func startGeminiPoolServing(t *testing.T, otherModel string) geminiPool {
	t.Helper()
	srv := geminitest.New(t)
	p := geminiPool{srv: srv, other: srv.IssueKey(), maker: srv.IssueKey()}
	account := func(id, key, model string) map[string]any {
		return map[string]any{
			"id":         id,
			"settings":   map[string]any{"base_url": srv.URL, "interactions": true},
			"credential": map[string]any{"kind": "api_key", "api_key": key},
			"models":     []string{model},
		}
	}
	p.base = runCore(t, map[string]any{
		"listen":         "127.0.0.1:0",
		"client_keys":    []string{clientKey},
		"management_key": managementKeyHash,
		"routing":        map[string]any{"strategy": "fill-first"},
		"extension": map[string]any{
			"manifest": geminiManifest(t),
			"accounts": []any{account("g-other", p.other, otherModel), account("g-maker", p.maker, "gemini-2.5-flash")},
		},
	})
	return p
}

func (p geminiPool) do(t *testing.T, method, path, body string, headers map[string]string) (int, http.Header, []byte) {
	t.Helper()
	req, err := http.NewRequest(method, p.base+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("X-Goog-Api-Key", clientKey)
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, resp.Header, raw
}

func (p geminiPool) since(n int) []geminitest.ResourceCall {
	return p.srv.ResourceCalls()[n:]
}

func (p geminiPool) onlyMaker(t *testing.T, what string, calls []geminitest.ResourceCall) {
	t.Helper()
	if len(calls) != 1 || calls[0].Key != p.maker {
		t.Errorf("%s reached the upstream as %+v, want one call with the key of the account that made it", what, calls)
	}
}

func TestGeminiResourcesStayOnTheirAccount(t *testing.T) {
	t.Parallel()
	p := startGeminiPool(t)

	code, _, raw := p.do(t, http.MethodPost, "/v1beta/cachedContents",
		`{"model":"models/gemini-2.5-flash","contents":[{"role":"user","parts":[{"text":"a long document"}]}],"ttl":"300s"}`, nil)
	if code != http.StatusOK {
		t.Fatalf("create cache: status %d: %s", code, raw)
	}
	var cache struct{ Name string }
	_ = json.Unmarshal(raw, &cache)
	if !strings.HasPrefix(cache.Name, "cachedContents/") {
		t.Fatalf("create cache answered %s", raw)
	}
	p.onlyMaker(t, "the cache create", p.since(0))

	n := len(p.srv.ResourceCalls())
	code, _, raw = p.do(t, http.MethodGet, "/v1/"+cache.Name, "", nil)
	if code != http.StatusOK || !strings.Contains(string(raw), cache.Name) {
		t.Fatalf("GET %s: status %d: %s", cache.Name, code, raw)
	}
	p.onlyMaker(t, "the cache GET", p.since(n))

	n = len(p.srv.ResourceCalls())
	code, _, raw = p.do(t, http.MethodPost, "/v1beta/interactions", `{"model":"gemini-2.5-flash","input":"research this","background":true}`, nil)
	if code != http.StatusOK {
		t.Fatalf("create interaction: status %d: %s", code, raw)
	}
	var in struct{ ID, Status string }
	_ = json.Unmarshal(raw, &in)
	if in.ID == "" || in.Status != "in_progress" {
		t.Fatalf("create interaction answered %s", raw)
	}
	p.onlyMaker(t, "the interaction create", p.since(n))
	n = len(p.srv.ResourceCalls())
	code, _, raw = p.do(t, http.MethodGet, "/v1beta/interactions/"+in.ID, "", nil)
	if code != http.StatusOK || !strings.Contains(string(raw), `"id":"`+in.ID+`"`) {
		t.Fatalf("GET interaction: status %d: %s", code, raw)
	}
	p.onlyMaker(t, "the interaction GET", p.since(n))

	n = len(p.srv.ResourceCalls())
	code, _, raw = p.do(t, http.MethodGet, "/v1beta/batches/never-made", "", nil)
	var g struct {
		Error struct {
			Code   int
			Status string
		}
	}
	if code != http.StatusNotFound || json.Unmarshal(raw, &g) != nil || g.Error.Code != 404 || g.Error.Status != "NOT_FOUND" {
		t.Errorf("GET of a batch no account holds: status %d: %s, want Google's 404", code, raw)
	}
	if calls := p.since(n); len(calls) != 2 {
		t.Errorf("the unknown batch was asked of %d accounts (%+v), want both", len(calls), calls)
	}

	code, _, raw = p.do(t, http.MethodPost, "/v1beta/models/gemini-other:generateContent", `{"contents":[{"role":"user","parts":[{"text":"hi"}]}]}`, nil)
	if code != http.StatusOK {
		t.Errorf("after answering that it holds none of them, the other account refused a generate: status %d: %s", code, raw)
	}

	code, h, raw := p.do(t, http.MethodGet, "/v1beta/interactions/"+in.ID+"?stream=true", "", nil)
	if code != http.StatusOK || !strings.HasPrefix(h.Get("Content-Type"), "text/event-stream") ||
		!strings.HasPrefix(string(raw), "event: interaction.start\n") || !strings.Contains(string(raw), "event: interaction.complete\n") {
		t.Errorf("GET interaction as a stream: status %d, %s: %s", code, h.Get("Content-Type"), raw)
	}
}

func (p geminiPool) generateKeys(n int) []string {
	var keys []string
	for _, r := range p.srv.Requests()[n:] {
		keys = append(keys, r.Header.Get("X-Goog-Api-Key"))
	}
	return keys
}

func TestGeminiGenerateGoesToItsCachesAccount(t *testing.T) {
	t.Parallel()
	p := startGeminiPoolServing(t, "gemini-2.5-flash")

	code, _, raw := p.do(t, http.MethodPost, "/v1beta/cachedContents",
		`{"model":"models/gemini-2.5-flash","contents":[{"role":"user","parts":[{"text":"a long document"}]}],"ttl":"300s"}`,
		map[string]string{"X-Pluxy-Account": "g-maker"})
	if code != http.StatusOK {
		t.Fatalf("create cache: status %d: %s", code, raw)
	}
	var cache struct{ Name string }
	_ = json.Unmarshal(raw, &cache)
	p.onlyMaker(t, "the cache create", p.since(0))

	generate := `{"cachedContent":"` + cache.Name + `","contents":[{"role":"user","parts":[{"text":"what does it say?"}]}]}`
	n := len(p.srv.Requests())
	code, _, raw = p.do(t, http.MethodPost, "/v1beta/models/gemini-2.5-flash:generateContent", generate, nil)
	if code != http.StatusOK {
		t.Fatalf("generate with the cache: status %d: %s", code, raw)
	}
	if keys := p.generateKeys(n); len(keys) != 1 || keys[0] != p.maker {
		t.Errorf("the generate with the cache reached the upstream with keys %q, want the cache's account alone", keys)
	}

	unknown := p.makeCacheDirectly(t)
	generate = `{"cachedContent":"` + unknown + `","contents":[{"role":"user","parts":[{"text":"and this one?"}]}]}`
	n = len(p.srv.Requests())
	code, _, raw = p.do(t, http.MethodPost, "/v1beta/models/gemini-2.5-flash:generateContent", generate, nil)
	if code != http.StatusOK {
		t.Fatalf("generate with a cache core never saw: status %d: %s", code, raw)
	}
	if keys := p.generateKeys(n); len(keys) != 2 || keys[0] != p.other || keys[1] != p.maker {
		t.Errorf("the generate with a cache core never saw went with keys %q, want the other account and then the cache's", keys)
	}

	n = len(p.srv.Requests())
	code, _, raw = p.do(t, http.MethodPost, "/v1beta/models/gemini-2.5-flash:generateContent", `{"contents":[{"role":"user","parts":[{"text":"hi"}]}]}`, nil)
	if code != http.StatusOK {
		t.Fatalf("a plain generate: status %d: %s", code, raw)
	}
	if keys := p.generateKeys(n); len(keys) != 1 || keys[0] != p.other {
		t.Errorf("a plain generate went with keys %q, want the first account: answering that it lacks a cache must not block it", keys)
	}

	n = len(p.srv.Requests())
	if code, _, raw = p.do(t, http.MethodPost, "/v1beta/models/gemini-2.5-flash:generateContent", generate, nil); code != http.StatusOK {
		t.Fatalf("the cache core has now seen: status %d: %s", code, raw)
	}
	if keys := p.generateKeys(n); len(keys) != 1 || keys[0] != p.maker {
		t.Errorf("once served, the cache's generate went with keys %q, want its account alone", keys)
	}
}

func (p geminiPool) makeCacheDirectly(t *testing.T) string {
	t.Helper()
	req, _ := http.NewRequest(http.MethodPost, p.srv.URL+"/v1beta/cachedContents",
		strings.NewReader(`{"model":"models/gemini-2.5-flash","contents":[{"role":"user","parts":[{"text":"made outside pluxy"}]}]}`))
	req.Header.Set("X-Goog-Api-Key", p.maker)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var c struct{ Name string }
	if err := json.NewDecoder(resp.Body).Decode(&c); err != nil || c.Name == "" {
		t.Fatalf("create a cache on the upstream: status %d, %v", resp.StatusCode, err)
	}
	return c.Name
}

func TestGeminiUploadedFileStaysOnItsAccount(t *testing.T) {
	t.Parallel()
	p := startGeminiPoolServing(t, "gemini-2.5-flash")
	data := strings.Repeat("a line of notes\n", 4096)
	half := len(data) / 2

	code, h, raw := p.do(t, http.MethodPost, "/upload/v1beta/files", `{"file":{"displayName":"notes"}}`, map[string]string{
		"X-Pluxy-Account": "g-maker", "X-Goog-Upload-Protocol": "resumable", "X-Goog-Upload-Command": "start",
		"X-Goog-Upload-Header-Content-Length": strconv.Itoa(len(data)), "X-Goog-Upload-Header-Content-Type": "text/plain"})
	own := h.Get("X-Goog-Upload-URL")
	if code != http.StatusOK || !strings.HasPrefix(own, p.base+"/upload/v1beta/files?upload_id=") {
		t.Fatalf("start: status %d, upload URL %q: %s", code, own, raw)
	}

	chunk := func(body, command string, offset int, withKey bool) (int, http.Header, []byte) {
		t.Helper()
		req, _ := http.NewRequest(http.MethodPost, own, strings.NewReader(body))
		if withKey {
			req.Header.Set("X-Goog-Api-Key", clientKey)
		}
		req.Header.Set("X-Goog-Upload-Command", command)
		req.Header.Set("X-Goog-Upload-Offset", strconv.Itoa(offset))
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, resp.Header, b
	}
	if code, h, raw = chunk(data[:half], "upload", 0, true); code != http.StatusOK || h.Get("X-Goog-Upload-Status") != "active" {
		t.Fatalf("first chunk: status %d, %v: %s", code, h, raw)
	}
	code, h, raw = chunk(data[half:], "upload, finalize", half, false)
	var made struct{ File struct{ Name, URI string } }
	if code != http.StatusOK || h.Get("X-Goog-Upload-Status") != "final" || json.Unmarshal(raw, &made) != nil || made.File.URI == "" {
		t.Fatalf("last chunk: status %d, %v: %s", code, h, raw)
	}
	if got := string(p.srv.UploadedBytes(made.File.Name)); got != data {
		t.Errorf("the upstream holds %d bytes, want the %d sent", len(got), len(data))
	}
	for _, c := range p.since(0) {
		if c.Key != p.maker {
			t.Errorf("an upload call %+v went to another account than the one it started on", c)
		}
	}

	n := len(p.srv.Requests())
	code, _, raw = p.do(t, http.MethodPost, "/v1beta/models/gemini-2.5-flash:generateContent",
		`{"contents":[{"role":"user","parts":[{"fileData":{"mimeType":"text/plain","fileUri":"`+made.File.URI+`"}},{"text":"summarise"}]}]}`, nil)
	if code != http.StatusOK {
		t.Fatalf("generate with the file: status %d: %s", code, raw)
	}
	if keys := p.generateKeys(n); len(keys) != 1 || keys[0] != p.maker {
		t.Errorf("the generate with the uploaded file went with keys %q, want its account alone", keys)
	}
}

func TestGeminiFileDownloadKeepsItsBytes(t *testing.T) {
	t.Parallel()
	p := startGeminiPoolServing(t, "gemini-2.5-flash")
	data := make([]byte, 3*256*1024+7)
	for i := range data {
		data[i] = byte(i * 31)
	}
	code, h, raw := p.do(t, http.MethodPost, "/upload/v1beta/files", `{"file":{"displayName":"clip"}}`, map[string]string{
		"X-Pluxy-Account": "g-maker", "X-Goog-Upload-Protocol": "resumable", "X-Goog-Upload-Command": "start",
		"X-Goog-Upload-Header-Content-Length": strconv.Itoa(len(data)), "X-Goog-Upload-Header-Content-Type": "video/mp4"})
	if code != http.StatusOK {
		t.Fatalf("start: status %d: %s", code, raw)
	}
	req, _ := http.NewRequest(http.MethodPost, h.Get("X-Goog-Upload-URL"), bytes.NewReader(data))
	req.Header.Set("X-Goog-Upload-Command", "upload, finalize")
	req.Header.Set("X-Goog-Upload-Offset", "0")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ = io.ReadAll(resp.Body)
	resp.Body.Close()
	var made struct{ File struct{ Name string } }
	if resp.StatusCode != http.StatusOK || json.Unmarshal(raw, &made) != nil || made.File.Name == "" {
		t.Fatalf("upload: status %d: %s", resp.StatusCode, raw)
	}

	code, h, raw = p.do(t, http.MethodGet, "/v1beta/"+made.File.Name+":download?alt=media", "", nil)
	if code != http.StatusOK {
		t.Fatalf("download: status %d: %.200s", code, raw)
	}
	if ct := h.Get("Content-Type"); !strings.EqualFold(ct, "video/mp4") {
		t.Errorf("download Content-Type = %q, want the file's video/mp4", ct)
	}
	if !bytes.Equal(raw, data) {
		t.Errorf("download gave %d bytes, want the %d uploaded, byte for byte", len(raw), len(data))
	}
}
