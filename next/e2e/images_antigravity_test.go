package e2e

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"path/filepath"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/next/extensions/antigravity/agtest"
)

func TestAntigravityImagesEditFromAForm(t *testing.T) {
	t.Parallel()
	srv := agtest.New(t)
	srv.ModelsReply = `{"models":{"gemini-3.1-flash-image":{"displayName":"Gemini 3.1 Flash Image"}},"imageGenerationModelIds":["gemini-3.1-flash-image"]}`
	base := runCore(t, map[string]any{
		"listen":          "127.0.0.1:0",
		"client_keys":     []string{clientKey},
		"management_key":  managementKeyHash,
		"credentials_dir": filepath.Join(t.TempDir(), "credentials"),
		"extension": map[string]any{
			"manifest": filepath.Join(binDir, "antigravity", "pluxy-extension.json"),
			"accounts": []any{},
		},
	})
	antigravityLogin(t, base, srv, "ag")

	png := []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR\x00\x00\x00\x01\x00\x00\x00\x01\x08\x06\x00\x00\x00\x1f\x15\xc4\x89")
	var form bytes.Buffer
	mw := multipart.NewWriter(&form)
	for _, field := range [][2]string{{"model", "gemini-3.1-flash-image"}, {"prompt", "make the sky purple"}} {
		if err := mw.WriteField(field[0], field[1]); err != nil {
			t.Fatal(err)
		}
	}
	part, err := mw.CreateFormFile("image[]", "photo.png")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := part.Write(png); err != nil {
		t.Fatal(err)
	}
	if err := mw.Close(); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/v1/images/edits", &form)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+clientKey)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status %d: %s", resp.StatusCode, raw)
	}
	if got := resp.Header.Get("X-Pluxy-Provider"); got != "pluxy/antigravity" {
		t.Errorf("served by %q, want pluxy/antigravity", got)
	}
	var reply struct {
		Data []struct {
			B64JSON string `json:"b64_json"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &reply); err != nil || len(reply.Data) != 1 || reply.Data[0].B64JSON != agtest.ImageData {
		t.Fatalf("reply %s, want the fake's image", raw)
	}

	var sent []agtest.Request
	for _, r := range srv.Requests() {
		if r.Path == "/v1internal:generateContent" {
			sent = append(sent, r)
		}
	}
	if len(sent) != 1 {
		t.Fatalf("upstream got %d generate calls, want 1", len(sent))
	}
	var env struct {
		Request struct {
			Contents []struct {
				Parts []struct {
					Text       string `json:"text"`
					InlineData *struct {
						MIMEType string `json:"mimeType"`
						Data     string `json:"data"`
					} `json:"inlineData"`
				} `json:"parts"`
			} `json:"contents"`
		} `json:"request"`
	}
	if err := json.Unmarshal(sent[0].Body, &env); err != nil {
		t.Fatal(err)
	}
	if len(env.Request.Contents) != 1 || len(env.Request.Contents[0].Parts) != 2 {
		t.Fatalf("upstream contents %s, want the image and the prompt", sent[0].Body)
	}
	image, prompt := env.Request.Contents[0].Parts[0], env.Request.Contents[0].Parts[1]
	if image.InlineData == nil || image.InlineData.MIMEType != "image/png" || image.InlineData.Data != base64.StdEncoding.EncodeToString(png) {
		t.Errorf("first part = %+v, want the uploaded PNG inline", image)
	}
	if prompt.Text != "make the sky purple" {
		t.Errorf("second part = %+v, want the prompt", prompt)
	}
}
