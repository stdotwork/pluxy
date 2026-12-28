package anthropicmessages

import (
	"bytes"
	"cmp"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/stdotwork/pluxy/internal/jsonscan"
	"github.com/stdotwork/pluxy/sdk/format/internal/errstatus"
	"github.com/stdotwork/pluxy/sdk/format/internal/rawjson"
	"github.com/stdotwork/pluxy/sdk/format/internal/replysize"
	"github.com/stdotwork/pluxy/sdk/format/internal/streamerror"
	"github.com/stdotwork/pluxy/sdk/format/internal/textjoin"
	"github.com/stdotwork/pluxy/sdk/format/openairesponses"
	"github.com/stdotwork/pluxy/sdk/format/sse"
	"github.com/stdotwork/pluxy/sdk/llm"
)

type obj = map[string]any

func rawType(raw json.RawMessage) string {
	raw = bytes.TrimLeft(raw, " \t\r\n")
	if len(raw) == 0 || raw[0] != '{' {
		return ""
	}
	if t, ok := scanType(raw); ok {
		return t
	}
	var e struct {
		Type string `json:"type"`
	}
	if json.Unmarshal(raw, &e) != nil {
		return ""
	}
	return e.Type
}

func scanType(raw []byte) (string, bool) {
	var space [8]jsonscan.Member
	members, ok := jsonscan.AppendObject(space[:0], raw)
	if !ok {
		return "", false
	}
	var typ string
	found := false
	for _, m := range members {
		if string(m.Key) == `"type"` {
			if found || !jsonscan.IsString(m.Value) {
				return "", false
			}
			t, ok := jsonscan.Unquote(m.Value)
			if !ok {
				return "", false
			}
			typ, found = t, true
			continue
		}
		for _, c := range m.Key {
			if c >= 0x80 || c == '\\' {
				return "", false
			}
		}
		if bytes.EqualFold(m.Key, []byte(`"type"`)) {
			return "", false
		}
	}
	return typ, true
}

func upstreamEvent(raw json.RawMessage) string {
	if t := rawType(raw); t != "message" {
		return t
	}
	return ""
}

func stopReason(f *llm.Finish, upFormat string, hasToolCalls bool) string {
	if f == nil {
		return "end_turn"
	}
	if upFormat == format && f.RawReason != "" {
		return f.RawReason
	}
	switch f.Reason {
	case llm.FinishLength:
		return "max_tokens"
	case llm.FinishToolCalls:
		return "tool_use"
	case llm.FinishContentFilter:
		return "refusal"
	case llm.FinishStop:
		if hasToolCalls {
			return "tool_use"
		}
	}
	return "end_turn"
}

func encodeUsage(u *llm.Usage) obj {
	v := func(p *int64) int64 {
		if p == nil {
			return 0
		}
		return *p
	}
	out := obj{"input_tokens": int64(0), "output_tokens": int64(0)}
	if u == nil {
		return out
	}
	cached, written := v(u.CachedInputTokens), v(u.CacheWriteInputTokens)
	out["input_tokens"] = max(0, v(u.InputTokens)-cached-written)
	out["output_tokens"] = v(u.OutputTokens)
	if cached > 0 {
		out["cache_read_input_tokens"] = cached
	}
	if written > 0 {
		out["cache_creation_input_tokens"] = written
	}
	if r := u.ReasoningTokens; r != nil && *r >= 0 {
		out["output_tokens_details"] = obj{"thinking_tokens": min(*r, v(u.OutputTokens))}
	}
	return out
}

type builder struct {
	id       string
	model    string
	upFormat string
	tools    bool
	finish   *llm.Finish
	usage    *llm.Usage
	losses   []llm.Loss
	cites    llm.CiteBudget
	carried  map[string]bool
	lost     map[string]bool
	lossSize int
}

func (b *builder) lose(path, detail string) {
	if b.lost[path] || len(b.losses) > llm.MaxLosses {
		return
	}
	if b.lost == nil {
		b.lost = map[string]bool{}
	}
	b.lost[path] = true
	b.lossSize += len(path) + len(detail)
	b.losses = llm.AddLoss(b.losses, llm.Loss{Kind: llm.LossDropped, Path: path, Detail: detail})
}

func (b *builder) start(r *llm.ResponseInfo) {
	b.id, b.model, b.upFormat = r.ID, r.Model, r.Format
	if b.id == "" {
		var x [12]byte
		_, _ = rand.Read(x[:])
		b.id = "msg_" + hex.EncodeToString(x[:])
	}
	if m := rawjson.Object(r.Raw); len(m) > 0 && r.Format != format {
		keys := make([]string, 0, len(m))
		for k := range m {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		for _, k := range keys {
			b.lose("response."+k, "reply field with no place in a Message")
		}
	}
}

func (b *builder) upstreamData(ev llm.Event) string {
	sig := signature(ev)
	if sig != "" {
		if b.carried == nil {
			b.carried = map[string]bool{}
		}
		b.carried[sig] = true
		if _, blob, ok := openairesponses.TaggedReasoning(sig); ok {
			b.carried[blob] = true
		}
	}
	if b.upFormat != llm.FormatOpenAIResponses || len(ev.Raw) == 0 {
		return sig
	}
	sigs := openairesponses.ReasoningSignatures(ev.Raw)
	for _, p := range openairesponses.OpaqueOutputExceptCitations(ev.Raw) {
		if s, ok := sigs[p]; ok && b.carried[s] {
			continue
		}
		b.lose(p, "reply data with no place in a Message")
	}
	return sig
}

func signature(ev llm.Event) string {
	o := ev.Opaque
	if ev.Type != llm.EventItemEnd || o == nil {
		return ""
	}
	switch {
	case o.Format == llm.FormatOpenAIResponses && openairesponses.IsCarriedReasoning(o.Data):
		return o.Data
	case o.Format == llm.FormatOpenAIChat:
		if _, _, tagged := openairesponses.TaggedReasoning(o.Data); tagged {
			return o.Data
		}
	case o.Format == llm.FormatGeminiGenerate && o.Data != "":
		return o.Data
	case o.Format == llm.OpaqueDevin && o.Data != "":
		return o.Data
	}
	return ""
}

func (b *builder) native(ev llm.Event) {
	if b.upFormat == llm.FormatOpenAIChat {
		b.lose("choices", "reply data in "+b.upFormat+" with no place in a Message")
	}
	if b.upFormat != llm.FormatOpenAIResponses {
		return
	}
	type kind struct {
		Type string `json:"type"`
	}
	var frame struct {
		Type         string `json:"type"`
		OutputIndex  *int   `json:"output_index"`
		ContentIndex *int   `json:"content_index"`
		Item         kind   `json:"item"`
		Part         kind   `json:"part"`
	}
	_ = json.Unmarshal(ev.Raw, &frame)
	switch frame.Type {
	case "response.created", "response.in_progress", "response.queued", "response.metadata", "codex.rate_limits",
		"response.output_text.done", "response.refusal.done", "response.output_text.annotation.added",
		"response.reasoning_summary_part.added", "response.reasoning_summary_part.done",
		"response.reasoning_text.done", "response.reasoning_summary_text.done", "response.function_call_arguments.done",
		"response.web_search_call.in_progress", "response.web_search_call.searching", "response.web_search_call.completed",
		"web_search_call", "code_interpreter_call":
		return
	case "response.content_part.added", "response.content_part.done":
		if frame.Part.Type == "output_text" || frame.Part.Type == "refusal" {
			return
		}
	case "response.output_item.added", "response.output_item.done":
		if frame.Type == "response.output_item.done" {
			b.upstreamData(ev)
		}
		switch frame.Item.Type {
		case "message", "reasoning", "function_call", "web_search_call", "image_generation_call", "code_interpreter_call":
			return
		}
	}
	path := "output"
	if frame.OutputIndex != nil {
		path = fmt.Sprintf("output[%d]", *frame.OutputIndex)
		if frame.ContentIndex != nil {
			path += fmt.Sprintf(".content[%d]", *frame.ContentIndex)
		}
	}
	b.lose(path, "reply data in "+b.upFormat+" with no place in a Message")
}

func (b *builder) finished(ev llm.Event) {
	b.finish, b.usage = ev.Finish, ev.Usage
	if b.upFormat != format {
		for _, k := range rawjson.UsageLosses(ev.Usage, b.upFormat) {
			b.lose("usage."+k, "usage field with no place in a Message")
		}
	}
}

func (b *builder) stopReason() string { return stopReason(b.finish, b.upFormat, b.tools) }

func (b *builder) toolInput(args string, path string) json.RawMessage {
	var m map[string]json.RawMessage
	if json.Unmarshal([]byte(args), &m) != nil || m == nil {
		if strings.TrimSpace(args) != "" {
			b.lose(path, "tool arguments that are not a JSON object, sent as {}")
		}
		return json.RawMessage("{}")
	}
	return json.RawMessage(args)
}

func newServerToolID() string {
	var x [12]byte
	_, _ = rand.Read(x[:])
	return serverToolIDPrefix + hex.EncodeToString(x[:])
}

func (b *builder) filterSources(sources []llm.Source) []llm.Source {
	if len(sources) == 0 {
		return nil
	}
	var out []llm.Source
	seen := map[string]bool{}
	for _, src := range sources {
		if !llm.ValidCitationURL(src.URL) {
			b.lose("sources", "web search source URL is not a web URL")
			continue
		}
		if seen[src.URL] {
			continue
		}
		if src.Title == "" {
			src.Title = src.URL
		}
		if !b.cites.AddSource(src) {
			break
		}
		seen[src.URL] = true
		out = append(out, src)
	}
	return out
}

func (b *builder) filterCitations(citations []llm.Citation) []llm.Citation {
	if len(citations) == 0 {
		return nil
	}
	var out []llm.Citation
	for _, c := range citations {
		if !llm.ValidCitationURL(c.URL) {
			b.lose("content.citations", "citation URL is not a web URL")
			continue
		}
		if !b.cites.AddCitation(c) {
			break
		}
		out = append(out, c)
	}
	return out
}

func (b *builder) searchQuery(queries []string) string {
	if len(queries) == 0 {
		return ""
	}
	if len(queries) > 1 {
		b.lose("search_queries", "a Messages search block holds one query; the rest are left out")
	}
	if !b.cites.AddQuery(queries[0]) {
		return ""
	}
	return queries[0]
}

func webSearchBlocks(sources []llm.Source, query string) (obj, obj) {
	id := newServerToolID()
	results := make([]any, 0, len(sources))
	for _, src := range sources {
		results = append(results, obj{
			"type":     "web_search_result",
			"url":      src.URL,
			"title":    src.Title,
			"page_age": nil,
		})
	}
	input := obj{}
	if query != "" {
		input["query"] = query
	}
	call := obj{"type": "server_tool_use", "id": id, "name": "web_search", "input": input}
	res := obj{"type": "web_search_tool_result", "tool_use_id": id, "content": results}
	return call, res
}

func runeByteOffsets(s string) []int {
	offs := make([]int, 0, utf8.RuneCountInString(s)+1)
	for i := range s {
		offs = append(offs, i)
	}
	return append(offs, len(s))
}

func citationRange(c llm.Citation, runeLen int) (int, int, bool) {
	if c.StartIndex == nil || c.EndIndex == nil {
		return 0, 0, false
	}
	s, e := *c.StartIndex, *c.EndIndex
	if s < 0 || e <= s || e > runeLen {
		return 0, 0, false
	}
	return s, e, true
}

const maxCitedTextRunes = 150

func citedText(text string, offs []int, c llm.Citation) string {
	s, e, ok := citationRange(c, len(offs)-1)
	if !ok {
		s, e = 0, len(offs)-1
	}
	return text[offs[s]:offs[min(e, s+maxCitedTextRunes)]]
}

func citationObj(c llm.Citation, citedText string) obj {
	return obj{
		"type":       "web_search_result_location",
		"url":        c.URL,
		"title":      c.Title,
		"cited_text": citedText,
	}
}

func streamCitations(text string, runesNotKept int, citations []llm.Citation) (out []obj, leftOut bool) {
	if len(citations) == 0 {
		return nil, false
	}
	offs := runeByteOffsets(text)
	kept := len(offs) - 1
	out = make([]obj, 0, len(citations))
	for _, c := range citations {
		s, e, ok := citationRange(c, kept+runesNotKept)
		if !ok {
			s, e = 0, kept
		}
		if ok && s >= kept {
			leftOut = true
			continue
		}
		out = append(out, citationObj(c, text[offs[s]:offs[min(e, kept, s+maxCitedTextRunes)]]))
	}
	return out, leftOut
}

func splitCitedText(text string, citations []llm.Citation) []obj {
	if len(citations) == 0 {
		return []obj{{"type": "text", "text": text}}
	}
	offs := runeByteOffsets(text)
	runeLen := len(offs) - 1
	type rangedCite struct {
		start, end int
		cite       obj
	}
	var ranged []rangedCite
	var unranged []any
	for _, c := range citations {
		if s, e, ok := citationRange(c, runeLen); ok {
			ranged = append(ranged, rangedCite{start: s, end: e, cite: citationObj(c, citedText(text, offs, c))})
		} else {
			unranged = append(unranged, citationObj(c, citedText(text, offs, c)))
		}
	}
	if len(ranged) == 0 {
		return []obj{{"type": "text", "text": text, "citations": unranged}}
	}
	slices.SortStableFunc(ranged, func(a, b rangedCite) int {
		return cmp.Compare(a.start, b.start)
	})
	type span struct {
		start, end int
		cites      []any
	}
	var spans []span
	for _, rc := range ranged {
		if len(spans) > 0 && rc.start < spans[len(spans)-1].end {
			last := &spans[len(spans)-1]
			if rc.end > last.end {
				last.end = rc.end
			}
			last.cites = append(last.cites, rc.cite)
			continue
		}
		spans = append(spans, span{start: rc.start, end: rc.end, cites: []any{rc.cite}})
	}
	var blocks []obj
	pos := 0
	for _, sp := range spans {
		if sp.start > pos {
			blocks = append(blocks, obj{"type": "text", "text": text[offs[pos]:offs[sp.start]]})
		}
		blocks = append(blocks, obj{"type": "text", "text": text[offs[sp.start]:offs[sp.end]], "citations": sp.cites})
		pos = sp.end
	}
	if pos < runeLen {
		blocks = append(blocks, obj{"type": "text", "text": text[offs[pos]:offs[runeLen]]})
	}
	if len(unranged) > 0 {
		last := blocks[len(blocks)-1]
		cites, _ := last["citations"].([]any)
		last["citations"] = append(cites, unranged...)
	}
	return blocks
}

func contentBlockStart(kind, callID, name string) obj {
	switch kind {
	case llm.ItemMessage:
		return obj{"type": "text", "text": ""}
	case llm.ItemReasoning:
		return obj{"type": "thinking", "thinking": ""}
	}
	return obj{"type": "tool_use", "id": callID, "name": name, "input": obj{}}
}

func blockDelta(kind, delta string) obj {
	switch kind {
	case llm.ItemMessage:
		return obj{"type": "text_delta", "text": delta}
	case llm.ItemReasoning:
		return obj{"type": "thinking_delta", "thinking": delta}
	}
	return obj{"type": "input_json_delta", "partial_json": delta}
}

type streamBlock struct {
	kind, callID, name string
	upstream, index    int
	held               strings.Builder
	text               strings.Builder
	runesNotKept       int
	signature          string
	citations          []obj
	ended              bool
}

func (blk *streamBlock) heldBytes() int { return blk.held.Len() + blk.heldSignature() }

func (blk *streamBlock) heldSignature() int {
	if blk.ended {
		return len(blk.signature)
	}
	return 0
}

func (blk *streamBlock) keepText(delta string) {
	room := llm.MaxCitationBytes - blk.text.Len()
	if blk.runesNotKept == 0 && len(delta) <= room {
		blk.text.WriteString(delta)
		return
	}
	n := 0
	if blk.runesNotKept == 0 {
		n = room
		for n > 0 && !utf8.RuneStart(delta[n]) {
			n--
		}
		blk.text.WriteString(delta[:n])
	}
	blk.runesNotKept += utf8.RuneCountInString(delta[n:])
}

type StreamWriter struct {
	w      io.Writer
	b      builder
	native bool
	ended  bool
	failed bool

	blocks map[int]*streamBlock
	held   streamerror.Held
	active *streamBlock
	queue  []*streamBlock
	next   int
	edits  json.RawMessage
}

func NewStreamWriter(w io.Writer) *StreamWriter {
	return &StreamWriter{w: w, blocks: map[int]*streamBlock{}}
}

func addContextManagement(raw, edits json.RawMessage) json.RawMessage {
	if len(edits) == 0 || len(raw) == 0 {
		return raw
	}
	m := rawjson.Object(raw)
	if m == nil || len(m["context_management"]) > 0 {
		return raw
	}
	m["context_management"] = append(json.RawMessage(nil), edits...)
	b, err := json.Marshal(m)
	if err != nil {
		return raw
	}
	return b
}

func (s *StreamWriter) Losses() []llm.Loss { return s.b.cites.WithLoss(s.b.losses) }

func (s *StreamWriter) emit(typ string, fields obj) error {
	fields["type"] = typ
	data, err := json.Marshal(fields)
	if err != nil {
		return err
	}
	return sse.WriteJSON(s.w, typ, data)
}

func (s *StreamWriter) overflow(e *llm.Error) error {
	s.failed = true
	if err := s.emit("error", errorFields(e)); err != nil {
		return err
	}
	return e
}

func (s *StreamWriter) open(blk *streamBlock) (bool, error) {
	s.held.Release(blk.heldBytes())
	blk.index = s.next
	s.next++
	if err := s.emit("content_block_start", obj{"index": blk.index, "content_block": contentBlockStart(blk.kind, blk.callID, blk.name)}); err != nil {
		return false, err
	}
	if blk.held.Len() > 0 {
		if err := s.emit("content_block_delta", obj{"index": blk.index, "delta": blockDelta(blk.kind, blk.held.String())}); err != nil {
			return false, err
		}
		blk.held.Reset()
	}
	if blk.ended {
		s.forget(blk)
		return false, s.stop(blk)
	}
	s.active = blk
	return true, nil
}

func (s *StreamWriter) forget(blk *streamBlock) {
	if s.blocks[blk.upstream] == blk {
		delete(s.blocks, blk.upstream)
	}
}

func (s *StreamWriter) stopActive() error {
	blk := s.active
	s.forget(blk)
	s.active = nil
	if err := s.stop(blk); err != nil {
		return err
	}
	return s.drain()
}

func (s *StreamWriter) stop(blk *streamBlock) error {
	if blk.signature != "" && blk.kind == llm.ItemReasoning {
		if err := s.emit("content_block_delta", obj{"index": blk.index, "delta": obj{"type": "signature_delta", "signature": blk.signature}}); err != nil {
			return err
		}
	}
	for _, c := range blk.citations {
		if err := s.emit("content_block_delta", obj{"index": blk.index, "delta": obj{"type": "citations_delta", "citation": c}}); err != nil {
			return err
		}
	}
	return s.emit("content_block_stop", obj{"index": blk.index})
}

func (s *StreamWriter) drain() error {
	for len(s.queue) > 0 {
		blk := s.queue[0]
		s.queue = s.queue[1:]
		open, err := s.open(blk)
		if err != nil || open {
			return err
		}
	}
	return nil
}

func (s *StreamWriter) Write(ev llm.Event) error {
	if s.failed {
		return nil
	}
	if ev.Type == llm.EventResponseStart && ev.Response != nil {
		s.edits = ev.Response.ContextEdits
		s.native = ev.Response.Format == format && upstreamEvent(ev.Raw) != ""
	}
	if s.native {
		raw := ev.Raw
		if ev.Type == llm.EventError {
			raw = ev.Error.Raw
		}
		if typ := upstreamEvent(raw); typ != "" {
			if typ == "message_delta" {
				raw = addContextManagement(raw, s.edits)
			}
			if !sse.ValidName(typ) {
				s.b.lose("events", "an upstream event whose type is not an event name")
				return nil
			}
			if typ == "message_stop" || typ == "error" {
				s.ended = true
			}
			return sse.WriteJSON(s.w, typ, raw)
		}
		switch {
		case ev.Type == llm.EventError && !s.ended:
			s.ended = true
			return s.emit("error", errorFields(ev.Error))
		case ev.Type == llm.EventFinish && !s.ended:
			s.ended = true
			return s.emit("message_stop", obj{})
		}
		return nil
	}
	b := &s.b
	switch ev.Type {
	case llm.EventResponseStart:
		b.start(ev.Response)
		b.upstreamData(ev)
		return s.emit("message_start", obj{"message": obj{"id": b.id, "type": "message", "role": "assistant", "model": b.model,
			"content": []any{}, "stop_reason": nil, "stop_sequence": nil, "usage": obj{"input_tokens": 0, "output_tokens": 0}}})
	case llm.EventItemStart:
		if old := s.blocks[ev.Index]; old == s.active && old != nil {
			if err := s.stopActive(); err != nil {
				return err
			}
		} else if old != nil {
			old.ended = true
			delete(s.blocks, ev.Index)
		}
		blk := &streamBlock{upstream: ev.Index, kind: ev.Item.Kind, callID: ev.Item.CallID, name: ev.Item.Name}
		s.blocks[ev.Index] = blk
		if ev.Item.Kind == llm.ItemToolCall {
			b.tools = true
		}
		if s.active != nil {
			s.queue = append(s.queue, blk)
			return nil
		}
		_, err := s.open(blk)
		return err
	case llm.EventTextDelta, llm.EventReasoningDelta, llm.EventToolInputDelta:
		blk := s.blocks[ev.Index]
		if blk == nil {
			b.loseUnstarted(ev)
			return nil
		}
		if blk.kind == llm.ItemMessage {
			blk.keepText(ev.Delta)
		}
		if blk != s.active {
			if e := s.held.Keep(len(ev.Delta)); e != nil {
				return s.overflow(e)
			}
			blk.held.WriteString(ev.Delta)
			return nil
		}
		return s.emit("content_block_delta", obj{"index": blk.index, "delta": blockDelta(blk.kind, ev.Delta)})
	case llm.EventItemEnd:
		blk := s.blocks[ev.Index]
		if blk == nil {
			b.loseUnstarted(ev)
			return nil
		}
		counted := blk.heldSignature()
		blk.signature = b.upstreamData(ev)
		if len(ev.Citations) > 0 {
			if blk.kind == llm.ItemMessage {
				var leftOut bool
				blk.citations, leftOut = streamCitations(blk.text.String(), blk.runesNotKept, b.filterCitations(ev.Citations))
				if leftOut {
					b.lose("content.citations", fmt.Sprintf("a citation of text past the first %d MiB of its block is left out", llm.MaxCitationBytes>>20))
				}
			} else {
				b.lose("content.citations", "citations on a non-text block have no place in a Message")
			}
		}
		blk.text.Reset()
		blk.runesNotKept = 0
		if blk != s.active {
			if e := s.held.Keep(len(blk.signature) - counted); e != nil {
				return s.overflow(e)
			}
			blk.ended = true
			return nil
		}
		return s.stopActive()
	case llm.EventMedia:
		if ev.Media == nil {
			return nil
		}
		b.lose("media."+ev.Media.Kind, "Messages has no output image or audio block")
		return nil
	case llm.EventNative:
		b.native(ev)
		return nil
	case llm.EventCandidate:
		b.lose("candidates", "Messages has no place for candidates after the first")
		return nil
	case llm.EventFinish:
		b.upstreamData(ev)
		b.finished(ev)
		sources := b.filterSources(ev.Sources)
		query := b.searchQuery(ev.SearchQueries)
		searched := len(sources) > 0 || query != ""
		if searched {
			callBlk, resBlk := webSearchBlocks(sources, query)
			callIdx := s.next
			s.next++
			if err := s.emit("content_block_start", obj{"index": callIdx, "content_block": callBlk}); err != nil {
				return err
			}
			if err := s.emit("content_block_stop", obj{"index": callIdx}); err != nil {
				return err
			}
			resIdx := s.next
			s.next++
			if err := s.emit("content_block_start", obj{"index": resIdx, "content_block": resBlk}); err != nil {
				return err
			}
			if err := s.emit("content_block_stop", obj{"index": resIdx}); err != nil {
				return err
			}
		}
		if len(ev.CodeExecutions) > 0 {
			b.lose("content.code_execution", "code execution results have no safe representation in a Message without an Anthropic srvtoolu_ ID")
			for _, ce := range ev.CodeExecutions {
				if ce.FilesOmitted {
					b.lose("content.code_execution.files", "files, images, and runs left out (past the size limit or with no result to read) have no place in a Message")
					break
				}
			}
		}
		usage := encodeUsage(ev.Usage)
		if searched {
			usage["server_tool_use"] = obj{"web_search_requests": 1}
		}
		delta := obj{"delta": obj{"stop_reason": b.stopReason(), "stop_sequence": nil}, "usage": usage}
		if len(s.edits) > 0 {
			delta["context_management"] = json.RawMessage(s.edits)
		}
		if err := s.emit("message_delta", delta); err != nil {
			return err
		}
		return s.emit("message_stop", obj{})
	case llm.EventError:
		return s.emit("error", errorFields(ev.Error))
	}
	return nil
}

func (b *builder) loseUnstarted(ev llm.Event) {
	b.lose(fmt.Sprintf("content[%d]", ev.Index), fmt.Sprintf("a %s event for an item that never started", ev.Type))
}

type aggBlock struct {
	kind, callID, name string
	text               strings.Builder
	signature          string
	citations          []llm.Citation
}

type Aggregator struct {
	b       builder
	blocks  map[int]*aggBlock
	order   []int
	sources []llm.Source
	query   string
	final   json.RawMessage
	acc     accumulator
	meter   replysize.Meter
	edits   json.RawMessage
}

func NewAggregator() *Aggregator { return &Aggregator{blocks: map[int]*aggBlock{}} }

func (a *Aggregator) Losses() []llm.Loss {
	return a.b.cites.WithLoss(append(slices.Clip(a.b.losses), a.acc.losses...))
}

func (a *Aggregator) Add(ev llm.Event) {
	b := &a.b
	if ev.Type == llm.EventResponseStart {
		b.start(ev.Response)
		if ev.Response != nil {
			a.edits = ev.Response.ContextEdits
		}
		a.meter.Built(replysize.Text(b.id) + replysize.Text(b.model))
		b.upstreamData(ev)
	}
	if b.upFormat == format {
		if ev.Type == llm.EventFinish && rawType(ev.Raw) == "message" {
			a.final = ev.Raw
			a.meter.Verbatim(len(a.final))
		} else if upstreamEvent(ev.Raw) != "" {
			a.meter.Copied(replysize.JSON(ev.Raw))
			a.acc.add(ev.Raw)
		}
	}
	switch ev.Type {
	case llm.EventItemStart:
		a.meter.Built(replysize.Text(ev.Item.CallID) + replysize.Text(ev.Item.Name) + blockOverhead)
		a.blocks[ev.Index] = &aggBlock{kind: ev.Item.Kind, callID: ev.Item.CallID, name: ev.Item.Name}
		a.order = append(a.order, ev.Index)
		if ev.Item.Kind == llm.ItemToolCall {
			b.tools = true
		}
	case llm.EventTextDelta, llm.EventReasoningDelta:
		a.meter.Built(replysize.Text(ev.Delta))
		a.collect(ev)
	case llm.EventToolInputDelta:
		a.meter.Built(replysize.JSON(ev.Delta))
		a.collect(ev)
	case llm.EventCandidate:
		if b.upFormat != format {
			b.lose("candidates", "Messages has no place for candidates after the first")
		}
	case llm.EventItemEnd:
		sig := b.upstreamData(ev)
		if blk := a.blocks[ev.Index]; blk != nil {
			blk.signature = sig
			a.meter.Built(replysize.Text(blk.signature))
			if b.upFormat != format && len(ev.Citations) > 0 {
				if blk.kind == llm.ItemMessage {
					blk.citations = b.filterCitations(ev.Citations)
					a.meterCitations(blk.text.String(), blk.citations)
				} else {
					b.lose("content.citations", "citations on a non-text block have no place in a Message")
				}
			}
		} else {
			b.loseUnstarted(ev)
		}
	case llm.EventMedia:
		if b.upFormat != format && ev.Media != nil {
			b.lose("media."+ev.Media.Kind, "Messages has no output image or audio block")
		}
	case llm.EventNative:
		if b.upFormat != format {
			b.native(ev)
		}
	case llm.EventFinish:
		b.upstreamData(ev)
		b.finished(ev)
		if b.upFormat != format {
			a.sources = b.filterSources(ev.Sources)
			a.query = b.searchQuery(ev.SearchQueries)
			a.meterSearch(a.sources, a.query)
		}
		if b.upFormat != format && len(ev.CodeExecutions) > 0 {
			b.lose("content.code_execution", "code execution results have no safe representation in a Message without an Anthropic srvtoolu_ ID")
			for _, ce := range ev.CodeExecutions {
				if ce.FilesOmitted {
					b.lose("content.code_execution.files", "files, images, and runs left out (past the size limit or with no result to read) have no place in a Message")
					break
				}
			}
		}
		if ev.Finish != nil {
			a.meter.Built(replysize.Text(ev.Finish.RawReason))
		}
		if ev.Usage != nil {
			a.meter.Built(replysize.JSON(ev.Usage.Raw))
		}
	}
}

func (a *Aggregator) collect(ev llm.Event) {
	blk := a.blocks[ev.Index]
	if blk == nil {
		a.b.loseUnstarted(ev)
		return
	}
	if a.acc.message == nil {
		blk.text.WriteString(ev.Delta)
	}
}

const (
	blockOverhead        = len(`{"type":"tool_use","id":"","name":"","input":{}},`)
	citationJSONOverhead = len(`{"type":"web_search_result_location","url":"","title":"","cited_text":""},`)
	sourceJSONOverhead   = len(`{"type":"web_search_result","url":"","title":"","page_age":null},`)
	searchBlockOverhead  = len(`{"type":"server_tool_use","id":"srvtoolu_0123456789abcdef01234567","name":"web_search","input":{"query":""}},{"type":"web_search_tool_result","tool_use_id":"srvtoolu_0123456789abcdef01234567","content":[]},`)
)

func (a *Aggregator) meterCitations(text string, citations []llm.Citation) {
	if len(citations) == 0 {
		return
	}
	offs := runeByteOffsets(text)
	for _, c := range citations {
		a.meter.Built(replysize.Text(c.URL) + replysize.Text(c.Title) + replysize.Text(citedText(text, offs, c)) + citationJSONOverhead)
	}
}

func (a *Aggregator) meterSearch(sources []llm.Source, query string) {
	if len(sources) == 0 && query == "" {
		return
	}
	a.meter.Built(searchBlockOverhead + replysize.Text(query))
	for _, src := range sources {
		a.meter.Built(replysize.Text(src.URL) + replysize.Text(src.Title) + sourceJSONOverhead)
	}
}

func (a *Aggregator) Size() int {
	return a.meter.Size() + a.b.lossSize + a.acc.lossSize
}

func (a *Aggregator) Response() ([]byte, error) {
	if len(a.final) > 0 {
		return addContextManagement(a.final, a.edits), nil
	}
	if a.acc.message != nil {
		if len(a.edits) > 0 && len(a.acc.message["context_management"]) == 0 {
			a.acc.message["context_management"] = append(json.RawMessage(nil), a.edits...)
		}
		return a.acc.result()
	}
	b := &a.b
	content := []any{}
	var searchCall, searchRes obj
	hasSearch := len(a.sources) > 0 || a.query != ""
	if hasSearch {
		searchCall, searchRes = webSearchBlocks(a.sources, a.query)
	}
	searchEmitted := false
	for _, idx := range a.order {
		blk := a.blocks[idx]
		switch blk.kind {
		case llm.ItemMessage:
			if hasSearch && !searchEmitted {
				content = append(content, searchCall, searchRes)
				searchEmitted = true
			}
			for _, tb := range splitCitedText(blk.text.String(), blk.citations) {
				content = append(content, tb)
			}
		case llm.ItemReasoning:
			t := obj{"type": "thinking", "thinking": blk.text.String()}
			if blk.signature != "" {
				t["signature"] = blk.signature
			}
			content = append(content, t)
		case llm.ItemToolCall:
			content = append(content, obj{"type": "tool_use", "id": blk.callID, "name": blk.name,
				"input": b.toolInput(blk.text.String(), fmt.Sprintf("content[%d].input", len(content)))})
		}
	}
	if hasSearch && !searchEmitted {
		content = append(content, searchCall, searchRes)
	}
	usage := encodeUsage(b.usage)
	if hasSearch {
		usage["server_tool_use"] = obj{"web_search_requests": 1}
	}
	msg := obj{"id": b.id, "type": "message", "role": "assistant", "model": b.model, "content": content,
		"stop_reason": b.stopReason(), "stop_sequence": nil, "usage": usage}
	if len(a.edits) > 0 {
		msg["context_management"] = json.RawMessage(a.edits)
	}
	return json.Marshal(msg)
}

type accumulator struct {
	message  map[string]json.RawMessage
	blocks   map[int]*accBlock
	usage    json.RawMessage
	losses   []llm.Loss
	lost     map[string]bool
	lossSize int
}

type accBlock struct {
	fields    map[string]json.RawMessage
	texts     map[string]*textjoin.Builder
	partial   strings.Builder
	citations []json.RawMessage
	inputs    bool
}

func (a *accumulator) lose(path, detail string) {
	if a.lost[path] || len(a.losses) > llm.MaxLosses {
		return
	}
	if a.lost == nil {
		a.lost = map[string]bool{}
	}
	a.lost[path] = true
	a.lossSize += len(path) + len(detail)
	a.losses = llm.AddLoss(a.losses, llm.Loss{Kind: llm.LossDropped, Path: path, Detail: detail})
}

func (a *accumulator) add(raw json.RawMessage) {
	var ev struct {
		Type         string          `json:"type"`
		Index        int             `json:"index"`
		Message      json.RawMessage `json:"message"`
		ContentBlock json.RawMessage `json:"content_block"`
		Delta        json.RawMessage `json:"delta"`
		Usage        json.RawMessage `json:"usage"`
	}
	if rawjson.Unmarshal(raw, &ev) != nil {
		return
	}
	switch ev.Type {
	case "message_start":
		a.message = rawjson.Object(ev.Message)
		if a.message == nil {
			a.message = map[string]json.RawMessage{}
		}
		a.usage = mergeUsage(a.usage, a.message["usage"])
		a.blocks = map[int]*accBlock{}
	case "content_block_start":
		if a.message == nil {
			return
		}
		f := rawjson.Object(ev.ContentBlock)
		if f == nil {
			return
		}
		blk := &accBlock{fields: f, texts: map[string]*textjoin.Builder{}}
		for _, k := range []string{"text", "thinking"} {
			var s string
			if json.Unmarshal(f[k], &s) == nil {
				blk.texts[k] = &textjoin.Builder{}
				blk.texts[k].WriteString(s)
			}
		}
		var typ string
		_ = json.Unmarshal(f["type"], &typ)
		blk.inputs = typ == "tool_use" || typ == "server_tool_use" || typ == "mcp_tool_use"
		a.blocks[ev.Index] = blk
	case "content_block_delta":
		blk := a.blocks[ev.Index]
		if blk == nil {
			return
		}
		d := rawjson.Object(ev.Delta)
		var typ, s string
		_ = json.Unmarshal(d["type"], &typ)
		appendText := func(key string) {
			if rawjson.Unmarshal(d[key], &s) != nil {
				return
			}
			if blk.texts[key] == nil {
				blk.texts[key] = &textjoin.Builder{}
			}
			blk.texts[key].WriteString(s)
		}
		switch typ {
		case "text_delta":
			appendText("text")
		case "thinking_delta":
			appendText("thinking")
		case "input_json_delta":
			if json.Unmarshal(d["partial_json"], &s) == nil {
				blk.partial.WriteString(s)
			}
		case "signature_delta":
			appendText("signature")
		case "citations_delta":
			blk.citations = append(blk.citations, d["citation"])
		default:
			a.lose(fmt.Sprintf("content[%d].%s", ev.Index, typ), "a stream delta the Message could not be put together from")
		}
	case "message_delta":
		if a.message == nil {
			return
		}
		for k, v := range rawjson.Object(ev.Delta) {
			a.message[k] = v
		}
		if len(ev.Usage) > 0 && string(ev.Usage) != "null" {
			a.usage = mergeUsage(a.usage, ev.Usage)
		}
	case "content_block_stop", "message_stop", "ping":
	default:
		a.lose(ev.Type, "a stream event the Message could not be put together from")
	}
}

func (a *accumulator) result() ([]byte, error) {
	indexes := make([]int, 0, len(a.blocks))
	for i := range a.blocks {
		indexes = append(indexes, i)
	}
	slices.Sort(indexes)
	content := make([]json.RawMessage, 0, len(indexes))
	for _, i := range indexes {
		blk := a.blocks[i]
		for k, t := range blk.texts {
			blk.fields[k], _ = json.Marshal(t.String())
		}
		if len(blk.citations) > 0 {
			var list []json.RawMessage
			_ = json.Unmarshal(blk.fields["citations"], &list)
			blk.fields["citations"], _ = json.Marshal(append(list, blk.citations...))
			blk.citations = nil
		}
		if blk.inputs && blk.partial.Len() > 0 {
			in := json.RawMessage(blk.partial.String())
			if !json.Valid(in) {
				a.lose(fmt.Sprintf("content[%d].input", i), "tool input that is not valid JSON, sent as {}")
				in = json.RawMessage("{}")
			}
			blk.fields["input"] = in
		}
		content = append(content, rawjson.Encode(blk.fields))
	}
	a.message["content"], _ = json.Marshal(content)
	if len(a.usage) > 0 {
		a.message["usage"] = a.usage
	}
	return json.Marshal(a.message)
}

var anthropicStatus = map[string]int{
	"invalid_request_error": http.StatusBadRequest,
	"authentication_error":  http.StatusUnauthorized,
	"billing_error":         http.StatusPaymentRequired,
	"permission_error":      http.StatusForbidden,
	"not_found_error":       http.StatusNotFound,
	"request_too_large":     http.StatusRequestEntityTooLarge,
	"rate_limit_error":      http.StatusTooManyRequests,
	"timeout_error":         http.StatusGatewayTimeout,
	"api_error":             http.StatusInternalServerError,
	"overloaded_error":      529,
}

func errorType(status int) string {
	switch status {
	case http.StatusUnauthorized:
		return "authentication_error"
	case http.StatusPaymentRequired:
		return "billing_error"
	case http.StatusForbidden:
		return "permission_error"
	case http.StatusNotFound:
		return "not_found_error"
	case http.StatusConflict:
		return "conflict_error"
	case http.StatusRequestEntityTooLarge:
		return "request_too_large"
	case http.StatusTooManyRequests:
		return "rate_limit_error"
	case http.StatusRequestTimeout, http.StatusGatewayTimeout:
		return "timeout_error"
	case 529:
		return "overloaded_error"
	}
	if status >= 500 {
		return "api_error"
	}
	return "invalid_request_error"
}

func status(e *llm.Error) int {
	if e.Status >= 400 && e.Status <= 599 {
		return e.Status
	}
	if st, ok := anthropicStatus[e.ProviderCode]; ok && e.Code == llm.CodeUpstream {
		return st
	}
	return errstatus.HTTP(e)
}

func errorFields(e *llm.Error) obj {
	if u := e.UsageLimit; u != nil {
		o := obj{"type": "rate_limit_error",
			"message":   u.Message(),
			"resets_at": u.ResetsAt.Unix(), "reset_seconds": int64(u.ResetAfter().Seconds()), "retryable": false}
		e.Pluxy(o)
		return obj{"type": "error", "error": o}
	}
	st := status(e)
	msg := e.Message
	if msg == "" {
		msg = fmt.Sprintf("%s (%d)", http.StatusText(st), st)
	}
	typ := errorType(st)
	if _, ok := anthropicStatus[e.ProviderCode]; ok && e.Code == llm.CodeUpstream {
		typ = e.ProviderCode
	}
	if e.ProviderCode == llm.ProviderContextLengthExceeded && !strings.Contains(strings.ToLower(msg), "prompt is too long") {
		msg = "prompt is too long: " + msg
	}
	o := obj{"type": typ, "message": msg}
	out := obj{"type": "error", "error": o}
	requestID, details := messagesErrorFields(e.Raw)
	if requestID != nil {
		out["request_id"] = requestID
	}
	if details != nil {
		o["details"] = details
	}
	e.QuotaReset(o)
	e.Pluxy(o)
	return out
}

func messagesErrorFields(raw json.RawMessage) (requestID json.RawMessage, details obj) {
	m := rawjson.Object(raw)
	if m == nil || string(m["type"]) != `"error"` || m["status"] != nil {
		return nil, nil
	}
	inner := rawjson.Object(m["error"])
	if inner == nil {
		return nil, nil
	}
	var id string
	if json.Unmarshal(m["request_id"], &id) == nil && id != "" {
		requestID = m["request_id"]
	}
	var code *string
	if d := rawjson.Object(inner["details"]); d != nil && json.Unmarshal(d["error_code"], &code) == nil && code != nil {
		details = obj{"error_code": *code}
	}
	return requestID, details
}

func ErrorResponse(e *llm.Error) (int, []byte) {
	body, _ := json.Marshal(errorFields(e))
	return status(e), body
}
