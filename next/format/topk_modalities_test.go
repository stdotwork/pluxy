package format_test

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/stdotwork/pluxy/next/format/anthropicmessages"
	"github.com/stdotwork/pluxy/next/format/geminigenerate"
	"github.com/stdotwork/pluxy/next/format/openaichat"
	"github.com/stdotwork/pluxy/next/format/openairesponses"
	"github.com/stdotwork/pluxy/next/llm"
)

func geminiTopKRequest(t *testing.T, generationConfig string) llm.Request {
	t.Helper()
	body := `{"contents":[{"role":"user","parts":[{"text":"hi"}]}],"generationConfig":` + generationConfig + `}`
	req, err := geminigenerate.ParseRequest("gemini-2.5-flash", false, []byte(body))
	if err != nil {
		t.Fatal(err)
	}
	return roundTripReq(t, req)
}

func droppedPaths(losses []llm.Loss) []string {
	var paths []string
	for _, l := range losses {
		if l.Kind == llm.LossDropped {
			paths = append(paths, l.Path)
		}
	}
	slices.Sort(paths)
	return paths
}

func TestGeminiTopKAndModalitiesAreReadIntoOptions(t *testing.T) {
	req := geminiTopKRequest(t, `{"topK":40,"responseModalities":["TEXT","Image"],"topP":0.5}`)
	if req.Options.TopK == nil || *req.Options.TopK != 40 {
		t.Errorf("top_k = %v, want 40", req.Options.TopK)
	}
	if want := []string{"text", "image"}; !slices.Equal(req.Options.ResponseModalities, want) {
		t.Errorf("response_modalities = %v, want %v", req.Options.ResponseModalities, want)
	}
	if got := string(req.Origin.Raw); got != "" && got != "null" {
		var raw map[string]json.RawMessage
		if err := json.Unmarshal(req.Origin.Raw, &raw); err != nil {
			t.Fatal(err)
		}
		if _, ok := raw["generationConfig"]; ok {
			t.Errorf("generationConfig is still in the origin's raw: %s", got)
		}
	}
}

func TestGeminiTopKAndModalitiesThatAreNotReadStayInRaw(t *testing.T) {
	for _, gen := range []string{
		`{"topK":0}`, `{"topK":-3}`, `{"topK":1.5}`, `{"topK":"40"}`,
		`{"responseModalities":[]}`, `{"responseModalities":"TEXT"}`, `{"responseModalities":["TEXT",3]}`, `{"responseModalities":["TEXT",""]}`,
	} {
		req := geminiTopKRequest(t, gen)
		if req.Options.TopK != nil || len(req.Options.ResponseModalities) != 0 {
			t.Errorf("%s was read into options: %+v", gen, req.Options)
		}
		out, _, err := geminigenerate.EncodeRequestWith(req, geminigenerate.EncodeOptions{})
		if err != nil {
			t.Errorf("%s: %v", gen, err)
			continue
		}
		var got struct {
			GenerationConfig map[string]json.RawMessage `json:"generationConfig"`
		}
		var want map[string]json.RawMessage
		if json.Unmarshal(out, &got) != nil || json.Unmarshal([]byte(gen), &want) != nil {
			t.Fatalf("%s: unreadable output %s", gen, out)
		}
		for k, v := range want {
			if string(got.GenerationConfig[k]) != string(v) {
				t.Errorf("%s went on as %s", gen, got.GenerationConfig[k])
			}
		}
	}
}

func TestGeminiTopKAndModalitiesSameFormatBodyIsUnchanged(t *testing.T) {
	const gen = `{"candidateCount":2,"responseModalities":["TEXT","IMAGE"],"temperature":0.2,"topK":40,"topP":0.9}`
	out, losses, err := geminigenerate.EncodeRequestWith(geminiTopKRequest(t, gen), geminigenerate.EncodeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(losses) != 0 {
		t.Errorf("losses on a same-format request: %+v", losses)
	}
	var got struct {
		GenerationConfig json.RawMessage `json:"generationConfig"`
	}
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatal(err)
	}
	if string(got.GenerationConfig) != gen {
		t.Errorf("generationConfig = %s, want %s", got.GenerationConfig, gen)
	}
}

func TestGeminiTopKAndModalitiesToChat(t *testing.T) {
	req := geminiTopKRequest(t, `{"topK":40,"responseModalities":["IMAGE","TEXT"]}`)

	out, losses, err := openaichat.EncodeRequestWith(req, openaichat.EncodeOptions{TopK: true, Modalities: true})
	if err != nil {
		t.Fatal(err)
	}
	var sent struct {
		TopK       *int     `json:"top_k"`
		Modalities []string `json:"modalities"`
	}
	if err := json.Unmarshal(out, &sent); err != nil {
		t.Fatal(err)
	}
	if sent.TopK == nil || *sent.TopK != 40 || !slices.Equal(sent.Modalities, []string{"image", "text"}) {
		t.Errorf("sent top_k %v and modalities %v", sent.TopK, sent.Modalities)
	}
	if len(losses) != 0 {
		t.Errorf("losses with both options on: %+v", losses)
	}

	out, losses, err = openaichat.EncodeRequestWith(req, openaichat.EncodeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	var none map[string]json.RawMessage
	if err := json.Unmarshal(out, &none); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"top_k", "modalities"} {
		if _, ok := none[k]; ok {
			t.Errorf("%s sent with the option off: %s", k, out)
		}
	}
	want := []string{"generationConfig.responseModalities", "generationConfig.topK"}
	if got := droppedPaths(losses); !slices.Equal(got, want) {
		t.Errorf("dropped %v, want %v", got, want)
	}

	_, losses, err = openaichat.EncodeRequestWith(req, openaichat.EncodeOptions{TopK: true})
	if err != nil {
		t.Fatal(err)
	}
	if got := droppedPaths(losses); !slices.Equal(got, []string{"generationConfig.responseModalities"}) {
		t.Errorf("with only top_k on, dropped %v", got)
	}
}

func TestGeminiTopKAndModalitiesToResponsesAndMessagesAreReported(t *testing.T) {
	req := geminiTopKRequest(t, `{"topK":40,"responseModalities":["TEXT"]}`)
	want := []string{"generationConfig.responseModalities", "generationConfig.topK"}

	_, losses, err := openairesponses.EncodeRequestWith(req, openairesponses.EncodeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if got := droppedPaths(losses); !slices.Equal(got, want) {
		t.Errorf("Responses dropped %v, want %v", got, want)
	}

	_, losses, err = anthropicmessages.EncodeRequestWith(req, anthropicmessages.EncodeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if got := droppedPaths(losses); !slices.Equal(got, want) {
		t.Errorf("Messages dropped %v, want %v", got, want)
	}
}

func TestChatRequestWithoutTopKOrModalitiesReportsNothingAboutThem(t *testing.T) {
	req, err := openaichat.ParseRequest([]byte(`{"model":"gpt-4o","messages":[{"role":"user","content":"hi"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	for name, encode := range map[string]func() ([]llm.Loss, error){
		"responses": func() ([]llm.Loss, error) {
			_, l, err := openairesponses.EncodeRequestWith(req, openairesponses.EncodeOptions{})
			return l, err
		},
		"messages": func() ([]llm.Loss, error) {
			_, l, err := anthropicmessages.EncodeRequestWith(req, anthropicmessages.EncodeOptions{})
			return l, err
		},
	} {
		losses, err := encode()
		if err != nil {
			t.Fatal(err)
		}
		for _, l := range losses {
			if l.Path == "top_k" || l.Path == "response_modalities" {
				t.Errorf("%s: %+v", name, l)
			}
		}
	}
}
