package main

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/format/anthropicmessages"
	"github.com/stdotwork/pluxy/next/llm"
)

func TestRememberSearchResults(t *testing.T) {
	searchOwners = searchOwnersCache{}
	block := json.RawMessage(`{"type":"content_block_start","index":1,"content_block":{"type":"web_search_tool_result",` +
		`"tool_use_id":"srvtoolu_a","content":[` +
		`{"type":"web_search_result","url":"https://example.com/a","encrypted_content":"enc-a"},` +
		`{"type":"web_search_result","url":"https://example.com/b","encrypted_content":"enc-b"}]}}`)
	rememberSearchResults(block, "account-a")
	rememberSearchResults(json.RawMessage(`{"type":"content_block_start","index":2,"content_block":{"type":"text","text":""}}`), "account-a")
	rememberSearchResults(json.RawMessage(`not json`), "account-a")

	for _, enc := range []string{"enc-a", "enc-b"} {
		if !searchOwners.mintedBy(enc, "account-a") {
			t.Errorf("%s: not recorded for the account that received it", enc)
		}
		if searchOwners.mintedBy(enc, "account-b") {
			t.Errorf("%s: reported as minted for another account", enc)
		}
	}
	if !searchOwners.mintedBy("enc-c", "account-a") {
		t.Error("an unrecorded value is left out")
	}
}

func TestRememberSearchCitations(t *testing.T) {
	searchOwners = searchOwnersCache{}
	rememberSearchResults(json.RawMessage(`{"type":"content_block_delta","index":2,"delta":{"type":"citations_delta","citation":`+
		`{"type":"web_search_result_location","url":"https://example.com","encrypted_index":"idx-streamed"}}}`), "account-a")
	rememberSearchResults(json.RawMessage(`{"type":"content_block_start","index":2,"content_block":{"type":"text","text":"","citations":[`+
		`{"type":"web_search_result_location","url":"https://example.com","encrypted_index":"idx-whole"}]}}`), "account-a")
	rememberSearchResults(json.RawMessage(`{"type":"content_block_delta","index":2,"delta":{"type":"text_delta","text":"x"}}`), "account-a")

	for _, idx := range []string{"idx-streamed", "idx-whole"} {
		if !searchOwners.mintedBy(idx, "account-a") || searchOwners.mintedBy(idx, "account-b") {
			t.Errorf("%s: not recorded for the account that received it", idx)
		}
	}
}

func TestPassthroughDropsAnotherAccountsSearch(t *testing.T) {
	searchOwners = searchOwnersCache{}
	searchOwners.remember("enc-a", "account-a")
	searchOwners.remember("idx-a", "account-a")
	body := `{"model":"claude-opus-4-6","max_tokens":10,"messages":[{"role":"user","content":"find it"},{"role":"assistant","content":[` +
		`{"type":"server_tool_use","id":"srvtoolu_1","name":"web_search","input":{"query":"q"}},` +
		`{"type":"web_search_tool_result","tool_use_id":"srvtoolu_1","content":[{"type":"web_search_result","url":"https://example.com","title":"t","encrypted_content":"enc-a"}]},` +
		`{"type":"text","text":"Found.","citations":[{"type":"web_search_result_location","url":"https://example.com","title":"t","encrypted_index":"idx-a","cited_text":"c"}]}]},` +
		`{"role":"user","content":"and?"}]}`
	req := llm.Request{Model: "claude-opus-4-6", Native: &llm.Native{Format: llm.FormatAnthropicMessages, Body: json.RawMessage(body)}}
	for account, wantSearch := range map[string]bool{"account-a": true, "account-b": false} {
		out, tr, err := buildBodyFor(req, settings{}, anthropicmessages.EncodeOptions{
			SearchResultOwned: func(enc string) bool { return searchOwners.mintedBy(enc, account) },
		})
		if err != nil {
			t.Fatal(err)
		}
		sent := string(out)
		for _, marker := range []string{"enc-a", "idx-a", "server_tool_use"} {
			if strings.Contains(sent, marker) != wantSearch {
				t.Errorf("%s: body holds %s = %v, want %v: %s", account, marker, !wantSearch, wantSearch, sent)
			}
		}
		if !strings.Contains(sent, "Found.") {
			t.Errorf("%s: the answer text is gone: %s", account, sent)
		}
		dropped := 0
		for _, l := range tr.Losses {
			if l.Kind == llm.LossDropped && strings.Contains(l.Detail, "encrypted for another account") {
				dropped++
			}
		}
		if (dropped > 0) == wantSearch {
			t.Errorf("%s: losses = %+v", account, tr.Losses)
		}
	}
}
