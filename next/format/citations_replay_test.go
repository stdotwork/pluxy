package format_test

import (
	"bytes"
	"testing"

	"github.com/stdotwork/pluxy/next/format/anthropicmessages"
	"github.com/stdotwork/pluxy/next/format/geminigenerate"
	"github.com/stdotwork/pluxy/next/format/openaichat"
	"github.com/stdotwork/pluxy/next/format/openairesponses"
	"github.com/stdotwork/pluxy/next/llm"
)

var formatEncoders = map[string]func(llm.Request) ([]byte, []llm.Loss, error){
	llm.FormatOpenAIResponses:   openairesponses.EncodeRequest,
	llm.FormatOpenAIChat:        openaichat.EncodeRequest,
	llm.FormatAnthropicMessages: anthropicmessages.EncodeRequest,
	llm.FormatGeminiGenerate: func(in llm.Request) ([]byte, []llm.Loss, error) {
		return geminigenerate.EncodeRequestWith(in, geminigenerate.EncodeOptions{})
	},
}

func TestReplayedCitationsAreNotDropped(t *testing.T) {
	cases := []struct {
		from, body, path string
	}{
		{llm.FormatOpenAIResponses, `{"model":"m","input":[{"role":"user","content":"q"},{"type":"message","role":"assistant","content":[{"type":"output_text","text":"Paris is big.","annotations":[{"type":"url_citation","url":"https://paris.example/","title":"P","start_index":0,"end_index":5}],"logprobs":[{"token":"Paris","logprob":-0.1,"bytes":[80],"top_logprobs":[]}]}]},{"role":"user","content":"more"}]}`, "input[1].content[0]"},
		{llm.FormatAnthropicMessages, `{"model":"m","max_tokens":10,"messages":[{"role":"user","content":"q"},{"role":"assistant","content":[{"type":"text","text":"Paris is big.","citations":[{"type":"web_search_result_location","url":"https://paris.example/","title":"P","encrypted_index":"abc","cited_text":"Paris"}]}]},{"role":"user","content":"more"}]}`, "messages[1].content[0]"},
		{llm.FormatOpenAIChat, `{"model":"m","messages":[{"role":"user","content":"q"},{"role":"assistant","content":"Paris is big.","annotations":[{"type":"url_citation","url_citation":{"url":"https://paris.example/","title":"P","start_index":0,"end_index":5}}]},{"role":"user","content":"more"}]}`, "messages[1]"},
	}
	parse := map[string]func([]byte) (llm.Request, error){
		llm.FormatOpenAIResponses:   openairesponses.ParseRequest,
		llm.FormatOpenAIChat:        openaichat.ParseRequest,
		llm.FormatAnthropicMessages: anthropicmessages.ParseRequest,
	}
	for _, c := range cases {
		req, err := parse[c.from]([]byte(c.body))
		if err != nil {
			t.Fatalf("%s: parse: %v", c.from, err)
		}
		for to, encode := range formatEncoders {
			out, losses, err := encode(roundTripReq(t, req))
			if err != nil {
				t.Fatalf("%s -> %s: %v", c.from, to, err)
			}
			tr := llm.Translation{From: c.from, To: to, Losses: losses}
			if tr.Dropped() {
				t.Errorf("%s -> %s: dropped %v, want the replayed citations approximated", c.from, to, tr.DroppedPaths())
			}
			if !bytes.Contains(out, []byte("Paris is big.")) {
				t.Errorf("%s -> %s: body %s lost the cited text", c.from, to, out)
			}
			if to == c.from || to == llm.FormatOpenAIChat {
				continue
			}
			if len(losses) == 0 || losses[0].Kind != llm.LossApproximated || !bytes.HasPrefix([]byte(losses[0].Path), []byte(c.path)) {
				t.Errorf("%s -> %s: losses %+v, want an approximated loss under %s", c.from, to, losses, c.path)
			}
		}
	}
}

func TestReplayedCitationsKeptForTheirOwnFormat(t *testing.T) {
	req, err := openairesponses.ParseRequest([]byte(`{"model":"m","input":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"Paris is big.","annotations":[{"type":"url_citation","url":"https://paris.example/","title":"P","start_index":0,"end_index":5}]}]},{"role":"user","content":"more"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	out, losses, err := openairesponses.EncodeRequest(roundTripReq(t, req))
	if err != nil || len(losses) != 0 || !bytes.Contains(out, []byte(`"url":"https://paris.example/"`)) {
		t.Fatalf("responses -> responses: body %s, losses %+v, err %v; want the annotation kept with no loss", out, losses, err)
	}
}

func TestDocumentCitationSettingStillDropped(t *testing.T) {
	req, err := anthropicmessages.ParseRequest([]byte(`{"model":"m","max_tokens":10,"messages":[{"role":"user","content":[{"type":"document","source":{"type":"base64","media_type":"application/pdf","data":"JVBERg=="},"citations":{"enabled":true}},{"type":"text","text":"cite it"}]}]}`))
	if err != nil {
		t.Fatal(err)
	}
	_, losses, err := geminigenerate.EncodeRequestWith(roundTripReq(t, req), geminigenerate.EncodeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	tr := llm.Translation{Losses: losses}
	for _, p := range tr.DroppedPaths() {
		if p == "messages[0].content[0].citations" {
			return
		}
	}
	t.Fatalf("losses %+v, want the document's citations setting dropped", losses)
}
