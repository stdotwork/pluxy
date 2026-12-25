package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync"

	"github.com/stdotwork/pluxy/internal/jsonscan"
	"github.com/stdotwork/pluxy/sdk"
	"github.com/stdotwork/pluxy/sdk/format/anthropicmessages"
	"github.com/stdotwork/pluxy/sdk/llm"
)

// Anthropic refuses a web_search_result's encrypted_content or a citation's encrypted_index that
// another credential's search made: https://code.claude.com/docs/en/errors#invalid-encrypted-content-in-search-result-block

const searchOwnerMax = 16384

type searchOwnersCache struct {
	mu    sync.Mutex
	owner map[[sha256.Size]byte]string
	ring  [][sha256.Size]byte
	next  int
}

var searchOwners searchOwnersCache

func (c *searchOwnersCache) remember(enc, account string) {
	if enc == "" || account == "" {
		return
	}
	key := sha256.Sum256([]byte(enc))
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.owner == nil {
		c.owner = map[[sha256.Size]byte]string{}
		c.ring = make([][sha256.Size]byte, searchOwnerMax)
	}
	if _, kept := c.owner[key]; kept {
		c.owner[key] = account
		return
	}
	old := c.ring[c.next]
	delete(c.owner, old)
	c.ring[c.next] = key
	c.next = (c.next + 1) % len(c.ring)
	c.owner[key] = account
}

func (c *searchOwnersCache) mintedBy(enc, account string) bool {
	if enc == "" || account == "" {
		return true
	}
	key := sha256.Sum256([]byte(enc))
	c.mu.Lock()
	defer c.mu.Unlock()
	owner, recorded := c.owner[key]
	return !recorded || owner == account
}

type replyEvent struct {
	Type         string `json:"type"`
	ContentBlock struct {
		Type      string          `json:"type"`
		Content   json.RawMessage `json:"content"`
		Citations []citation      `json:"citations"`
	} `json:"content_block"`
	Delta struct {
		Type     string   `json:"type"`
		Citation citation `json:"citation"`
	} `json:"delta"`
}

type citation struct {
	EncryptedIndex string `json:"encrypted_index"`
}

func rememberSearchResults(raw json.RawMessage, account string) {
	if account == "" || len(raw) == 0 || !mayCarrySearchResults(raw) {
		return
	}
	rememberParsedSearchResults(raw, account)
}

func rememberParsedSearchResults(raw json.RawMessage, account string) {
	var ev replyEvent
	if json.Unmarshal(raw, &ev) != nil {
		return
	}
	switch {
	case ev.Type == "content_block_start" && ev.ContentBlock.Type == "web_search_tool_result":
		var entries []struct {
			EncryptedContent string `json:"encrypted_content"`
		}
		if json.Unmarshal(ev.ContentBlock.Content, &entries) != nil {
			return
		}
		for _, e := range entries {
			searchOwners.remember(e.EncryptedContent, account)
		}
	case ev.Type == "content_block_start" && ev.ContentBlock.Type == "text":
		for _, c := range ev.ContentBlock.Citations {
			searchOwners.remember(c.EncryptedIndex, account)
		}
	case ev.Type == "content_block_delta" && ev.Delta.Type == "citations_delta":
		searchOwners.remember(ev.Delta.Citation.EncryptedIndex, account)
	}
}

func mayCarrySearchResults(raw []byte) bool {
	var space [8]jsonscan.Member
	members, ok := jsonscan.AppendObject(space[:0], raw)
	if !ok {
		return true
	}
	typ, known := jsonscan.FieldValue(members, "type")
	switch {
	case !known:
		return true
	case typ == nil:
		return false
	case string(typ) == `"content_block_delta"`:
		if jsonscan.RepeatedField(members, "delta") {
			return true
		}
		delta, _ := jsonscan.FieldValue(members, "delta")
		return delta != nil && mayCite(delta)
	}
	return string(typ) == `"content_block_start"` || !jsonscan.IsPlainString(typ)
}

func mayCite(delta []byte) bool {
	var space [4]jsonscan.Member
	members, ok := jsonscan.AppendObject(space[:0], delta)
	if !ok {
		return true
	}
	typ, known := jsonscan.FieldValue(members, "type")
	return !known || typ != nil && (string(typ) == `"citations_delta"` || !jsonscan.IsPlainString(typ))
}

var foreignSearchRefusals = []string{
	"invalid encrypted_content in search_result block",
	"invalid encrypted_index in text block",
	"failed to decrypt web search result content",
}

func foreignSearchRefused(e *llm.Error) bool {
	if e == nil || e.Status != http.StatusBadRequest {
		return false
	}
	msg := strings.ToLower(strings.ReplaceAll(e.Message, "`", ""))
	for _, w := range foreignSearchRefusals {
		if strings.Contains(msg, w) {
			return true
		}
	}
	return false
}

func postResendingWithoutSearch(ctx context.Context, call sdk.Call, s settings, path string, body []byte, tr *llm.Translation, stream bool, out quotaSender) (*http.Response, error) {
	resp, err := post(ctx, call, s, path, body, tr.Passthrough, stream, out)
	var refused *llm.Error
	if !errors.As(err, &refused) || !foreignSearchRefused(refused) || call.Request.DropPolicy == llm.DropReject {
		return resp, err
	}
	again, losses, derr := anthropicmessages.DropForeignSearch(body, func(string) bool { return false })
	if derr != nil || len(losses) == 0 {
		return nil, err
	}
	for _, l := range losses {
		tr.Losses = llm.AddLoss(tr.Losses, l)
	}
	return post(ctx, call, s, path, again, tr.Passthrough, stream, out)
}
