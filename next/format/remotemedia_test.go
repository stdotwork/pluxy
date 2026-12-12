package format_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/format/openaichat"
	"github.com/stdotwork/pluxy/next/format/openairesponses"
	"github.com/stdotwork/pluxy/next/llm"
)

const (
	chatVideo       = `{"model":"m","messages":[{"role":"user","content":[{"type":"text","text":"watch"},{"type":"video_url","video_url":{"url":"https://example.com/clip.mp4"}}]}]}`
	chatVideoExtra  = `{"model":"m","messages":[{"role":"user","content":[{"type":"text","text":"watch"},{"type":"video_url","video_url":{"url":"https://example.com/clip.mp4"},"processing":"agentic"}]}]}`
	responsesVideo  = `{"model":"m","input":[{"role":"user","content":[{"type":"input_text","text":"watch"},{"type":"input_video","video_url":"https://example.com/clip.mp4"}]}]}`
	chatVideoInline = `{"model":"m","messages":[{"role":"user","content":[{"type":"text","text":"watch"},{"type":"video_url","video_url":{"url":"data:video/mp4;base64,AAAA"}}]}]}`
)

func contentOf(t *testing.T, body []byte, key string) []map[string]any {
	t.Helper()
	var got map[string]json.RawMessage
	if err := json.Unmarshal(body, &got); err != nil {
		t.Fatal(err)
	}
	var items []struct {
		Content json.RawMessage `json:"content"`
	}
	if err := json.Unmarshal(got[key], &items); err != nil {
		t.Fatal(err)
	}
	var parts []map[string]any
	if err := json.Unmarshal(items[0].Content, &parts); err != nil {
		t.Fatalf("content of %s: %v", body, err)
	}
	return parts
}

func TestVideoURLReachesChatAndResponsesUpstreamsThatFetchIt(t *testing.T) {
	chatReq, err := openaichat.ParseRequest([]byte(chatVideo))
	if err != nil {
		t.Fatal(err)
	}
	respReq, err := openairesponses.ParseRequest([]byte(responsesVideo))
	if err != nil {
		t.Fatal(err)
	}

	body, losses, err := openaichat.EncodeRequestWith(respReq, openaichat.EncodeOptions{RemoteMedia: true})
	if err != nil || len(losses) != 0 {
		t.Fatalf("Responses to Chat: losses %+v, err %v", losses, err)
	}
	if got := contentOf(t, body, "messages")[1]; got["type"] != "video_url" || got["video_url"].(map[string]any)["url"] != "https://example.com/clip.mp4" {
		t.Errorf("Chat part = %v, want video_url with the URL", got)
	}
	body, losses, err = openairesponses.EncodeRequestWith(chatReq, openairesponses.EncodeOptions{RemoteMedia: true})
	if err != nil || len(losses) != 0 {
		t.Fatalf("Chat to Responses: losses %+v, err %v", losses, err)
	}
	if got := contentOf(t, body, "input")[1]; got["type"] != "input_video" || got["video_url"] != "https://example.com/clip.mp4" {
		t.Errorf("Responses part = %v, want input_video with the URL", got)
	}

	for name, enc := range map[string]func() ([]byte, []llm.Loss, error){
		"Responses to Chat": func() ([]byte, []llm.Loss, error) { return openaichat.EncodeRequest(respReq) },
		"Chat to Responses": func() ([]byte, []llm.Loss, error) { return openairesponses.EncodeRequest(chatReq) },
	} {
		body, losses, err := enc()
		if err != nil || len(losses) != 1 || losses[0].Kind != llm.LossDropped || strings.Contains(string(body), "clip.mp4") {
			t.Errorf("%s without RemoteMedia: body %s, losses %+v, err %v; want the video dropped and reported", name, body, losses, err)
		}
	}
}

func TestVideoPartsOfTheSameFormatAreUnchanged(t *testing.T) {
	chatReq, _ := openaichat.ParseRequest([]byte(chatVideoExtra))
	body, losses, err := openaichat.EncodeRequest(chatReq)
	if err != nil || len(losses) != 0 || !strings.Contains(string(body), `"processing":"agentic"`) {
		t.Errorf("Chat to Chat: body %s, losses %+v, err %v; want the part as the client sent it", body, losses, err)
	}
	respReq, _ := openairesponses.ParseRequest([]byte(responsesVideo))
	body, losses, err = openairesponses.EncodeRequest(respReq)
	if err != nil || len(losses) != 0 || !strings.Contains(string(body), `"input_video"`) {
		t.Errorf("Responses to Responses: body %s, losses %+v, err %v", body, losses, err)
	}
}

func TestVideoPartWithOtherFieldsIsNotTranslated(t *testing.T) {
	chatReq, err := openaichat.ParseRequest([]byte(chatVideoExtra))
	if err != nil {
		t.Fatal(err)
	}
	body, losses, err := openairesponses.EncodeRequestWith(chatReq, openairesponses.EncodeOptions{RemoteMedia: true})
	if err != nil || len(losses) != 1 || losses[0].Kind != llm.LossDropped || strings.Contains(string(body), "clip.mp4") {
		t.Errorf("body %s, losses %+v, err %v; want a video part with a field Responses has no place for dropped, not sent without it", body, losses, err)
	}
}

func TestInlineVideoIsNotSentAsAURL(t *testing.T) {
	chatReq, err := openaichat.ParseRequest([]byte(chatVideoInline))
	if err != nil {
		t.Fatal(err)
	}
	_, losses, err := openairesponses.EncodeRequestWith(chatReq, openairesponses.EncodeOptions{RemoteMedia: true})
	if err != nil || len(losses) != 1 {
		t.Errorf("losses %+v, err %v; RemoteMedia is for URLs the upstream fetches, so an inline video stays dropped for now", losses, err)
	}
}
