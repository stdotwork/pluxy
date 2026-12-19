package e2e

import (
	"bytes"
	"context"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestOpenAICompatibleMultipartUploads(t *testing.T) {
	t.Parallel()
	const (
		accountModel = "account-image-model"
		clientAlias  = "client-image-alias"
	)
	type recordedRequest struct {
		path   string
		header http.Header
		body   []byte
	}
	var mu sync.Mutex
	var recorded []recordedRequest
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v1/models":
			w.Header().Set("Content-Type", "application/json")
			io.WriteString(w, `{"object":"list","data":[{"id":"`+accountModel+`","object":"model"}]}`)
		case r.Method == http.MethodPost:
			body, _ := io.ReadAll(r.Body)
			mu.Lock()
			recorded = append(recorded, recordedRequest{path: r.URL.Path, header: r.Header.Clone(), body: body})
			mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			if r.URL.Path == "/v1/videos" {
				io.WriteString(w, `{"id":"video_1","object":"video","status":"queued","model":"`+accountModel+`"}`)
				return
			}
			io.WriteString(w, `{"created":1700000000,"data":[{"b64_json":"aW1hZ2U="}],"text":"hello"}`)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	base := runCore(t, map[string]any{
		"listen":         "127.0.0.1:0",
		"client_keys":    []string{clientKey},
		"management_key": managementKeyHash,
		"extension": map[string]any{
			"manifest": filepath.Join(binDir, "pluxy-extension.json"),
			"accounts": []any{map[string]any{
				"id":         "compat-multipart",
				"models":     []any{map[string]any{"name": accountModel, "alias": clientAlias}},
				"settings":   map[string]any{"base_url": srv.URL + "/v1"},
				"credential": map[string]any{"kind": "api_key", "api_key": "made-up-multipart-key"},
			}},
		},
	})
	sent := func(path string) []recordedRequest {
		mu.Lock()
		defer mu.Unlock()
		var out []recordedRequest
		for _, r := range recorded {
			if r.path == path {
				out = append(out, r)
			}
		}
		return out
	}

	t.Run("an image edit sends the account's model name", func(t *testing.T) {
		var form bytes.Buffer
		mw := multipart.NewWriter(&form)
		for _, field := range [][2]string{{"model", clientAlias}, {"prompt", "add a hat"}} {
			if err := mw.WriteField(field[0], field[1]); err != nil {
				t.Fatal(err)
			}
		}
		part, err := mw.CreateFormFile("image", "a.png")
		if err != nil {
			t.Fatal(err)
		}
		io.WriteString(part, "PNGDATA")
		if err := mw.Close(); err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/v1/images/edits", bytes.NewReader(form.Bytes()))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+clientKey)
		req.Header.Set("Content-Type", mw.FormDataContentType())
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		reply, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("reply = %d %s, want 200", resp.StatusCode, reply)
		}
		reqs := sent("/v1/images/edits")
		if len(reqs) != 1 {
			t.Fatalf("upstream got %d edits requests, want 1", len(reqs))
		}
		upstreamReq := &http.Request{Header: reqs[0].header, Body: io.NopCloser(bytes.NewReader(reqs[0].body))}
		if err := upstreamReq.ParseMultipartForm(1 << 20); err != nil {
			t.Fatalf("upstream Content-Type %q, body %q: %v", reqs[0].header.Get("Content-Type"), reqs[0].body, err)
		}
		if got := upstreamReq.MultipartForm.Value["model"]; len(got) != 1 || got[0] != accountModel {
			t.Errorf("upstream form field model = %v, want [%s]", got, accountModel)
		}
	})

	t.Run("a multipart video create sends the account's model name", func(t *testing.T) {
		var form bytes.Buffer
		mw := multipart.NewWriter(&form)
		for _, field := range [][2]string{{"prompt", "a lake"}, {"model", clientAlias}, {"seconds", "4"}} {
			if err := mw.WriteField(field[0], field[1]); err != nil {
				t.Fatal(err)
			}
		}
		part, err := mw.CreateFormFile("input_reference", "ref.png")
		if err != nil {
			t.Fatal(err)
		}
		io.WriteString(part, "REFDATA")
		if err := mw.Close(); err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/v1/videos", bytes.NewReader(form.Bytes()))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+clientKey)
		req.Header.Set("Content-Type", mw.FormDataContentType())
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		reply, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("reply = %d %s, want 200", resp.StatusCode, reply)
		}
		reqs := sent("/v1/videos")
		if len(reqs) != 1 {
			t.Fatalf("upstream got %d video creates, want 1", len(reqs))
		}
		upstreamReq := &http.Request{Header: reqs[0].header, Body: io.NopCloser(bytes.NewReader(reqs[0].body))}
		if err := upstreamReq.ParseMultipartForm(1 << 20); err != nil {
			t.Fatalf("upstream Content-Type %q, body %q: %v", reqs[0].header.Get("Content-Type"), reqs[0].body, err)
		}
		for field, want := range map[string]string{"model": accountModel, "prompt": "a lake", "seconds": "4"} {
			if got := upstreamReq.MultipartForm.Value[field]; len(got) != 1 || got[0] != want {
				t.Errorf("upstream form field %s = %v, want [%s]", field, got, want)
			}
		}
		files := upstreamReq.MultipartForm.File["input_reference"]
		if len(files) != 1 {
			t.Fatalf("input_reference files = %d, want 1", len(files))
		}
		f, err := files[0].Open()
		if err != nil {
			t.Fatal(err)
		}
		data, _ := io.ReadAll(f)
		f.Close()
		if string(data) != "REFDATA" || files[0].Filename != "ref.png" {
			t.Errorf("input_reference = %q (%s), want REFDATA (ref.png)", data, files[0].Filename)
		}
	})

	refused := map[string]struct{ path, body string }{
		"an image data URL media type with a line break": {"/v1/images/edits",
			`{"model":"` + clientAlias + `","prompt":"add a hat","images":[{"image_url":"data:image/png\r\nX-Injected: yes;base64,UE5H"}]}`},
		"an audio file content type with a line break": {"/v1/audio/transcriptions",
			`{"model":"` + clientAlias + `","file":{"filename":"a.wav","content_type":"audio/wav\r\nX-Injected: yes","data":"UklGRg=="}}`},
	}
	for name, c := range refused {
		t.Run(name+" is refused with 400", func(t *testing.T) {
			before := len(sent(c.path))
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			resp := postPath(t, ctx, base, c.path, clientKey, c.body)
			reply, _ := io.ReadAll(resp.Body)
			resp.Body.Close()
			if resp.StatusCode != http.StatusBadRequest {
				t.Fatalf("reply = %d %s, want 400", resp.StatusCode, reply)
			}
			if got := len(sent(c.path)); got != before {
				t.Errorf("upstream got %d requests after the refused one, want %d", got, before)
			}
			for _, r := range sent(c.path) {
				if strings.Contains(string(r.body), "X-Injected") {
					t.Errorf("upstream saw the injected header: %q", r.body)
				}
			}
		})
	}
}
