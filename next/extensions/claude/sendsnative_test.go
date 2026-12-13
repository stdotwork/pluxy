package main

import (
	"bytes"
	"reflect"
	"testing"

	"github.com/stdotwork/pluxy/next/format/anthropicmessages"
	"github.com/stdotwork/pluxy/next/llm"
)

func TestMessagesBodyIsBuiltWithoutItsParsedForm(t *testing.T) {
	bodies := map[string][]byte{
		"agent":    bigClaudeBody(3),
		"thinking": []byte(`{"model":"claude-sonnet-4-6","max_tokens":2000,"thinking":{"type":"enabled","budget_tokens":1024},"messages":[{"role":"user","content":"hi"},{"role":"assistant","content":[{"type":"thinking","thinking":"hm","signature":"sig"},{"type":"text","text":"yes"}]},{"role":"user","content":"go on"}]}`),
		"web":      []byte(`{"model":"claude-sonnet-4-6","max_tokens":2000,"tools":[{"type":"web_search_20250305","name":"web_search"},{"name":"f","input_schema":{"type":"object"}}],"messages":[{"role":"user","content":[{"type":"text","text":"look","cache_control":{"type":"ephemeral"}}]}]}`),
		"system":   []byte(`{"model":"claude-sonnet-4-6","max_tokens":2000,"system":"be brief","messages":[{"role":"user","content":"a"},{"role":"system","content":"mid"},{"role":"user","content":"b"}]}`),
	}
	for name, body := range bodies {
		for _, policy := range []string{llm.DropReport, llm.DropReject} {
			t.Run(name+"/"+policy, func(t *testing.T) {
				full, err := anthropicmessages.ParseRequest(body)
				if err != nil {
					t.Fatal(err)
				}
				if len(full.Items) == 0 {
					t.Fatal("the body parsed to no items")
				}
				full.DropPolicy = policy
				full.Options.ThinkingSuffix = "high"
				bare := full
				bare.Items, bare.Tools, bare.Origin = nil, nil, nil
				s := settings{CacheTTL: cacheTTL5m, RebuildMidSystemMessage: true}
				wantBody, wantTr, wantErr := buildBodyFor(full, s, serviceOptions(anthropicmessages.EncodeOptions{}, full, defaultBaseURL))
				gotBody, gotTr, gotErr := buildBodyFor(bare, s, serviceOptions(anthropicmessages.EncodeOptions{}, bare, defaultBaseURL))
				if (wantErr == nil) != (gotErr == nil) || wantErr != nil && wantErr.Error() != gotErr.Error() {
					t.Fatalf("error without the parsed form = %v, with it %v", gotErr, wantErr)
				}
				if !bytes.Equal(gotBody, wantBody) {
					t.Errorf("body without the parsed form differs:\n got %s\nwant %s", gotBody, wantBody)
				}
				if !reflect.DeepEqual(gotTr, wantTr) {
					t.Errorf("translation without the parsed form = %+v, want %+v", gotTr, wantTr)
				}
				if wantErr != nil {
					return
				}
				if wantReply, gotReply := replyNames(full, wantTr), replyNames(bare, gotTr); !reflect.DeepEqual(gotReply, wantReply) {
					t.Errorf("reply names without the parsed form = %v, want %v", gotReply, wantReply)
				}
			})
		}
	}
}
