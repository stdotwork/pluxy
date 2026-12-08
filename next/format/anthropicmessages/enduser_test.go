package anthropicmessages

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/format/geminigenerate"
	"github.com/stdotwork/pluxy/next/format/openaichat"
	"github.com/stdotwork/pluxy/next/format/openairesponses"
	"github.com/stdotwork/pluxy/next/llm"
)

func TestEndUserBecomesMetadataUserID(t *testing.T) {
	long := strings.Repeat("é", maxUserIDLength+1)
	atLimit := strings.Repeat("é", maxUserIDLength)
	tooLong := fmt.Sprintf("Messages metadata.user_id takes at most %d characters", maxUserIDLength)
	chat := func(extra string) string {
		return `{"model":"claude-sonnet-4-5",` + extra + `"messages":[{"role":"user","content":"hi"}]}`
	}
	responses := func(extra string) string {
		return `{"model":"claude-sonnet-4-5",` + extra + `"input":"hi"}`
	}
	for _, c := range []struct {
		name, format, body, wantUserID string
		wantLosses                     map[string]string
	}{
		{name: "chat user", format: llm.FormatOpenAIChat, body: chat(`"user":"u-1",`), wantUserID: "u-1"},
		{name: "chat safety_identifier", format: llm.FormatOpenAIChat, body: chat(`"safety_identifier":"s-1",`), wantUserID: "s-1"},
		{name: "chat both", format: llm.FormatOpenAIChat, body: chat(`"user":"u-1","safety_identifier":"s-1",`), wantUserID: "s-1",
			wantLosses: map[string]string{"user": "metadata.user_id already carries safety_identifier"}},
		{name: "responses user", format: llm.FormatOpenAIResponses, body: responses(`"user":"u-2",`), wantUserID: "u-2"},
		{name: "responses both", format: llm.FormatOpenAIResponses, body: responses(`"safety_identifier":"s-2","user":"u-2",`), wantUserID: "s-2",
			wantLosses: map[string]string{"user": "metadata.user_id already carries safety_identifier"}},
		{name: "at the limit", format: llm.FormatOpenAIChat, body: chat(`"user":"` + atLimit + `",`), wantUserID: atLimit},
		{name: "too long", format: llm.FormatOpenAIChat, body: chat(`"user":"` + long + `",`),
			wantLosses: map[string]string{"user": tooLong}},
		{name: "too long falls back to user", format: llm.FormatOpenAIChat, body: chat(`"safety_identifier":"` + long + `","user":"u-3",`), wantUserID: "u-3",
			wantLosses: map[string]string{"safety_identifier": tooLong}},
		{name: "chat metadata is not an end user", format: llm.FormatOpenAIChat, body: chat(`"metadata":{"user_id":"m-1"},`),
			wantLosses: map[string]string{"metadata": "no place for it in " + format}},
		{name: "gemini", format: llm.FormatGeminiGenerate, body: `{"contents":[{"role":"user","parts":[{"text":"hi"}]}]}`},
	} {
		t.Run(c.name, func(t *testing.T) {
			var req llm.Request
			var err error
			switch c.format {
			case llm.FormatOpenAIChat:
				req, err = openaichat.ParseRequest([]byte(c.body))
			case llm.FormatOpenAIResponses:
				req, err = openairesponses.ParseRequest([]byte(c.body))
			case llm.FormatGeminiGenerate:
				req, err = geminigenerate.ParseRequest("claude-sonnet-4-5", false, []byte(c.body))
			}
			if err != nil {
				t.Fatal(err)
			}
			body, losses, err := EncodeRequest(req)
			if err != nil {
				t.Fatal(err)
			}
			var out struct {
				Metadata *struct {
					UserID string `json:"user_id"`
				} `json:"metadata"`
			}
			if err := json.Unmarshal(body, &out); err != nil {
				t.Fatal(err)
			}
			got := ""
			if out.Metadata != nil {
				got = out.Metadata.UserID
			}
			if got != c.wantUserID {
				t.Errorf("metadata.user_id %q, want %q: %s", got, c.wantUserID, body)
			}
			gotLosses := map[string]string{}
			for _, l := range losses {
				switch l.Path {
				case "user", "safety_identifier", "metadata":
					gotLosses[l.Path] = l.Detail
				}
			}
			want := c.wantLosses
			if want == nil {
				want = map[string]string{}
			}
			if !reflect.DeepEqual(gotLosses, want) {
				t.Errorf("losses %v, want %v", gotLosses, want)
			}
		})
	}
}
