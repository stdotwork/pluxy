package openairesponses

import (
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/llm"
)

func TestTaggedReasoning(t *testing.T) {
	blob := base64.RawStdEncoding.EncodeToString([]byte("grok reasoning ciphertext, 64 bytes or so, opaque to pluxy!!!!!!"))
	fernet := base64.URLEncoding.EncodeToString(append([]byte{0x80}, make([]byte, 8+16+16+32)...))

	tagged := TagReasoning("grok", blob)
	if tagged != "grok#"+blob {
		t.Fatalf("TagReasoning = %q", tagged)
	}
	if tag, got, ok := TaggedReasoning(tagged); !ok || tag != "grok" || got != blob {
		t.Errorf("TaggedReasoning(%q) = %q, %q, %v", tagged, tag, got, ok)
	}
	if !IsCarriedReasoning(tagged) || !IsCarriedReasoning(fernet) {
		t.Error("a tagged blob or an OpenAI blob is not carried")
	}
	if IsEncryptedReasoning(tagged) {
		t.Error("a tagged blob passes as OpenAI's encrypted reasoning")
	}
	for _, s := range []string{"", blob, fernet, "#" + blob, "grok#", "Grok#" + blob, "grok#a b", "grok#a#b",
		strings.Repeat("x", 33) + "#" + blob, "grok#" + blob + "\n"} {
		if _, _, ok := TaggedReasoning(s); ok {
			t.Errorf("TaggedReasoning(%q) accepted", s)
		}
	}
	for _, c := range [][2]string{{"", blob}, {"Grok", blob}, {"grok", ""}, {"grok", "a#b"}, {"grok", "a b"}} {
		if got := TagReasoning(c[0], c[1]); got != "" {
			t.Errorf("TagReasoning(%q, %q) = %q", c[0], c[1], got)
		}
	}
}

func TestTaggedReasoningReachesResponsesClientUntagged(t *testing.T) {
	blob := base64.RawStdEncoding.EncodeToString([]byte("grok reasoning ciphertext, 64 bytes or so, opaque to pluxy!!!!!!"))
	events := []llm.Event{
		{Type: llm.EventResponseStart, Response: &llm.ResponseInfo{ID: "r1", Model: "m", Format: llm.FormatOpenAIChat}},
		{Type: llm.EventItemStart, Index: 0, Item: &llm.ItemStart{Kind: llm.ItemReasoning}},
		{Type: llm.EventReasoningDelta, Index: 0, Delta: "thinking"},
		{Type: llm.EventItemEnd, Index: 0, Opaque: &llm.Opaque{Format: format, Data: TagReasoning("grok", blob)}},
		{Type: llm.EventFinish, Finish: &llm.Finish{Reason: llm.FinishStop}},
	}
	want := `"encrypted_content":"` + blob + `"`

	var out strings.Builder
	w := NewStreamWriter(&out, llm.Request{Model: "m", Stream: true})
	for _, ev := range events {
		if err := w.Write(ev); err != nil {
			t.Fatal(err)
		}
	}
	if !strings.Contains(out.String(), want) || strings.Contains(out.String(), "grok#") {
		t.Errorf("stream does not carry the untagged blob:\n%s", out.String())
	}

	a := NewAggregator(llm.Request{Model: "m"})
	for _, ev := range events {
		a.Add(ev)
	}
	body, err := a.Response()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(body), want) || strings.Contains(string(body), "grok#") {
		t.Errorf("reply does not carry the untagged blob: %s", body)
	}
}

func TestReasoningTagChoosesWhichSignatureIsSent(t *testing.T) {
	blob := base64.RawStdEncoding.EncodeToString([]byte("grok reasoning ciphertext, 64 bytes or so, opaque to pluxy!!!!!!"))
	fernet := base64.URLEncoding.EncodeToString(append([]byte{0x80}, make([]byte, 8+16+16+32)...))
	thinking := func(sig string) llm.Item {
		raw, _ := json.Marshal(map[string]string{"signature": sig})
		return llm.Item{Type: llm.ItemTypeReasoning, Text: "t", Origin: &llm.Origin{Format: llm.FormatAnthropicMessages, Path: "messages[1].content[0]", Raw: raw}}
	}
	sigs := []string{"grok#" + blob, "other#" + blob, fernet, blob, "EqoBCkgIARABGAIi"}
	for _, c := range []struct {
		tag  string
		sent string
	}{{"grok", blob}, {"", fernet}, {"other", blob}} {
		for i, sig := range sigs {
			req := llm.Request{Model: "m", Items: []llm.Item{
				{Type: llm.ItemTypeMessage, Role: llm.RoleUser, Content: []llm.Part{{Type: llm.PartText, Text: "hi"}}},
				thinking(sig),
			}}
			body, losses, err := EncodeRequestWith(req, EncodeOptions{ReasoningTag: c.tag})
			if err != nil {
				t.Fatal(err)
			}
			var out struct {
				Input []struct {
					Type             string `json:"type"`
					EncryptedContent string `json:"encrypted_content"`
				} `json:"input"`
			}
			if err := json.Unmarshal(body, &out); err != nil {
				t.Fatal(err)
			}
			wantSent := c.tag == "grok" && i == 0 || c.tag == "" && i == 2 || c.tag == "other" && i == 1
			var sent string
			for _, it := range out.Input {
				if it.Type == "reasoning" {
					sent = it.EncryptedContent
				}
			}
			dropped := false
			for _, l := range losses {
				if l.Kind == llm.LossDropped && l.Path == "messages[1].content[0]" {
					dropped = true
				}
			}
			switch {
			case wantSent && sent != c.sent:
				t.Errorf("tag %q, signature %q: sent %q, want %q", c.tag, sig, sent, c.sent)
			case !wantSent && (sent != "" || !dropped):
				t.Errorf("tag %q, signature %q: sent %q, dropped %v; want it dropped (losses %v)", c.tag, sig, sent, dropped, losses)
			}
		}
	}
}
