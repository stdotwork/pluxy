package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/stdotwork/pluxy/sdk"
	"github.com/stdotwork/pluxy/sdk/format/openairesponses"
	"github.com/stdotwork/pluxy/sdk/llm"
)

type digest [sha256.Size]byte

func digestOf[T ~[]byte | ~string](parts ...T) digest {
	h := sha256.New()
	var size [8]byte
	for _, p := range parts {
		binary.BigEndian.PutUint64(size[:], uint64(len(p)))
		h.Write(size[:])
		h.Write([]byte(p))
	}
	return digest(h.Sum(nil))
}

type turn struct {
	conversation digest
	address      string
	url          string
	headers      digest
	fields       digest
	body         map[string]json.RawMessage
	input        []json.RawMessage
	size         int
}

type answered struct {
	response string
	fields   digest
	sent     int
	input    digest
	output   []digest
}

var continuesElsewhere = []string{"previous_response_id", "conversation", "generate", "background"}

func newTurn(ctx context.Context, call sdk.Call, ur *upstreamRequest, body []byte, s settings, a account) (*turn, bool) {
	info, _ := sdk.UpstreamInfo(ctx)
	if !s.SendOnlyNewInput || !websocketsOn(s, a) || codexClient(call.Request) || info.ProxyURL != "" {
		return nil, false
	}
	url, ok := socketURL(baseURL(s, a) + "/responses")
	if !ok {
		return nil, false
	}
	body = sdk.ApplyPayload(ctx, body)
	t := &turn{address: call.Account.ID + "\x00" + baseURL(s, a), url: url, size: len(body)}
	if json.Unmarshal(body, &t.body) != nil || json.Unmarshal(t.body["input"], &t.input) != nil || len(t.input) == 0 ||
		bytes.Contains(t.body["input"], []byte(`"item_reference"`)) {
		return nil, false
	}
	for _, name := range continuesElsewhere {
		if v, ok := t.body[name]; ok && string(v) != "null" {
			return nil, false
		}
	}
	var cacheKey string
	if json.Unmarshal(t.body["prompt_cache_key"], &cacheKey) != nil || cacheKey == "" {
		return nil, false
	}
	t.conversation = digestOf(call.Request.Caller, t.address, string(t.body["model"]), cacheKey)
	t.headers = headersDigest(call.Request, ur, s, a, info.Headers)
	var fields []string
	for _, name := range slices.Sorted(maps.Keys(t.body)) {
		if name != "input" {
			fields = append(fields, name, string(t.body[name]))
		}
	}
	t.fields = digestOf(fields...)
	if a.siwc {
		delete(t.body, "stream")
	}
	return t, true
}

func headersDigest(req llm.Request, ur *upstreamRequest, s settings, a account, extra map[string]string) digest {
	h := http.Header{}
	setHeaders(h, req, ur, s, a)
	if !a.siwc {
		h.Del("X-Client-Request-Id")
	}
	var b bytes.Buffer
	_ = h.Write(&b)
	return digestOf(b.Bytes(), raw(extra))
}

func (t *turn) follows(last *answered) bool {
	if last == nil || last.fields != t.fields || len(t.input) <= last.sent+len(last.output) ||
		digestOf(t.input[:last.sent]...) != last.input {
		return false
	}
	for i, want := range last.output {
		if got, ok := outputDigest(t.input[last.sent+i]); !ok || got != want {
			return false
		}
	}
	return !fromModel(t.input[last.sent+len(last.output)])
}

func fromModel(item json.RawMessage) bool {
	var o struct {
		Type string `json:"type"`
		Role string `json:"role"`
	}
	return json.Unmarshal(item, &o) != nil || o.Role == "assistant" || o.Type == "reasoning" || strings.HasSuffix(o.Type, "_call")
}

func (t *turn) message(last *answered) ([]byte, error) {
	m := maps.Clone(t.body)
	m["type"] = raw("response.create")
	if last != nil {
		m["previous_response_id"] = raw(last.response)
		m["input"] = raw(t.input[last.sent+len(last.output):])
	}
	return json.Marshal(m)
}

func (t *turn) answeredBy(response string, output []json.RawMessage) *answered {
	last := &answered{response: response, fields: t.fields, sent: len(t.input), input: digestOf(t.input...)}
	for _, item := range output {
		d, ok := outputDigest(item)
		if !ok {
			return nil
		}
		last.output = append(last.output, d)
	}
	return last
}

func outputDigest(item json.RawMessage) (digest, bool) {
	var o struct {
		Type             string          `json:"type"`
		Role             string          `json:"role"`
		Content          json.RawMessage `json:"content"`
		EncryptedContent string          `json:"encrypted_content"`
		CallID           string          `json:"call_id"`
		Namespace        string          `json:"namespace"`
		Name             string          `json:"name"`
		Arguments        string          `json:"arguments"`
		Input            string          `json:"input"`
	}
	if json.Unmarshal(item, &o) != nil {
		return digest{}, false
	}
	switch o.Type {
	case "reasoning":
		return digestOf(o.Type, o.EncryptedContent), o.EncryptedContent != ""
	case "message", "":
		texts, ok := outputTexts(o.Content)
		return digestOf(append([]string{"message"}, texts...)...), ok && o.Role == "assistant"
	case "function_call":
		return digestOf(o.Type, o.CallID, o.Namespace, o.Name, canonicalArguments(o.Arguments)), o.CallID != ""
	case "custom_tool_call":
		return digestOf(o.Type, o.CallID, o.Namespace, o.Name, o.Input), o.CallID != ""
	}
	return digest{}, false
}

func outputTexts(content json.RawMessage) ([]string, bool) {
	var text string
	if json.Unmarshal(content, &text) == nil {
		return []string{text}, true
	}
	var parts []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if json.Unmarshal(content, &parts) != nil {
		return nil, false
	}
	var texts []string
	for _, p := range parts {
		if p.Type != "output_text" {
			return nil, false
		}
		texts = append(texts, p.Text)
	}
	return texts, len(texts) > 0
}

func canonicalArguments(arguments string) string {
	if strings.TrimSpace(arguments) == "" {
		return "{}"
	}
	if !json.Valid([]byte(arguments)) {
		return arguments
	}
	dec := json.NewDecoder(strings.NewReader(arguments))
	dec.UseNumber()
	var v any
	if dec.Decode(&v) != nil {
		return arguments
	}
	return string(raw(v))
}

func send(ctx context.Context, call sdk.Call, ur *upstreamRequest, body []byte, s settings, a account, out *sdk.Stream) (*http.Response, error) {
	if t, ok := newTurn(ctx, call, ur, body, s, a); ok {
		if resp, sent, err := heldSockets.send(ctx, call.Request, t, ur, s, a, out); sent {
			return resp, err
		}
	}
	return post(ctx, call.Request, ur, body, s, a)
}

func (p *sockets) send(ctx context.Context, req llm.Request, t *turn, ur *upstreamRequest, s settings, a account, out *sdk.Stream) (resp *http.Response, sent bool, err error) {
	for again := false; ; again = true {
		c := p.claim(t)
		if c == nil {
			return nil, false, nil
		}
		ready := c.ready(ctx, t, p.limits)
		var last *answered
		if ready && t.follows(c.last) {
			last = c.last
		}
		if last == nil && p.tooBig(t) {
			p.discard(t, c)
			return nil, false, nil
		}
		if !ready {
			started := time.Now()
			if err := c.dial(ctx, req, t, ur, s, a, out, p.limits); err != nil {
				p.discard(t, c)
				if ctx.Err() != nil {
					return nil, true, ctx.Err()
				}
				switch {
				case keepsRefusingSockets(err):
					p.avoid(t, p.limits.refused)
				case time.Since(started) >= p.limits.slowDial:
					p.avoid(t, p.limits.slowPause)
				}
				return nil, false, nil
			}
		}
		resp, refusal, err := p.exchange(ctx, t, c, last, a, out)
		switch {
		case errors.Is(err, errTooBig):
			p.refuseSize(t)
			return nil, false, nil
		case err != nil:
			return nil, true, requestFailed(ctx, err)
		case !again && refusesContinuation(resp, refusal, last != nil):
			resp.Body.Close()
			continue
		case refusal == connectionLimitReached:
			resp.Body.Close()
			p.avoid(t, p.limits.refused)
			return nil, false, nil
		}
		return resp, true, nil
	}
}

func keepsRefusingSockets(err error) bool {
	var e *llm.Error
	return errors.As(err, &e) && (e.ProviderCode == openairesponses.CodeUpstreamWebsocketRefused ||
		e.Status == http.StatusForbidden || e.Message == cloudflareChallengeMessage)
}

const connectionLimitReached = "websocket_connection_limit_reached"

func refusesContinuation(resp *http.Response, code string, continued bool) bool {
	switch code {
	case connectionLimitReached:
		return true
	case openairesponses.CodePreviousResponseNotFound:
		return continued
	}
	return continued && resp.StatusCode == http.StatusBadRequest
}
