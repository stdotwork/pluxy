package openairesponses

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/stdotwork/pluxy/internal/jsonscan"
	"github.com/stdotwork/pluxy/sdk/format/internal/clienttools"
	"github.com/stdotwork/pluxy/sdk/format/internal/rawjson"
	"github.com/stdotwork/pluxy/sdk/format/internal/replysize"
	"github.com/stdotwork/pluxy/sdk/format/internal/streamerror"
	"github.com/stdotwork/pluxy/sdk/format/openaichat"
	"github.com/stdotwork/pluxy/sdk/format/sse"
	"github.com/stdotwork/pluxy/sdk/llm"
	"github.com/stdotwork/pluxy/sdk/wirecase"
)

var echoFields = []string{"instructions", "max_output_tokens", "max_tool_calls", "parallel_tool_calls", "previous_response_id",
	"prompt_cache_key", "reasoning", "safety_identifier", "service_tier", "store", "temperature", "text", "tool_choice", "tools",
	"top_logprobs", "top_p", "truncation", "user", "metadata"}

func echo(req llm.Request) map[string]json.RawMessage {
	out := map[string]json.RawMessage{}
	if req.Native == nil || req.Native.Format != format {
		return out
	}
	m := rawjson.Object(req.Native.Body)
	for _, k := range echoFields {
		if v, ok := m[k]; ok {
			out[k] = v
		}
	}
	return out
}

func frameType(raw json.RawMessage) string {
	if len(raw) == 0 || raw[0] != '{' {
		return ""
	}
	var e struct {
		Type string `json:"type"`
	}
	if jsonscan.Unmarshal(raw, &e) != nil {
		return ""
	}
	return e.Type
}

func upstreamEvent(raw json.RawMessage) string {
	typ := frameType(raw)
	if typ == "error" || strings.HasPrefix(typ, "response.") {
		return typ
	}
	return ""
}

type item struct {
	kind         string
	id           string
	callID       string
	name         string
	text         strings.Builder
	done         bool
	opaque       string
	citations    []llm.Citation
	out          int
	query        string
	queries      []string
	sources      []llm.Source
	input        strings.Builder
	streamed     bool
	status       string
	results      json.RawMessage
	hasResults   bool
	ref          *clienttools.Ref
	decoder      clienttools.InputDecoder
	finalInput   string
	inputWhole   bool
	inputRead    bool
	media        *llm.OutputMedia
	outputFormat string
}

type builder struct {
	req        llm.Request
	id         string
	created    int64
	items      map[int]*item
	order      []*item
	nextOut    int
	search     searches
	messages   int
	reasons    int
	finish     *llm.Finish
	usage      *llm.Usage
	losses     []llm.Loss
	lost       map[string]bool
	lossSize   int
	mediaBytes int
	upFormat   string
	refs       map[string]clienttools.Ref
	refsRead   bool
}

const (
	ownSearchPrefix = "ws_pluxy_"
	ownImagePrefix  = "ig_pluxy_"
	codexRateLimits = "codex.rate_limits"
)

func randID(prefix string) string {
	var x [12]byte
	_, _ = rand.Read(x[:])
	return prefix + hex.EncodeToString(x[:])
}

func newBuilder(req llm.Request) *builder {
	return &builder{req: req, items: map[int]*item{}}
}

func (b *builder) start(r *llm.ResponseInfo) {
	b.id = r.ID
	if b.id == "" {
		b.id = randID("resp_")
	}
	b.created = r.Created
	if b.created == 0 {
		b.created = time.Now().Unix()
	}
	b.upFormat = r.Format
	if m := rawjson.Object(r.Raw); len(m) > 0 {
		keys := make([]string, 0, len(m))
		for k := range m {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		for _, k := range keys {
			b.lose("response."+k, "reply field with no place in a Response")
		}
	}
}

func (b *builder) lose(path, detail string) { b.note(llm.LossDropped, path, detail) }

func (b *builder) loseUnstarted(ev llm.Event) {
	b.lose("output["+strconv.Itoa(ev.Index)+"]", "a "+string(ev.Type)+" event for an item that never started")
}

func (b *builder) note(kind, path, detail string) {
	if b.lost[path] {
		return
	}
	if len(b.losses) <= llm.MaxLosses {
		if b.lost == nil {
			b.lost = map[string]bool{}
		}
		b.lost[path] = true
		b.lossSize += len(path) + len(detail)
	}
	b.losses = llm.AddLoss(b.losses, llm.Loss{Kind: kind, Path: path, Detail: detail})
}

func (b *builder) open(idx int, s *llm.ItemStart) *item {
	it := &item{kind: s.Kind, callID: s.CallID, name: s.Name, out: b.nextOut}
	b.nextOut++
	switch s.Kind {
	case llm.ItemMessage:
		it.id = "msg_" + b.id + "_" + strconv.Itoa(b.messages)
		b.messages++
	case llm.ItemReasoning:
		it.id = "rs_" + b.id + "_" + strconv.Itoa(b.reasons)
		b.reasons++
	case llm.ItemToolCall:
		it.id = "fc_" + s.CallID
		if it.ref = b.clientTool(s.Name); it.ref != nil {
			switch it.ref.Kind {
			case clienttools.KindCustom:
				it.id = "ctc_" + s.CallID
			case clienttools.KindSearch:
				it.id = "tsc_" + s.CallID
			}
		}
	}
	b.items[idx] = it
	b.order = append(b.order, it)
	return it
}

const (
	itemImageGeneration = "image_generation_call"
	imageItemOverhead   = len(`{"id":"","type":"image_generation_call","status":"completed","output_format":"","result":""},`)
)

func imageOutputFormat(mediaType string) string {
	base, ok := llm.MediaBaseType(mediaType)
	if !ok || !wirecase.HasTopType(base, "image") {
		return ""
	}
	_, sub, _ := strings.Cut(wirecase.MediaType(base), "/")
	if sub == "jpg" {
		return "jpeg"
	}
	return sub
}

func imageItem(it *item, added bool) obj {
	status, result := "completed", ""
	if added {
		status = "in_progress"
	} else {
		result = it.media.Data
	}
	return obj{"id": it.id, "type": itemImageGeneration, "status": status, "output_format": it.outputFormat, "result": result}
}

func imageItemSize(it *item) int {
	return replysize.Text(it.id) + replysize.Text(it.outputFormat) + replysize.Text(it.media.Data) + imageItemOverhead
}

func (b *builder) addImage(m *llm.OutputMedia) *item {
	if m == nil {
		return nil
	}
	if m.Kind != llm.MediaImage || b.upFormat == format {
		b.loseMedia(m)
		return nil
	}
	if err := llm.ValidOutputMedia(m); err != nil {
		b.lose("media.image", "invalid or unsafe output media")
		return nil
	}
	if b.mediaBytes+len(m.Data) > llm.MaxOutputMediaReplyBytes {
		b.lose("media.image", fmt.Sprintf("left out: output media passed %d MiB, the per-reply limit", llm.MaxOutputMediaReplyBytes>>20))
		return nil
	}
	mc := *m
	b.mediaBytes += len(mc.Data)
	it := &item{kind: itemImageGeneration, id: randID(ownImagePrefix), out: b.nextOut, done: true,
		media: &mc, outputFormat: imageOutputFormat(mc.MediaType)}
	b.nextOut++
	b.order = append(b.order, it)
	return it
}

func (b *builder) loseMedia(m *llm.OutputMedia) {
	if m != nil {
		b.lose("media."+m.Kind, "a Response has no safe place for this generated media")
	}
}

func (b *builder) incomplete() bool {
	return b.finish != nil && (b.finish.Reason == llm.FinishLength || b.finish.Reason == llm.FinishContentFilter)
}

func (b *builder) itemStatus() string {
	if b.incomplete() {
		return "incomplete"
	}
	return "completed"
}

type obj = map[string]any

func textPart(text string, annotations []any) obj {
	if annotations == nil {
		annotations = []any{}
	}
	return obj{"type": "output_text", "annotations": annotations, "logprobs": []any{}, "text": text}
}

func urlAnnotations(citations []llm.Citation, text string) []any {
	if len(citations) == 0 {
		return []any{}
	}
	maxRunes := utf8.RuneCountInString(text)
	out := make([]any, 0, len(citations))
	for _, c := range citations {
		if !llm.ValidCitationURL(c.URL) {
			continue
		}
		ann := obj{"type": "url_citation", "url": c.URL, "title": c.Title, "start_index": 0, "end_index": maxRunes}
		if c.StartIndex != nil && c.EndIndex != nil && *c.StartIndex >= 0 && *c.EndIndex >= *c.StartIndex && *c.EndIndex <= maxRunes {
			ann["start_index"] = *c.StartIndex
			ann["end_index"] = *c.EndIndex
		}
		out = append(out, ann)
	}
	return out
}

func (b *builder) doneItem(it *item, final bool) obj {
	switch it.kind {
	case itemWebSearch:
		return searchItem(it, false)
	case itemImageGeneration:
		return imageItem(it, false)
	case llm.ItemMessage:
		text := it.text.String()
		return obj{"id": it.id, "type": "message", "status": b.itemStatus(), "role": "assistant", "content": []any{textPart(text, urlAnnotations(it.citations, text))}}
	case llm.ItemReasoning:
		o := obj{"id": it.id, "type": "reasoning", "summary": []any{obj{"type": "summary_text", "text": it.text.String()}}}
		switch {
		case it.opaque != "":
			o["encrypted_content"] = it.opaque
		case !final:
			o["encrypted_content"] = ""
		}
		return o
	}
	return b.callItem(it, b.itemStatus(), true)
}

func (b *builder) clientTool(name string) *clienttools.Ref {
	if b.upFormat == format {
		return nil
	}
	if !b.refsRead {
		b.refs, b.refsRead = clienttools.Refs(b.req), true
	}
	if ref, ok := b.refs[name]; ok {
		return &ref
	}
	return nil
}

func (b *builder) callItem(it *item, status string, done bool) obj {
	if it.ref != nil {
		switch it.ref.Kind {
		case clienttools.KindCustom:
			input := ""
			if done {
				input, _ = b.customInput(it)
			}
			o := obj{"id": it.id, "type": "custom_tool_call", "status": status, "call_id": it.callID, "name": it.ref.Name, "input": input}
			if it.ref.Namespace != "" {
				o["namespace"] = it.ref.Namespace
			}
			return o
		case clienttools.KindSearch:
			arguments := json.RawMessage("{}")
			if done {
				var ok bool
				if arguments, ok = clienttools.SearchCallArguments(it.text.String()); !ok {
					status = "incomplete"
					b.note(llm.LossApproximated, clienttools.OutputPath(it.out, "arguments"), "tool_search arguments that are not a JSON object, sent as {}")
				}
			}
			return obj{"id": it.id, "type": "tool_search_call", "status": status, "call_id": it.callID, "execution": "client", "arguments": arguments}
		}
	}
	arguments := ""
	if done {
		arguments = it.text.String()
	}
	o := obj{"id": it.id, "type": "function_call", "status": status, "arguments": arguments, "call_id": it.callID, "name": it.name}
	if it.ref != nil {
		o["name"], o["namespace"] = it.ref.Name, it.ref.Namespace
		if collaborationPlaintextArgs(it.ref) {
			o["encrypted_function_args"] = []any{}
		}
	}
	return o
}

func collaborationPlaintextArgs(ref *clienttools.Ref) bool {
	if ref == nil || ref.Namespace != "collaboration" {
		return false
	}
	switch ref.Name {
	case "spawn_agent", "send_message", "followup_task":
		return true
	}
	return false
}

func (b *builder) customInput(it *item) (string, bool) {
	if !it.inputRead {
		it.finalInput, it.inputWhole = clienttools.CustomInput(it.text.String())
		it.inputRead = true
	}
	return it.finalInput, it.inputWhole
}

func (b *builder) deliverable(it *item) bool {
	if it.kind != llm.ItemToolCall || it.ref == nil || it.ref.Kind != clienttools.KindCustom {
		return true
	}
	_, whole := b.customInput(it)
	return whole
}

func (b *builder) undelivered() *llm.Error {
	for _, it := range b.order {
		if it.kind != llm.ItemToolCall || it.done || it.ref == nil || it.ref.Kind != clienttools.KindCustom {
			continue
		}
		if !b.incomplete() {
			return clienttools.NotWholeError(it.ref.Name, b.usage)
		}
		b.lose(clienttools.OutputPath(it.out, ""), "a custom tool call whose arguments are not one whole input string")
	}
	return nil
}

func (b *builder) response(stream bool) obj {
	r := obj{"id": b.id, "object": "response", "created_at": b.created, "status": "completed", "background": false, "error": nil}
	for k, v := range echo(b.req) {
		r[k] = v
	}
	r["model"] = b.req.Model
	if !stream {
		r["incomplete_details"] = nil
	}
	if b.incomplete() {
		r["status"] = "incomplete"
		reason := "max_output_tokens"
		if b.finish.Reason == llm.FinishContentFilter {
			reason = "content_filter"
		}
		r["incomplete_details"] = obj{"reason": reason}
	}
	if b.finish != nil && b.finish.RawReason == "pause_turn" {
		r["end_turn"] = false
	}
	output := []any{}
	for _, it := range b.order {
		if it.done {
			output = append(output, b.doneItem(it, true))
		}
	}
	r["output"] = output
	if u := b.usage; u != nil && usageKnown(u) {
		v := func(p *int64) int64 {
			if p == nil {
				return 0
			}
			return *p
		}
		in, outTok := v(u.InputTokens), v(u.OutputTokens)
		inDetails := obj{"cached_tokens": v(u.CachedInputTokens)}
		if w := v(u.CacheWriteInputTokens); w > 0 {
			inDetails["cache_write_tokens"] = w
		}
		r["usage"] = obj{
			"input_tokens":          in,
			"input_tokens_details":  inDetails,
			"output_tokens":         outTok,
			"output_tokens_details": obj{"reasoning_tokens": v(u.ReasoningTokens)},
			"total_tokens":          in + outTok,
		}
		if b.upFormat != format && len(u.Raw) > 0 {
			for _, k := range rawjson.UsageLosses(u, b.upFormat) {
				b.lose("usage."+k, "usage field with no place in a Response")
			}
		}
	}
	return r
}

func usageKnown(u *llm.Usage) bool {
	return u.InputTokens != nil || u.OutputTokens != nil || u.CachedInputTokens != nil ||
		u.CacheWriteInputTokens != nil || u.ReasoningTokens != nil
}

func (b *builder) loseNative(raw json.RawMessage) {
	switch b.upFormat {
	case llm.FormatOpenAIChat:
		b.lose("choices", "reply data in "+b.upFormat+" with no place in a Response")
	case llm.FormatAnthropicMessages:
		if typ := rawjson.MessagesBlockType(raw); typ != "" {
			b.lose("content."+typ, "a Messages content block with no place in a Response")
		}
	}
}

func errorFields(e *llm.Error) obj {
	_, body := openaichat.ErrorResponse(e)
	var b struct {
		Error obj `json:"error"`
	}
	_ = jsonscan.Unmarshal(body, &b)
	return obj{"code": b.Error["code"], "message": b.Error["message"], "param": b.Error["param"], "error": b.Error}
}

type StreamWriter struct {
	w          io.Writer
	send       func(typ string, data []byte) error
	b          *builder
	native     bool
	ended      bool
	failed     bool
	held       streamerror.Held
	seq        int
	pending    []int
	done       map[int]json.RawMessage
	unindexed  []json.RawMessage
	KeepOutput bool
	// FailedEvents ends a failed stream with response.failed instead of error, which Codex ignores.
	FailedEvents bool
}

func NewStreamWriter(w io.Writer, req llm.Request) *StreamWriter {
	return &StreamWriter{w: w, b: newBuilder(req)}
}

func NewMessageWriter(send func(typ string, data []byte) error, req llm.Request) *StreamWriter {
	return &StreamWriter{send: send, b: newBuilder(req)}
}

func (s *StreamWriter) Losses() []llm.Loss { return s.b.losses }

func (s *StreamWriter) out(typ string, data []byte) error {
	if s.send != nil {
		var buf bytes.Buffer
		if err := json.Compact(&buf, data); err != nil {
			return err
		}
		return s.send(typ, buf.Bytes())
	}
	return sse.WriteJSON(s.w, typ, data)
}

func (s *StreamWriter) emit(typ string, fields obj) error {
	s.seq++
	fields["type"] = typ
	fields["sequence_number"] = s.seq
	data, err := jsonscan.Marshal(fields)
	if err != nil {
		return err
	}
	return s.out(typ, data)
}

func (s *StreamWriter) keepDone(raw json.RawMessage) *llm.Error {
	if s.KeepOutput {
		return nil
	}
	var ev struct {
		OutputIndex *int            `json:"output_index"`
		Item        json.RawMessage `json:"item"`
	}
	var item struct {
		Type string `json:"type"`
	}
	if jsonscan.Unmarshal(raw, &ev) != nil || jsonscan.Unmarshal(ev.Item, &item) != nil || item.Type == "" {
		return nil
	}
	if ev.OutputIndex != nil {
		s.held.Release(len(s.done[*ev.OutputIndex]))
	}
	if e := s.held.Keep(len(ev.Item)); e != nil {
		return e
	}
	if ev.OutputIndex == nil {
		s.unindexed = append(s.unindexed, ev.Item)
		return nil
	}
	if s.done == nil {
		s.done = map[int]json.RawMessage{}
	}
	s.done[*ev.OutputIndex] = ev.Item
	return nil
}

func (s *StreamWriter) repairOutput(typ string, raw json.RawMessage) json.RawMessage {
	switch typ {
	case "response.completed", "response.incomplete", "response.failed":
	default:
		return raw
	}
	if s.KeepOutput || len(s.done) == 0 && len(s.unindexed) == 0 {
		return raw
	}
	var ev map[string]json.RawMessage
	var resp map[string]json.RawMessage
	if jsonscan.Unmarshal(raw, &ev) != nil || jsonscan.Unmarshal(ev["response"], &resp) != nil || resp == nil {
		return raw
	}
	if out := bytes.TrimSpace(resp["output"]); len(out) > 0 && !bytes.Equal(out, []byte("null")) {
		var items []json.RawMessage
		if jsonscan.Unmarshal(out, &items) != nil || len(items) > 0 {
			return raw
		}
	}
	output := make([]json.RawMessage, 0, len(s.done)+len(s.unindexed))
	for _, i := range slices.Sorted(maps.Keys(s.done)) {
		output = append(output, s.done[i])
	}
	output = append(output, s.unindexed...)
	var err error
	if resp["output"], err = jsonscan.Marshal(output); err != nil {
		return raw
	}
	if ev["response"], err = jsonscan.Marshal(resp); err != nil {
		return raw
	}
	b, err := jsonscan.Marshal(ev)
	if err != nil {
		return raw
	}
	return b
}

func (s *StreamWriter) Errored() bool { return s.failed }

func (s *StreamWriter) Fail(id string, failure obj) error {
	if id == "" {
		id = s.b.id
	}
	if id == "" {
		id = randID("resp_")
	}
	s.b.id = id
	if s.b.created == 0 {
		s.b.created = time.Now().Unix()
	}
	r := s.b.response(true)
	r["status"] = "failed"
	r["error"] = failure
	return s.emit("response.failed", obj{"response": r})
}

func (s *StreamWriter) overflow(e *llm.Error) error {
	s.failed = true
	if err := s.emit("error", errorFields(e)); err != nil {
		return err
	}
	return e
}

func (s *StreamWriter) passthrough(typ string, raw json.RawMessage) error {
	var n struct {
		Seq *int `json:"sequence_number"`
	}
	if jsonscan.Unmarshal(raw, &n) == nil && n.Seq != nil {
		s.seq = *n.Seq
	}
	return s.out(typ, raw)
}

func (s *StreamWriter) Write(ev llm.Event) error {
	if s.failed {
		return nil
	}
	if ev.Type == llm.EventResponseStart {
		s.native = ev.Response.Format == format && upstreamEvent(ev.Raw) != ""
	}
	if s.FailedEvents && ev.Type == llm.EventError && !s.ended && upstreamEvent(ev.Error.Raw) != "response.failed" {
		s.failed = true
		e := errorFields(ev.Error)
		return s.Fail("", obj{"code": e["code"], "message": e["message"]})
	}
	if s.native {
		raw := ev.Raw
		if ev.Type == llm.EventError {
			raw = ev.Error.Raw
		}
		if typ := upstreamEvent(raw); typ != "" {
			if !sse.ValidName(typ) {
				s.b.lose("events", "an upstream event whose type is not an event name")
				return nil
			}
			if typ == "response.output_item.done" {
				if e := s.keepDone(raw); e != nil {
					return s.overflow(e)
				}
			}
			switch typ {
			case "response.completed", "response.incomplete", "response.failed", "error":
				s.ended = true
			}
			return s.passthrough(typ, s.repairOutput(typ, raw))
		}
		if ev.Type == llm.EventNative && s.send != nil && frameType(raw) == codexRateLimits {
			return s.send(codexRateLimits, raw)
		}
		if ev.Type == llm.EventError && !s.ended {
			return s.emit("error", errorFields(ev.Error))
		}
		return nil
	}
	if ev.Type != llm.EventItemEnd {
		if err := s.flushEnds(ev); err != nil {
			return err
		}
	}
	b := s.b
	switch ev.Type {
	case llm.EventResponseStart:
		b.start(ev.Response)
		if err := s.emit("response.created", obj{"response": obj{"id": b.id, "object": "response", "created_at": b.created,
			"status": "in_progress", "background": false, "error": nil, "model": b.req.Model, "output": []any{}}}); err != nil {
			return err
		}
		return s.emit("response.in_progress", obj{"response": obj{"id": b.id, "object": "response", "created_at": b.created,
			"status": "in_progress", "model": b.req.Model, "output": []any{}}})
	case llm.EventItemStart:
		if err := s.searchesDone(b.readySearches()); err != nil {
			return err
		}
		it := b.open(ev.Index, ev.Item)
		switch it.kind {
		case llm.ItemMessage:
			if err := s.emit("response.output_item.added", obj{"output_index": it.out,
				"item": obj{"id": it.id, "type": "message", "status": "in_progress", "role": "assistant", "content": []any{}}}); err != nil {
				return err
			}
			return s.emit("response.content_part.added", obj{"output_index": it.out, "item_id": it.id, "content_index": 0, "part": textPart("", nil)})
		case llm.ItemReasoning:
			if err := s.emit("response.output_item.added", obj{"output_index": it.out,
				"item": obj{"id": it.id, "type": "reasoning", "status": "in_progress", "summary": []any{}}}); err != nil {
				return err
			}
			return s.emit("response.reasoning_summary_part.added", obj{"output_index": it.out, "item_id": it.id, "summary_index": 0,
				"part": obj{"type": "summary_text", "text": ""}})
		}
		return s.emit("response.output_item.added", obj{"output_index": it.out, "item": b.callItem(it, "in_progress", false)})
	case llm.EventTextDelta, llm.EventReasoningDelta, llm.EventToolInputDelta:
		it := b.items[ev.Index]
		if it == nil {
			b.loseUnstarted(ev)
			return nil
		}
		if e := s.held.Keep(len(ev.Delta)); e != nil {
			return s.overflow(e)
		}
		it.text.WriteString(ev.Delta)
		switch it.kind {
		case llm.ItemMessage:
			return s.emit("response.output_text.delta", obj{"output_index": it.out, "item_id": it.id, "content_index": 0, "delta": ev.Delta, "logprobs": []any{}})
		case llm.ItemReasoning:
			return s.emit("response.reasoning_summary_text.delta", obj{"output_index": it.out, "item_id": it.id, "summary_index": 0, "delta": ev.Delta})
		}
		if it.ref != nil {
			switch it.ref.Kind {
			case clienttools.KindCustom:
				text := it.decoder.Push(ev.Delta)
				if text == "" {
					return nil
				}
				return s.emit("response.custom_tool_call_input.delta", obj{"output_index": it.out, "item_id": it.id, "call_id": it.callID, "delta": text})
			case clienttools.KindSearch:
				return nil
			}
		}
		return s.emit("response.function_call_arguments.delta", obj{"output_index": it.out, "item_id": it.id, "delta": ev.Delta})
	case llm.EventItemEnd:
		it := b.items[ev.Index]
		if it == nil {
			b.loseUnstarted(ev)
			return nil
		}
		if ev.Opaque != nil && ev.Opaque.Format != llm.FormatOpenAIChat {
			opaque := untagged(ev.Opaque.Data)
			if e := s.held.Keep(len(opaque) - len(it.opaque)); e != nil {
				return s.overflow(e)
			}
			it.opaque = opaque
		}
		if len(ev.Citations) > 0 {
			it.citations = ev.Citations
		}
		s.pending = append(s.pending, ev.Index)
		return nil
	case llm.EventMedia:
		if err := s.searchesDone(b.readySearches()); err != nil {
			return err
		}
		it := b.addImage(ev.Media)
		if it == nil {
			return nil
		}
		return s.wholeItem(it, "response.image_generation_call.completed", imageItem)
	case llm.EventCandidate:
		b.lose("candidates", "Responses has no place for candidates after the first")
		return nil
	case llm.EventNative:
		if b.upFormat == llm.FormatAnthropicMessages && isBlockStart(ev.Raw) {
			if err := s.searchesDone(b.readySearches()); err != nil {
				return err
			}
		}
		if it, added, consumed := b.searchEvent(ev.Raw); consumed {
			if added {
				return s.emit("response.output_item.added", obj{"output_index": it.out, "item": searchItem(it, true)})
			}
			return nil
		}
		b.loseNative(ev.Raw)
		return nil
	case llm.EventFinish:
		b.finish, b.usage = ev.Finish, ev.Usage
		if b.upFormat != format && len(ev.CodeExecutions) > 0 {
			b.lose("code_execution", "code execution results have no safe representation in a Response without an OpenAI container_id")
			for _, ce := range ev.CodeExecutions {
				if ce.FilesOmitted {
					b.lose("code_execution.files", "files, images, and runs left out (past the size limit or with no result to read) have no place in a Response")
					break
				}
			}
		}
		if err := s.searchesDone(b.endSearches()); err != nil {
			return err
		}
		if e := b.undelivered(); e != nil {
			return s.emit("error", errorFields(e))
		}
		if it := b.addSourceSearch(ev.Sources, ev.SearchQueries, false); it != nil {
			if err := s.wholeItem(it, "response.web_search_call.completed", searchItem); err != nil {
				return err
			}
		}
		typ := "response.completed"
		if b.incomplete() {
			typ = "response.incomplete"
		}
		return s.emit(typ, obj{"response": b.response(true)})
	case llm.EventError:
		return s.emit("error", errorFields(ev.Error))
	}
	return nil
}

func (s *StreamWriter) flushEnds(ev llm.Event) error {
	if len(s.pending) == 0 {
		return nil
	}
	if ev.Type == llm.EventFinish {
		s.b.finish, s.b.usage = ev.Finish, ev.Usage
	}
	ends := s.pending
	s.pending = nil
	for _, idx := range ends {
		it := s.b.items[idx]
		if !s.b.deliverable(it) {
			continue
		}
		it.done = true
		text := it.text.String()
		switch it.kind {
		case llm.ItemMessage:
			anns := urlAnnotations(it.citations, text)
			for i, ann := range anns {
				if err := s.emit("response.output_text.annotation.added", obj{
					"output_index":     it.out,
					"item_id":          it.id,
					"content_index":    0,
					"annotation_index": i,
					"annotation":       ann,
				}); err != nil {
					return err
				}
			}
			if err := s.emit("response.output_text.done", obj{"output_index": it.out, "item_id": it.id, "content_index": 0, "text": text, "logprobs": []any{}}); err != nil {
				return err
			}
			if err := s.emit("response.content_part.done", obj{"output_index": it.out, "item_id": it.id, "content_index": 0, "part": textPart(text, anns)}); err != nil {
				return err
			}
		case llm.ItemReasoning:
			if err := s.emit("response.reasoning_summary_text.done", obj{"output_index": it.out, "item_id": it.id, "summary_index": 0, "text": text}); err != nil {
				return err
			}
			if err := s.emit("response.reasoning_summary_part.done", obj{"output_index": it.out, "item_id": it.id, "summary_index": 0,
				"part": obj{"type": "summary_text", "text": text}}); err != nil {
				return err
			}
		case llm.ItemToolCall:
			if err := s.callInputDone(it, text); err != nil {
				return err
			}
		}
		if err := s.emit("response.output_item.done", obj{"output_index": it.out, "item": s.b.doneItem(it, false)}); err != nil {
			return err
		}
	}
	return nil
}

func (s *StreamWriter) callInputDone(it *item, text string) error {
	if it.ref != nil {
		switch it.ref.Kind {
		case clienttools.KindCustom:
			input, _ := s.b.customInput(it)
			return s.emit("response.custom_tool_call_input.done", obj{"output_index": it.out, "item_id": it.id, "call_id": it.callID, "input": input})
		case clienttools.KindSearch:
			return nil
		}
	}
	return s.emit("response.function_call_arguments.done", obj{"output_index": it.out, "item_id": it.id, "arguments": text})
}

func (s *StreamWriter) wholeItem(it *item, completed string, render func(*item, bool) obj) error {
	if err := s.emit("response.output_item.added", obj{"output_index": it.out, "item": render(it, true)}); err != nil {
		return err
	}
	if err := s.emit(completed, obj{"output_index": it.out, "item_id": it.id}); err != nil {
		return err
	}
	return s.emit("response.output_item.done", obj{"output_index": it.out, "item": render(it, false)})
}

func (s *StreamWriter) searchesDone(ended []*item) error {
	for _, it := range ended {
		if err := s.emit("response.output_item.done", obj{"output_index": it.out, "item": searchItem(it, false)}); err != nil {
			return err
		}
	}
	return nil
}

type CustomCallCheck struct {
	refs map[string]clienttools.Ref
	open map[int]*customCall
	list []*customCall
}

type customCall struct {
	name    string
	decoder clienttools.InputDecoder
}

func NewCustomCallCheck(req llm.Request, tr *llm.Translation) *CustomCallCheck {
	if tr == nil || tr.Passthrough || tr.To == format {
		return nil
	}
	refs := map[string]clienttools.Ref{}
	for sent, ref := range clienttools.Refs(req) {
		if ref.Kind == clienttools.KindCustom {
			refs[sent] = ref
		}
	}
	if len(refs) == 0 {
		return nil
	}
	return &CustomCallCheck{refs: refs, open: map[int]*customCall{}}
}

func (c *CustomCallCheck) Check(ev llm.Event) error {
	if c == nil {
		return nil
	}
	switch ev.Type {
	case llm.EventItemStart:
		if ev.Item == nil || ev.Item.Kind != llm.ItemToolCall {
			delete(c.open, ev.Index)
			return nil
		}
		ref, ok := c.refs[ev.Item.Name]
		if !ok {
			delete(c.open, ev.Index)
			return nil
		}
		call := &customCall{name: ref.Name}
		c.open[ev.Index] = call
		c.list = append(c.list, call)
	case llm.EventToolInputDelta:
		if call := c.open[ev.Index]; call != nil {
			call.decoder.Check(ev.Delta)
		}
	case llm.EventFinish:
		if ev.Finish != nil && (ev.Finish.Reason == llm.FinishLength || ev.Finish.Reason == llm.FinishContentFilter) {
			return nil
		}
		for _, call := range c.list {
			if !call.decoder.Whole() {
				return clienttools.NotWholeError(call.name, ev.Usage)
			}
		}
	}
	return nil
}

type Aggregator struct {
	b          *builder
	final      json.RawMessage
	meter      replysize.Meter
	media      []*item
	slack      int
	slackReady bool
}

func NewAggregator(req llm.Request) *Aggregator {
	return &Aggregator{b: newBuilder(req)}
}

func (a *Aggregator) Losses() []llm.Loss { return a.b.losses }

func (a *Aggregator) Add(ev llm.Event) {
	a.add(ev)
	a.trimMedia()
}

func (a *Aggregator) envelopeSlack() int {
	if !a.slackReady {
		n := 1 << 10
		for k, v := range echo(a.b.req) {
			n += len(k) + len(v) + 4
		}
		a.slack, a.slackReady = n, true
	}
	return a.slack
}

func (a *Aggregator) trimMedia() {
	if len(a.final) > 0 || len(a.media) == 0 {
		return
	}
	slack := a.envelopeSlack()
	for a.Size()+slack > llm.MaxNonStreamedReplyBytes && len(a.media) > 0 {
		it := a.media[len(a.media)-1]
		a.media = a.media[:len(a.media)-1]
		a.meter.Built(-imageItemSize(it))
		a.b.mediaBytes -= len(it.media.Data)
		it.done, it.media = false, nil
		a.b.lose("media.image", fmt.Sprintf("left out: the reply would pass %d MiB, the limit for a non-streamed reply", llm.MaxNonStreamedReplyBytes>>20))
	}
}

func (a *Aggregator) add(ev llm.Event) {
	b := a.b
	a.meter.Built(replysize.Text(ev.Delta))
	switch ev.Type {
	case llm.EventResponseStart:
		b.start(ev.Response)
		a.meter.Built(replysize.Text(b.id))
		if b.upFormat == format {
			a.setFinal(finalResponse(ev.Raw))
		}
	case llm.EventItemStart:
		it := b.open(ev.Index, ev.Item)
		a.meter.Built(replysize.Text(it.id) + replysize.Text(ev.Item.CallID) + replysize.Text(ev.Item.Name) + itemOverhead)
	case llm.EventTextDelta, llm.EventReasoningDelta, llm.EventToolInputDelta:
		if it := b.items[ev.Index]; it != nil {
			it.text.WriteString(ev.Delta)
		} else {
			b.loseUnstarted(ev)
		}
	case llm.EventItemEnd:
		it := b.items[ev.Index]
		if it == nil {
			b.loseUnstarted(ev)
			return
		}
		it.done = b.deliverable(it)
		if ev.Opaque != nil && ev.Opaque.Format != llm.FormatOpenAIChat {
			it.opaque = untagged(ev.Opaque.Data)
			a.meter.Built(replysize.Text(ev.Opaque.Data))
		}
		if len(ev.Citations) > 0 {
			it.citations = ev.Citations
			for _, c := range ev.Citations {
				a.meter.Built(replysize.Text(c.URL) + replysize.Text(c.Title) + 48)
			}
		}
	case llm.EventMedia:
		if b.upFormat == format {
			return
		}
		if it := b.addImage(ev.Media); it != nil {
			a.meter.Built(imageItemSize(it))
			a.media = append(a.media, it)
		}
	case llm.EventCandidate:
		if b.upFormat != format {
			b.lose("candidates", "Responses has no place for candidates after the first")
		}
	case llm.EventNative:
		if it, added, consumed := b.searchEvent(ev.Raw); consumed {
			if added {
				a.meter.Built(replysize.Text(it.id) + itemOverhead)
			}
			a.meter.Built(replysize.JSON(ev.Raw))
		} else if b.upFormat != format {
			b.loseNative(ev.Raw)
		}
	case llm.EventFinish:
		b.finish, b.usage = ev.Finish, ev.Usage
		if b.upFormat != format && len(ev.CodeExecutions) > 0 {
			b.lose("code_execution", "code execution results have no safe representation in a Response without an OpenAI container_id")
			for _, ce := range ev.CodeExecutions {
				if ce.FilesOmitted {
					b.lose("code_execution.files", "files, images, and runs left out (past the size limit or with no result to read) have no place in a Response")
					break
				}
			}
		}
		b.endSearches()
		if it := b.addSourceSearch(ev.Sources, ev.SearchQueries, true); it != nil {
			a.meter.Built(sourceSearchSize(it))
		}
		if b.upFormat == format {
			a.setFinal(finalResponse(ev.Raw))
		}
		if ev.Finish != nil {
			a.meter.Built(replysize.Text(ev.Finish.RawReason))
		}
		if ev.Usage != nil {
			a.meter.Built(replysize.JSON(ev.Usage.Raw))
		}
	}
}

func (a *Aggregator) setFinal(f json.RawMessage) {
	if f != nil {
		a.final = f
		a.meter.Verbatim(len(f))
	}
}

const itemOverhead = len(`{"id":"","type":"function_call","status":"completed","call_id":"","name":"","arguments":""},`)

func (a *Aggregator) Size() int { return a.meter.Size() + a.b.lossSize }

func finalResponse(raw json.RawMessage) json.RawMessage {
	m := rawjson.Object(raw)
	if m == nil {
		return nil
	}
	var typ, object string
	_ = jsonscan.Unmarshal(m["type"], &typ)
	_ = jsonscan.Unmarshal(m["object"], &object)
	switch {
	case typ == "response.completed" || typ == "response.incomplete":
		return m["response"]
	case object == "response":
		return raw
	}
	return nil
}

func (a *Aggregator) Response() ([]byte, error) {
	if len(a.final) > 0 {
		return a.final, nil
	}
	if e := a.b.undelivered(); e != nil {
		return nil, e
	}
	return jsonscan.Marshal(a.b.response(false))
}
