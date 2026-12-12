package route

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
)

var pngImage = llm.Part{Type: llm.PartImage, URL: "data:image/png;base64,AAAA"}

func imageRequest(policy string) llm.Request {
	return llm.Request{Model: "m", DropPolicy: policy, Items: []llm.Item{
		{Type: llm.ItemTypeMessage, Role: llm.RoleUser, Content: []llm.Part{{Type: llm.PartText, Text: "look"}, pngImage}},
		{Type: llm.ItemTypeToolResult, CallID: "c", Output: "shot", Content: []llm.Part{{Type: llm.PartText, Text: "shot"}, pngImage}},
		{Type: llm.ItemTypeMessage, Role: llm.RoleUser, Content: []llm.Part{pngImage}},
	}}
}

func modalitiesRouter(t *testing.T, modalities map[string][]string, accounts ...Account) (*Router, *[]llm.Request) {
	t.Helper()
	r, err := New(Config{Strategy: StrategyFillFirst}, accounts, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	r.UseCatalog(func(_ context.Context, a Account, _ *protocol.Credential) (*protocol.ModelList, *llm.Error) {
		var models []protocol.Model
		for _, id := range []string{"m", "n"} {
			in, ok := modalities[a.ID+"/"+id]
			if !ok {
				in = modalities[a.ID]
			}
			models = append(models, protocol.Model{ID: id, InputModalities: in})
		}
		return &protocol.ModelList{From: protocol.ModelListFromAccount, Models: models}, nil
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
	r, sent := modalitiesRouter(t, map[string][]string{"t1": {"text"}}, Account{ID: "t1", Extension: "T"})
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
	if len(got.Items) != 3 || got.Items[1].Output != "shot" || len(got.Items[1].Content) != 1 {
		t.Errorf("items = %+v, want the user text, the tool result with its text and the image-only message kept", got.Items)
	}
	if last := got.Items[2]; len(last.Content) != 1 || !strings.Contains(last.Content[0].Text, "image omitted") {
		t.Errorf("the image-only last turn = %+v, want one text part saying the image was omitted, so the turn order stays", last)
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

func TestToolResultWithOnlyAnImageKeepsItsPlace(t *testing.T) {
	r, sent := modalitiesRouter(t, map[string][]string{"t1": {"text"}}, Account{ID: "t1", Extension: "T"})
	req := llm.Request{Model: "m", Items: []llm.Item{
		{Type: llm.ItemTypeMessage, Role: llm.RoleUser, Content: []llm.Part{{Type: llm.PartText, Text: "go"}}},
		{Type: llm.ItemTypeToolCall, CallID: "c", Name: "shot", Arguments: "{}"},
		{Type: llm.ItemTypeToolResult, CallID: "c", Content: []llm.Part{pngImage}},
	}}
	runWith(r, sent, req)
	got := (*sent)[0].Items
	if len(got) != 3 || got[2].Type != llm.ItemTypeToolResult || !strings.Contains(got[2].Output, "image omitted") {
		t.Errorf("items = %+v, want the tool result kept with a note instead of the image", got)
	}
}

func TestTextOnlyModelWithoutImagesKeepsTheClientsBody(t *testing.T) {
	r, sent := modalitiesRouter(t, map[string][]string{"t1": {"text"}}, Account{ID: "t1", Extension: "T"})
	req := llm.Request{Model: "m", Native: &llm.Native{Format: llm.FormatOpenAIChat, Body: json.RawMessage(`{"model":"m"}`)},
		Items: []llm.Item{{Type: llm.ItemTypeMessage, Role: llm.RoleUser, Content: []llm.Part{{Type: llm.PartText, Text: "hi"}}}}}
	runWith(r, sent, req)
	if len(*sent) != 1 || (*sent)[0].Native == nil {
		t.Errorf("sent = %+v, want the client's body kept when no image was removed", *sent)
	}
}

func TestVisionAndUnknownModelsKeepImages(t *testing.T) {
	r, sent := modalitiesRouter(t, map[string][]string{"v1/m": {"text", "Image"}}, Account{ID: "v1", Extension: "V"})
	runWith(r, sent, imageRequest(llm.DropReject))
	unknown := imageRequest(llm.DropReject)
	unknown.Model = "n"
	runWith(r, sent, unknown)
	if len(*sent) != 2 || imageCount((*sent)[0]) != 3 || imageCount((*sent)[1]) != 3 {
		t.Fatalf("upstream requests = %d, images %d and %d, want 2 requests of 3 images each", len(*sent), imageCount((*sent)[0]), imageCount((*sent)[1]))
	}
}

func TestAccountWithConfiguredModelsKeepsImagesWhateverWasListed(t *testing.T) {
	r, sent := modalitiesRouter(t, map[string][]string{"c1": {"text"}}, Account{ID: "c1", Extension: "T", Models: []ModelEntry{{Name: "m"}}})
	r.ServedModels(context.Background())
	runWith(r, sent, imageRequest(llm.DropReject))
	if len(*sent) != 1 || imageCount((*sent)[0]) != 3 {
		t.Errorf("upstream requests = %d, want one with its 3 images: an account that names its models has no modalities", len(*sent))
	}
}

func TestRejectPolicyRefusesImagesForTextOnlyModelAndTriesAnotherAccount(t *testing.T) {
	r, sent := modalitiesRouter(t, map[string][]string{"t1": {"text"}, "v1": {"text", "image"}}, Account{ID: "t1", Extension: "T"}, Account{ID: "v1", Extension: "T"})
	var tried []string
	req := Request{LLM: imageRequest(llm.DropReject), AttemptFailed: func(f llm.Tried) { tried = append(tried, f.Result) }}
	req.Attempt = func(_ context.Context, _ string, _ protocol.Account, q llm.Request) Stream {
		*sent = append(*sent, q)
		return &fakeStream{events: ok()}
	}
	s := r.Generate(context.Background(), req)
	defer s.Close()
	for ev := s.Next(); !ev.Terminal(); ev = s.Next() {
	}
	if len(*sent) != 1 || imageCount((*sent)[0]) != 3 || !slices.Equal(tried, []string{"unsupported"}) {
		t.Errorf("upstream requests = %d, refusals %v, want the text-only account refused first and one request, with its 3 images, to the account that takes images", len(*sent), tried)
	}

	only, sent := modalitiesRouter(t, map[string][]string{"t1": {"text"}}, Account{ID: "t1", Extension: "T"})
	evs := runWith(only, sent, imageRequest(llm.DropReject))
	e := evs[len(evs)-1].Error
	if e == nil || e.Code != llm.CodeUnsupported || len(e.Dropped) != 3 || len(*sent) != 0 {
		t.Errorf("got %+v after %d upstream requests, want unsupported naming 3 dropped paths and none sent", e, len(*sent))
	}
}
