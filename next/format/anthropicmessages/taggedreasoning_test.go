package anthropicmessages

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/format/openairesponses"
	"github.com/stdotwork/pluxy/next/llm"
)

func grokBlob(t *testing.T) string {
	t.Helper()
	b := make([]byte, 96)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	return base64.RawStdEncoding.EncodeToString(b)
}

func responsesReasoningReply(t *testing.T, blob string) map[string][]llm.Event {
	t.Helper()
	reasoning := `{"type":"reasoning","id":"rs_1","summary":[{"type":"summary_text","text":"Think."}],"encrypted_content":"` + blob + `"}`
	message := `{"type":"message","id":"msg_1","role":"assistant","content":[{"type":"output_text","text":"Hi"}]}`
	response := `{"id":"r1","object":"response","status":"completed","model":"up","output":[` + reasoning + `,` + message + `]}`
	d := openairesponses.NewStreamDecoder()
	var streamed []llm.Event
	for _, data := range []string{
		`{"type":"response.created","response":{"id":"r1","status":"in_progress","model":"up","output":[]}}`,
		`{"type":"response.output_item.added","output_index":0,"item":{"type":"reasoning","id":"rs_1","summary":[]}}`,
		`{"type":"response.reasoning_summary_text.delta","output_index":0,"delta":"Think."}`,
		`{"type":"response.output_item.done","output_index":0,"item":` + reasoning + `}`,
		`{"type":"response.output_item.added","output_index":1,"item":{"type":"message","id":"msg_1","role":"assistant","content":[]}}`,
		`{"type":"response.output_text.delta","output_index":1,"delta":"Hi"}`,
		`{"type":"response.output_item.done","output_index":1,"item":` + message + `}`,
		`{"type":"response.completed","response":` + response + `}`,
	} {
		out, err := d.Decode([]byte(data))
		if err != nil {
			t.Fatal(err)
		}
		streamed = append(streamed, out...)
	}
	whole, err := openairesponses.DecodeResponse([]byte(response))
	if err != nil {
		t.Fatal(err)
	}
	return map[string][]llm.Event{"streamed": streamed, "json": whole}
}

func withTag(events []llm.Event, tag string) []llm.Event {
	out := slices.Clone(events)
	for i, ev := range out {
		if ev.Opaque != nil {
			out[i].Opaque = &llm.Opaque{Format: ev.Opaque.Format, Data: openairesponses.TagReasoning(tag, ev.Opaque.Data)}
		}
	}
	return out
}

func messagesReply(t *testing.T, events []llm.Event) (stream, body string, streamLosses, bodyLosses []string) {
	t.Helper()
	var out bytes.Buffer
	w := NewStreamWriter(&out)
	a := NewAggregator()
	for _, ev := range events {
		if err := w.Write(ev); err != nil {
			t.Fatal(err)
		}
		a.Add(ev)
	}
	b, err := a.Response()
	if err != nil {
		t.Fatal(err)
	}
	return out.String(), string(b), lossList(w.Losses()), lossList(a.Losses())
}

func TestTaggedReasoningCarriedAsSignature(t *testing.T) {
	blob := grokBlob(t)
	tagged := "grok#" + blob
	for name, events := range responsesReasoningReply(t, blob) {
		t.Run(name+"/tagged", func(t *testing.T) {
			stream, body, sl, bl := messagesReply(t, withTag(events, "grok"))
			if !strings.Contains(stream, `{"signature":"`+tagged+`","type":"signature_delta"}`) {
				t.Errorf("no signature_delta carrying the tagged reasoning:\n%s", stream)
			}
			if !strings.Contains(body, `"signature":"`+tagged+`"`) {
				t.Errorf("no signature carrying the tagged reasoning: %s", body)
			}
			for _, l := range [][]string{sl, bl} {
				if slices.Contains(l, "dropped output[0].encrypted_content") {
					t.Errorf("carried reasoning reported as dropped: %q", l)
				}
			}
		})
		t.Run(name+"/untagged", func(t *testing.T) {
			stream, body, sl, bl := messagesReply(t, events)
			if strings.Contains(stream, blob) || strings.Contains(body, blob) {
				t.Errorf("an untagged blob that is not OpenAI's reached the client:\n%s\n%s", stream, body)
			}
			for _, l := range [][]string{sl, bl} {
				if !slices.Contains(l, "dropped output[0].encrypted_content") {
					t.Errorf("the untagged blob is not reported as dropped: %q", l)
				}
			}
		})
	}
}

func TestTaggedSignatureReplaysOnlyToItsProvider(t *testing.T) {
	blob, other := grokBlob(t), grokBlob(t)
	fernet := base64.URLEncoding.EncodeToString(append([]byte{0x80}, make([]byte, 8+16+16+32)...))
	req, err := ParseRequest([]byte(`{"model":"m","max_tokens":64,"messages":[
	 {"role":"user","content":"Hi"},
	 {"role":"assistant","content":[{"type":"thinking","thinking":"Grok.","signature":"grok#` + blob + `"},{"type":"text","text":"One."}]},
	 {"role":"user","content":"Again"},
	 {"role":"assistant","content":[{"type":"thinking","thinking":"Other.","signature":"other#` + other + `"},{"type":"text","text":"Two."}]},
	 {"role":"user","content":"Again"},
	 {"role":"assistant","content":[{"type":"thinking","thinking":"OpenAI.","signature":"` + fernet + `"},{"type":"text","text":"Three."}]},
	 {"role":"user","content":"Again"},
	 {"role":"assistant","content":[{"type":"thinking","thinking":"Bare.","signature":"` + other + `"},{"type":"text","text":"Four."}]},
	 {"role":"user","content":"Go on"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	sent := func(opts openairesponses.EncodeOptions) ([]string, []string) {
		body, losses, err := openairesponses.EncodeRequestWith(req, opts)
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
		var blobs []string
		for _, it := range out.Input {
			if it.Type == "reasoning" {
				blobs = append(blobs, it.EncryptedContent)
			}
		}
		return blobs, lossList(losses)
	}

	blobs, losses := sent(openairesponses.EncodeOptions{ReasoningTag: "grok"})
	if !slices.Equal(blobs, []string{blob}) {
		t.Errorf("tag grok sent %q, want only the untagged Grok blob", blobs)
	}
	for _, p := range []string{"messages[3].content[0]", "messages[5].content[0]", "messages[7].content[0]"} {
		if !slices.Contains(losses, "dropped "+p) {
			t.Errorf("losses %q do not report %s dropped", losses, p)
		}
	}
	if slices.Contains(losses, "dropped messages[1].content[0]") {
		t.Errorf("the Grok reasoning is reported dropped: %q", losses)
	}

	blobs, losses = sent(openairesponses.EncodeOptions{})
	if !slices.Equal(blobs, []string{fernet}) {
		t.Errorf("no tag sent %q, want only the OpenAI blob", blobs)
	}
	if !slices.Contains(losses, "dropped messages[1].content[0]") {
		t.Errorf("losses %q: the Grok reasoning is not reported dropped without its tag", losses)
	}
}
