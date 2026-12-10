package openairesponses_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/format/openairesponses"
	"github.com/stdotwork/pluxy/next/llm"
)

func nativeInput(t *testing.T, req llm.Request) []map[string]any {
	t.Helper()
	var body struct {
		Input []map[string]any `json:"input"`
	}
	if err := json.Unmarshal(req.Native.Body, &body); err != nil {
		t.Fatal(err)
	}
	return body.Input
}

func TestReplayedImageWaitsForToolOutputs(t *testing.T) {
	req, err := openairesponses.ParseRequest([]byte(`{"model":"m","input":[{"type":"function_call","call_id":"c1","name":"draw","arguments":"{}"},{"type":"image_generation_call","id":"ig_pluxy_0123456789abcdef01234567","status":"completed","output_format":"webp","result":"AQID"},{"type":"function_call_output","call_id":"c1","output":"done"},{"type":"local_shell_call_output","call_id":"c0","output":"ok"},{"type":"message","role":"user","content":"Again."}]}`))
	if err != nil {
		t.Fatal(err)
	}
	var types []string
	for _, it := range nativeInput(t, req) {
		types = append(types, it["type"].(string))
	}
	if got := strings.Join(types, ","); got != "function_call,function_call_output,local_shell_call_output,message,message" {
		t.Fatalf("input types = %s, want the image after the call's output", got)
	}
	if img := req.Items[3]; img.Role != llm.RoleUser || len(img.Content) != 1 || img.Content[0].URL != "data:image/webp;base64,AQID" {
		t.Errorf("items[3] = %+v, want the webp image as a user image", img)
	}
}

func TestReplayedImagesKeepOnlyTheNewestWithinTheBudget(t *testing.T) {
	big := strings.Repeat("A", 5<<20)
	image := func(id string) map[string]any {
		return map[string]any{"type": "image_generation_call", "id": "ig_pluxy_" + id, "status": "completed", "result": big}
	}
	body, err := json.Marshal(map[string]any{"model": "m", "input": []any{
		image("000000000000000000000001"),
		map[string]any{"type": "message", "role": "user", "content": "Bluer."},
		image("000000000000000000000002"),
	}})
	if err != nil {
		t.Fatal(err)
	}
	req, err := openairesponses.ParseRequest(body)
	if err != nil {
		t.Fatal(err)
	}
	input := nativeInput(t, req)
	if len(input) != 2 || input[0]["content"] != "Bluer." || input[1]["role"] != llm.RoleUser {
		t.Errorf("input = %d items, want the user's message and the newest image only", len(input))
	}
}

func TestUnusableOwnItemsAreLeftOut(t *testing.T) {
	for _, item := range []string{
		`{"type":"image_generation_call","id":"ig_pluxy_0123456789abcdef01234567","status":"completed","result":"not base64!"}`,
		`{"type":"image_generation_call","id":"ig_pluxy_0123456789abcdef01234567","status":"completed","result":5}`,
		`{"type":"web_search_call","id":"ws_pluxy_0123456789abcdef01234567","status":1}`,
	} {
		req, err := openairesponses.ParseRequest([]byte(`{"model":"m","input":[` + item + `]}`))
		if err != nil {
			t.Fatal(err)
		}
		if got := string(req.Native.Body); got != `{"model":"m","input":[]}` || len(req.Items) != 0 {
			t.Errorf("%s: native body = %s, items = %d, want an empty input", item, got, len(req.Items))
		}
	}
}

func TestReplayFindsTheInputUnderAnySpelling(t *testing.T) {
	image := `{"type":"image_generation_call","id":"ig_pluxy_0123456789abcdef01234567","status":"completed","result":"AQID"}`
	replayed := `{"type":"message","role":"user","content":[{"type":"input_image","image_url":"data:image/png;base64,AQID","detail":"auto"}]}`
	for _, key := range []string{`\u0069nput`, `Input`, `INPUT`} {
		body := `{"model":"m","` + key + `":[` + image + `]}`
		want := `{"model":"m","` + key + `":[` + replayed + `]}`
		req, err := openairesponses.ParseRequest([]byte(body))
		if err != nil {
			t.Fatal(err)
		}
		if string(req.Native.Body) != want || len(req.Items) != 1 {
			t.Errorf("%s: native body = %s, items = %d, want %s and one item", key, req.Native.Body, len(req.Items), want)
		}
		if origin := string(req.Origin.Raw); strings.Contains(origin, "ig_pluxy_") {
			t.Errorf("%s: origin = %s, want no pluxy item", key, origin)
		}
		if got := string(openairesponses.ReplayOwnItems([]byte(body))); got != want {
			t.Errorf("%s: ReplayOwnItems = %s, want %s", key, got, want)
		}
	}
}
