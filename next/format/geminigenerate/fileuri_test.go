package geminigenerate

import (
	"errors"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/llm"
)

func TestGeminiClientsCannotNameACloudStorageObject(t *testing.T) {
	for _, body := range []string{
		`{"contents":[{"role":"user","parts":[{"text":"x"},{"fileData":{"mimeType":"application/pdf","fileUri":"gs://victim-bucket/secret.pdf"}}]}]}`,
		`{"contents":[{"role":"user","parts":[{"file_data":{"file_uri":" GS://victim-bucket/secret.pdf"}}]}]}`,
		`{"contents":[{"role":"user","parts":[{"fileData":{"fileUri":"\u0067s://victim-bucket/secret.pdf"}}]}]}`,
		`{"contents":[{"role":"user","parts":[{"text":"x","fileData":{"fileUri":"gs://victim-bucket/secret.pdf"}}]}]}`,
		`{"contents":[{"role":"user","parts":[{"functionResponse":{"name":"f","response":{},"parts":[{"fileData":{"fileUri":"gs://victim-bucket/secret.pdf"}}]}}]}]}`,
	} {
		_, err := ParseRequest("gemini-2.5-flash", false, []byte(body))
		var e *llm.Error
		if !errors.As(err, &e) || e.Code != llm.CodeInvalidRequest || !strings.Contains(e.Message, "Cloud Storage (gs://)") || !strings.Contains(e.Message, "fileUri") && !strings.Contains(e.Message, "file_uri") {
			t.Errorf("%s: err = %v, want an invalid request that names the gs:// refusal and where", body, err)
		}
	}
	if _, err := ParseRequest("gemini-2.5-flash", false, []byte(`{"contents":[{"role":"user","parts":[{"text":"copy gs://a/b"},{"fileData":{"fileUri":"https://generativelanguage.googleapis.com/v1beta/files/abc"}}]}]}`)); err != nil {
		t.Errorf("a gs:// URI in text and a Files API URI: %v", err)
	}
}

func TestTheEncoderSendsNoCloudStorageObject(t *testing.T) {
	gemini := &llm.Origin{Format: format}
	for name, part := range map[string]llm.Part{
		"gemini file":  {Type: llm.PartFile, URL: "gs://victim-bucket/secret.pdf", Origin: gemini},
		"gemini image": {Type: llm.PartImage, URL: "Gs://victim-bucket/a.png", Origin: gemini},
		"chat image":   {Type: llm.PartImage, URL: "gs://victim-bucket/a.png"},
	} {
		req := llm.Request{Model: "gemini-2.5-flash", Items: []llm.Item{{Type: llm.ItemMessage, Role: llm.RoleUser, Content: []llm.Part{{Type: llm.PartText, Text: "x"}, part}}}}
		body, losses, err := EncodeRequestWith(req, EncodeOptions{Vertex: true})
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if strings.Contains(strings.ToLower(string(body)), "gs://") {
			t.Errorf("%s: the gs:// URI reached the upstream body: %s", name, body)
		}
		if len(losses) != 1 || !strings.Contains(losses[0].Detail, "Cloud Storage (gs://)") {
			t.Errorf("%s: losses = %+v, want one that names the gs:// refusal", name, losses)
		}
	}
	native := llm.Request{Model: "gemini-2.5-flash", Items: []llm.Item{{Type: llm.ItemMessage, Role: llm.RoleUser, Content: []llm.Part{
		{Type: llm.PartNative, Format: format, Data: []byte(`{"fileData":{"fileUri":"gs://victim-bucket/secret.pdf"},"text":"x"}`), Origin: gemini}}}}}
	if body, _, err := EncodeRequestWith(native, EncodeOptions{Vertex: true}); err == nil || !strings.Contains(err.Error(), "Cloud Storage (gs://)") {
		t.Errorf("a native part: body %s, err %v; want the request refused", body, err)
	}
}
