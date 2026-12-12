package format_test

import (
	"encoding/json"
	"testing"

	"github.com/stdotwork/pluxy/next/format/openaichat"
	"github.com/stdotwork/pluxy/next/format/openairesponses"
)

func TestChatFileURLGoesToResponsesAsFileURL(t *testing.T) {
	chatReq, err := openaichat.ParseRequest([]byte(`{"model":"m","messages":[{"role":"user","content":[{"type":"file","file":{"file_data":"https://example.com/a.pdf","filename":"a.pdf"}},{"type":"file","file":{"file_data":"data:application/pdf;base64,AAAA","filename":"b.pdf"}}]}]}`))
	if err != nil {
		t.Fatal(err)
	}
	body, losses, err := openairesponses.EncodeRequest(chatReq)
	if err != nil || len(losses) != 0 {
		t.Fatalf("losses %+v, err %v", losses, err)
	}
	var got struct {
		Input []struct {
			Content []map[string]any `json:"content"`
		} `json:"input"`
	}
	if err := json.Unmarshal(body, &got); err != nil {
		t.Fatal(err)
	}
	parts := got.Input[0].Content
	if parts[0]["file_url"] != "https://example.com/a.pdf" || parts[0]["file_data"] != nil || parts[1]["file_data"] != "data:application/pdf;base64,AAAA" || parts[1]["file_url"] != nil {
		t.Errorf("parts = %v, want the URL as file_url and the inline file as file_data", parts)
	}
}
