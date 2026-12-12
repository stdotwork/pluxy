package route

import (
	"context"
	"encoding/json"
	"slices"
	"testing"

	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
)

func imageRequest(policy string) llm.Request {
	image := llm.Part{Type: llm.PartImage, URL: "data:image/png;base64,AAAA"}
	return llm.Request{Model: "m", DropPolicy: policy, Items: []llm.Item{
		{Type: llm.ItemTypeMessage, Role: llm.RoleUser, Content: []llm.Part{{Type: llm.PartText, Text: "look"}, image}},
		{Type: llm.ItemTypeToolResult, CallID: "c", Output: "shot", Content: []llm.Part{{Type: llm.PartText, Text: "shot"}, image}},
		{Type: llm.ItemTypeMessage, Role: llm.RoleUser, Content: []llm.Part{image}},
	}}
}

func modalitiesRouter(t *testing.T, modalities map[string][]string, accounts ...Account) (*Router, *[]llm.Request) {
	t.Helper()
	r, err := New(Config{}, accounts, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	r.UseCatalogue(func(_ string, settings json.RawMessage, _ string) (protocol.Model, bool) {
		in, ok := modalities[string(settings)]
		return protocol.Model{InputModalities: in}, ok
	})
	return r, &[]llm.Request{}
}

func runWith(r *Router, sent *[]llm.Request, req llm.Request) []llm.Event {
	s := r.Generate(context.Background(), Request{LLM: req, Attempt: func(_ context.Context, _ string, _ protocol.Account, q llm.Request) Stream {
		*sent = append(*sent, q)
		return &fakeStream{events: ok()}
	}})
	defer s.Close()
	var out []llm.Event
	for {
		ev := s.Next()
		out = append(out, ev)
		if ev.Terminal() {
			return out
		}
	}
}

func imageCount(req llm.Request) int {
	n := 0
	for _, it := range req.Items {
		for _, p := range it.Content {
			if p.Type == llm.PartImage {
				n++
			}
		}
	}
	return n
}

func TestTextOnlyModelGetsNoImages(t *testing.T) {
	r, sent := modalitiesRouter(t, map[string][]string{"text": {"text"}}, Account{ID: "t1", Extension: "T", Settings: json.RawMessage("text"), Models: []ModelEntry{{Name: "m"}}})
	req := imageRequest(llm.DropReport)
	req.Native = &llm.Native{Format: llm.FormatOpenAIChat, Body: json.RawMessage(`{"model":"m"}`)}
	evs := runWith(r, sent, req)
	if len(*sent) != 1 || imageCount((*sent)[0]) != 0 {
		t.Fatalf("upstream got %d requests, images %d, want 1 request with none", len(*sent), imageCount((*sent)[0]))
	}
	got := (*sent)[0]
	if got.Native != nil {
		t.Errorf("the client's body still went along: %+v", got.Native)
	}
	if len(got.Items) != 2 || got.Items[1].Output != "shot" || len(got.Items[1].Content) != 1 {
		t.Errorf("items = %+v, want the user text and the tool result's text; the image-only message gone", got.Items)
	}
	var paths []string
	for _, l := range evs[0].Response.Translation.Losses {
		if l.Kind != llm.LossDropped {
			t.Errorf("loss %+v is not dropped", l)
		}
		paths = append(paths, l.Path)
	}
	if want := []string{"items[0].content[1]", "items[1].content[1]", "items[2].content[0]"}; !slices.Equal(paths, want) {
		t.Errorf("loss paths = %v, want %v", paths, want)
	}
}

func TestVisionAndUnknownModelsKeepImages(t *testing.T) {
	r, sent := modalitiesRouter(t, map[string][]string{"vision": {"text", "image"}}, Account{ID: "v1", Extension: "V", Settings: json.RawMessage("vision"), Models: []ModelEntry{{Name: "m"}}},
		Account{ID: "u1", Extension: "U", Models: []ModelEntry{{Name: "n"}}})
	runWith(r, sent, imageRequest(llm.DropReject))
	unknown := imageRequest(llm.DropReject)
	unknown.Model = "n"
	runWith(r, sent, unknown)
	if len(*sent) != 2 || imageCount((*sent)[0]) != 3 || imageCount((*sent)[1]) != 3 {
		t.Fatalf("upstream requests = %d, images %d and %d, want 2 requests of 3 images each", len(*sent), imageCount((*sent)[0]), imageCount((*sent)[1]))
	}
}

func TestRejectPolicyRefusesImagesForTextOnlyModelAndTriesAnotherAccount(t *testing.T) {
	r, sent := modalitiesRouter(t, map[string][]string{"text": {"text"}, "vision": {"text", "image"}},
		Account{ID: "t1", Extension: "T", Settings: json.RawMessage("text"), Models: []ModelEntry{{Name: "m"}}},
		Account{ID: "v1", Extension: "T", Settings: json.RawMessage("vision"), Models: []ModelEntry{{Name: "m"}}})
	evs := runWith(r, sent, imageRequest(llm.DropReject))
	if last := evs[len(evs)-1]; last.Type != llm.EventFinish {
		t.Fatalf("request failed: %+v", last.Error)
	}
	if len(*sent) != 1 || imageCount((*sent)[0]) != 3 {
		t.Errorf("upstream requests = %d, want one, to the account that takes images, with its 3 images", len(*sent))
	}

	only, sent := modalitiesRouter(t, map[string][]string{"text": {"text"}}, Account{ID: "t1", Extension: "T", Settings: json.RawMessage("text"), Models: []ModelEntry{{Name: "m"}}})
	evs = runWith(only, sent, imageRequest(llm.DropReject))
	e := evs[len(evs)-1].Error
	if e == nil || e.Code != llm.CodeUnsupported || len(e.Dropped) != 3 || len(*sent) != 0 {
		t.Errorf("got %+v after %d upstream requests, want unsupported naming 3 dropped paths and none sent", e, len(*sent))
	}
}
