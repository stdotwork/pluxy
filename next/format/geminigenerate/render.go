package geminigenerate

import (
	"bytes"
	"cmp"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"slices"
	"strings"

	"github.com/stdotwork/pluxy/next/format/internal/rawjson"
	"github.com/stdotwork/pluxy/next/format/internal/replysize"
	"github.com/stdotwork/pluxy/next/format/openairesponses"
	"github.com/stdotwork/pluxy/next/format/sse"
	"github.com/stdotwork/pluxy/next/llm"
)

type obj = map[string]any

func finishReason(f *llm.Finish, upFormat string) string {
	if f == nil {
		return "STOP"
	}
	if upFormat == format && f.RawReason != "" {
		return f.RawReason
	}
	switch f.Reason {
	case llm.FinishStop, llm.FinishToolCalls:
		return "STOP"
	case llm.FinishLength:
		return "MAX_TOKENS"
	case llm.FinishContentFilter:
		return "SAFETY"
	}
	return "OTHER"
}

// encodeUsage writes model usage as usageMetadata, following Gemini's inclusion rules:
// promptTokenCount counts every input token, cached ones included, with the cached part in
// cachedContentTokenCount; candidatesTokenCount leaves out thoughtsTokenCount; totalTokenCount
// is all of them. A count the upstream did not report is left out (UsageMetadata's fields are all
// optional), and the total of a partly unknown usage with it.
func encodeUsage(u *llm.Usage) obj {
	if u == nil {
		return nil
	}
	in, outTok, reasoning := val(u.InputTokens), val(u.OutputTokens), val(u.ReasoningTokens)
	m := obj{}
	known := false
	if u.InputTokens != nil {
		m["promptTokenCount"] = in
		known = true
	}
	if u.OutputTokens != nil {
		m["candidatesTokenCount"] = max(0, outTok-reasoning)
		known = true
	}
	if u.InputTokens != nil && u.OutputTokens != nil {
		m["totalTokenCount"] = in + outTok
	}
	if c := val(u.CachedInputTokens); c > 0 {
		m["cachedContentTokenCount"] = c
		known = true
	}
	if reasoning > 0 {
		m["thoughtsTokenCount"] = reasoning
		known = true
	}
	if !known {
		return nil
	}
	return m
}

func usageLosses(u *llm.Usage, upFormat string) []string {
	if u == nil || upFormat == format || len(u.Raw) == 0 {
		return nil
	}
	carried := map[string]bool{"cached_tokens": true, "reasoning_tokens": true}
	var out []string
	for k, v := range rawjson.Object(u.Raw) {
		switch k {
		case "prompt_tokens", "completion_tokens", "total_tokens", "input_tokens", "output_tokens",
			"cache_read_input_tokens":
			continue
		case "prompt_tokens_details", "input_tokens_details", "completion_tokens_details", "output_tokens_details":
			if d := rawjson.Object(v); d != nil {
				for dk, dv := range d {
					if carried[dk] || string(dv) == "0" || string(dv) == "null" {
						continue
					}
					out = append(out, k+"."+dk)
				}
				continue
			}
		}
		if string(v) == "0" || string(v) == "null" {
			continue
		}
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

type builder struct {
	id, model        string
	upFormat         string
	losses           []llm.Loss
	lost             map[string]bool
	lossSize         int
	sawCandidates    bool
	sawNativeChoices bool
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
	if m := rawjson.Object(r.Raw); len(m) > 0 && r.Format != format {
		keys := make([]string, 0, len(m))
		for k := range m {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		for _, k := range keys {
			b.lose("response."+k, "reply field with no place in a GenerateContentResponse")
		}
	}
}

func (b *builder) upstreamData(ev llm.Event) {
	if len(ev.Raw) == 0 {
		return
	}
	switch b.upFormat {
	case llm.FormatOpenAIResponses:
		for _, p := range openairesponses.OpaqueOutputExceptCitations(ev.Raw) {
			b.lose(p, "reply data with no place in a GenerateContentResponse")
		}
	case llm.FormatAnthropicMessages:
		m := rawjson.Object(ev.Raw)
		var t struct {
			Type string `json:"type"`
		}
		if m == nil {
			return
		}
		if json.Unmarshal(m["delta"], &t) == nil && t.Type == "signature_delta" {
			b.lose("content.signature", "a thinking signature only a Messages upstream can check")
		}
		if json.Unmarshal(m["content_block"], &t) == nil {
			switch t.Type {
			case "", "text", "thinking", "tool_use":
			default:
				b.lose("content."+t.Type, "a Messages content block with no place in a GenerateContentResponse")
			}
		}
	}
}

func (b *builder) eventLosses(ev llm.Event) {
	switch ev.Type {
	case llm.EventResponseStart:
		b.start(ev.Response)
	case llm.EventNative:
		if b.upFormat == llm.FormatOpenAIChat {
			b.sawNativeChoices = true
		}
	case llm.EventCandidate:
		b.sawCandidates = true
	case llm.EventFinish:
		if b.sawNativeChoices && !b.sawCandidates {
			b.lose("choices", "reply data in "+b.upFormat+" with no place in a GenerateContentResponse")
		}
		for _, k := range usageLosses(ev.Usage, b.upFormat) {
			b.lose("usage."+k, "usage field with no place in usageMetadata")
		}
	}
	b.upstreamData(ev)
}

type citedSegment struct {
	text      string
	partIndex int
	byteBase  int
	splits    []textSplit
	citations []llm.Citation
}

type textSplit struct {
	at        int
	partIndex int
}

func (s citedSegment) partAt(start, end int) (partIndex, from int, whole bool) {
	n, _ := slices.BinarySearchFunc(s.splits, start+1, func(split textSplit, at int) int { return cmp.Compare(split.at, at) })
	partIndex, to := s.partIndex, len(s.text)
	if n > 0 {
		partIndex, from = s.splits[n-1].partIndex, s.splits[n-1].at
	}
	if n < len(s.splits) {
		to = s.splits[n].at
	}
	return partIndex, from, end <= to
}

func buildGroundingMetadata(segments []citedSegment, sources []llm.Source, queries []string, b *builder, maxText int) obj {
	textBytes := 0
	chunkIdx := map[string]int{}
	var chunks []any
	addChunk := func(u, title string) (int, bool) {
		if !llm.ValidCitationURL(u) {
			return -1, false
		}
		if idx, ok := chunkIdx[u]; ok {
			return idx, true
		}
		idx := len(chunks)
		chunkIdx[u] = idx
		web := obj{"uri": u}
		if title != "" {
			web["title"] = title
		}
		chunks = append(chunks, obj{"web": web})
		return idx, true
	}
	var supports []any
	for _, seg := range segments {
		for _, c := range seg.citations {
			ci, ok := addChunk(c.URL, c.Title)
			if !ok {
				continue
			}
			if c.StartIndex == nil || c.EndIndex == nil {
				continue
			}
			sb, ok1 := llm.RuneToUTF8ByteOffset(seg.text, *c.StartIndex)
			eb, ok2 := llm.RuneToUTF8ByteOffset(seg.text, *c.EndIndex)
			if !ok1 || !ok2 || eb < sb {
				continue
			}
			partIndex, from, whole := seg.partAt(sb, eb)
			if !whole {
				continue
			}
			gseg := obj{
				"startIndex": seg.byteBase + sb - from,
				"endIndex":   seg.byteBase + eb - from,
			}
			if textBytes+eb-sb <= maxText {
				gseg["text"] = seg.text[sb:eb]
				textBytes += eb - sb
			} else {
				b.lose("groundingMetadata.groundingSupports.segment.text", fmt.Sprintf("the cited text repeated in the supports passed %d MiB; the rest is left out and the offsets stay", maxText>>20))
			}
			if partIndex > 0 {
				gseg["partIndex"] = partIndex
			}
			supports = append(supports, obj{
				"segment":               gseg,
				"groundingChunkIndices": []int{ci},
			})
		}
	}
	for _, s := range sources {
		addChunk(s.URL, s.Title)
	}
	gm := obj{}
	if len(chunks) > 0 {
		gm["groundingChunks"] = chunks
	}
	if len(supports) > 0 {
		gm["groundingSupports"] = supports
	}
	if len(queries) > 0 {
		gm["webSearchQueries"] = queries
	}
	if len(gm) == 0 {
		return nil
	}
	return gm
}

const maxSegmentTextBytes = 1 << 20

func (b *builder) codeExecParts(runs []llm.CodeExecution) []any {
	if len(runs) == 0 {
		return nil
	}
	var out []any
	for _, run := range runs {
		if run.FilesOmitted {
			b.lose("code_execution.files", "files, images, and runs left out (past the size limit or with no result to read) have no place in a GenerateContentResponse")
		}
		if run == (llm.CodeExecution{FilesOmitted: true}) {
			continue
		}
		if run.Code == "" || (run.Language != "" && !strings.EqualFold(run.Language, "python")) {
			b.lose("code_execution", "GenerateContent executableCode holds only Python code")
			continue
		}
		out = append(out, obj{"executableCode": obj{"language": "PYTHON", "code": run.Code}})
		outcome := "OUTCOME_OK"
		if run.Failed {
			outcome = "OUTCOME_FAILED"
		}
		res := obj{"outcome": outcome}
		if run.Output != "" {
			res["output"] = run.Output
		}
		out = append(out, obj{"codeExecutionResult": res})
	}
	return out
}

func (b *builder) response(parts []any, finish *llm.Finish, usage *llm.Usage) obj {
	return b.candidateResponse(0, parts, finish, usage)
}

func (b *builder) candidateResponse(index int, parts []any, finish *llm.Finish, usage *llm.Usage) obj {
	if parts == nil {
		parts = []any{}
	}
	cand := obj{"content": obj{"role": "model", "parts": parts}, "index": index}
	r := obj{"candidates": []any{cand}}
	if finish != nil {
		cand["finishReason"] = finishReason(finish, b.upFormat)
		if u := encodeUsage(usage); u != nil {
			r["usageMetadata"] = u
		}
	}
	if b.model != "" {
		r["modelVersion"] = b.model
	}
	if b.id != "" {
		r["responseId"] = b.id
	}
	return r
}

func (b *builder) toolArgs(args, path string) json.RawMessage {
	var m map[string]json.RawMessage
	if json.Unmarshal([]byte(args), &m) != nil || m == nil {
		if strings.TrimSpace(args) != "" {
			b.lose(path, "tool arguments that are not a JSON object, sent as {}")
		}
		return json.RawMessage("{}")
	}
	return json.RawMessage(args)
}

func (b *builder) callPart(c *call) obj {
	fc := obj{"name": c.name, "args": b.toolArgs(c.args.String(), "content.tool_call."+c.id)}
	if c.id != "" {
		fc["id"] = c.id
	}
	p := obj{"functionCall": fc}
	if c.signature != nil {
		p["thoughtSignature"] = c.signature
	}
	return p
}

type call struct {
	id, name  string
	args      strings.Builder
	signature json.RawMessage
}

func (b *builder) newCall(ev llm.Event) *call {
	c := &call{id: ev.Item.CallID, name: ev.Item.Name}
	b.signature(c, ev)
	return c
}

func (b *builder) signature(c *call, ev llm.Event) {
	if c != nil && b.upFormat == llm.FormatOpenAIChat && len(ev.Raw) > 0 {
		var x struct {
			ExtraContent struct {
				Google struct {
					ThoughtSignature json.RawMessage `json:"thought_signature"`
				} `json:"google"`
			} `json:"extra_content"`
		}
		if json.Unmarshal(ev.Raw, &x) == nil && !isNull(x.ExtraContent.Google.ThoughtSignature) {
			c.signature = x.ExtraContent.Google.ThoughtSignature
		}
	}
}

type StreamWriter struct {
	w      io.Writer
	b      builder
	native bool
	array  bool
	opened bool

	calls        map[int]*call
	order        []int
	msgText      map[int]*strings.Builder
	msgBase      map[int]int
	totalBytes   int
	cited        []citedSegment
	candCalls    map[int]map[int]*call
	candOrder    map[int][]int
	candFinished map[int]bool
}

func NewStreamWriter(w io.Writer) *StreamWriter {
	return &StreamWriter{
		w:       w,
		calls:   map[int]*call{},
		msgText: map[int]*strings.Builder{},
		msgBase: map[int]int{},
	}
}

// NewArrayStreamWriter returns a StreamWriter that writes a streamGenerateContent reply as Google
// serves it without alt=sse: one JSON array that receives each response as it is generated. An
// error is the array's last element. The array is closed by the stream's terminal event.
func NewArrayStreamWriter(w io.Writer) *StreamWriter {
	s := NewStreamWriter(w)
	s.array = true
	return s
}

func (s *StreamWriter) Losses() []llm.Loss { return s.b.losses }

func (s *StreamWriter) send(name string, data []byte) error {
	if !s.array {
		return sse.WriteJSON(s.w, name, data)
	}
	var buf bytes.Buffer
	if s.opened {
		buf.WriteString("\n,")
	} else {
		buf.WriteByte('[')
	}
	if err := json.Compact(&buf, data); err != nil {
		return err
	}
	s.opened = true
	_, err := s.w.Write(buf.Bytes())
	return err
}

func (s *StreamWriter) closeArray() error {
	end := "]"
	if !s.opened {
		end = "[]"
	}
	_, err := io.WriteString(s.w, end)
	return err
}

func (s *StreamWriter) emit(v obj) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return s.send("", data)
}

func (s *StreamWriter) errorEvent(e *llm.Error) error {
	_, body := ErrorResponse(e)
	return s.send("error", body)
}

func (s *StreamWriter) Write(ev llm.Event) error {
	if err := s.write(ev); err != nil {
		return err
	}
	if s.array && ev.Terminal() {
		return s.closeArray()
	}
	return nil
}

func (s *StreamWriter) write(ev llm.Event) error {
	if ev.Type == llm.EventResponseStart {
		s.native = ev.Response.Format == format
	}
	if s.native {
		if ev.Type == llm.EventError {
			return s.errorEvent(ev.Error)
		}
		if len(ev.Raw) > 0 {
			return s.send("", ev.Raw)
		}
		return nil
	}
	b := &s.b
	b.eventLosses(ev)
	switch ev.Type {
	case llm.EventItemStart:
		if ev.Item.Kind == llm.ItemMessage {
			s.msgText[ev.Index] = &strings.Builder{}
			s.msgBase[ev.Index] = s.totalBytes
		}
		if ev.Item.Kind == llm.ItemToolCall {
			s.calls[ev.Index] = b.newCall(ev)
			s.order = append(s.order, ev.Index)
		}
	case llm.EventTextDelta, llm.EventReasoningDelta:
		if ev.Delta == "" {
			return nil
		}
		if ev.Type == llm.EventTextDelta {
			if buf := s.msgText[ev.Index]; buf != nil {
				buf.WriteString(ev.Delta)
			}
			s.totalBytes += len(ev.Delta)
		}
		p := obj{"text": ev.Delta}
		if ev.Type == llm.EventReasoningDelta {
			p["thought"] = true
		}
		return s.emit(b.response([]any{p}, nil, nil))
	case llm.EventToolInputDelta:
		if c := s.calls[ev.Index]; c != nil {
			c.args.WriteString(ev.Delta)
		}
	case llm.EventItemEnd:
		b.signature(s.calls[ev.Index], ev)
		if len(ev.Citations) > 0 {
			text := ""
			if buf := s.msgText[ev.Index]; buf != nil {
				text = buf.String()
			}
			s.cited = append(s.cited, citedSegment{
				text:      text,
				byteBase:  s.msgBase[ev.Index],
				citations: ev.Citations,
			})
		}
		delete(s.msgText, ev.Index)
		delete(s.msgBase, ev.Index)
		if o := ev.Opaque; o != nil && o.Format == llm.OpaqueDevin && o.Data != "" {
			return s.emit(b.response([]any{obj{"text": "", "thought": true, "thoughtSignature": o.Data}}, nil, nil))
		}
	case llm.EventMedia:
		if ev.Media == nil {
			return nil
		}
		if err := llm.ValidOutputMedia(ev.Media); err != nil {
			b.lose("media."+ev.Media.Kind, "invalid or unsafe output media")
			return nil
		}
		return s.emit(b.response([]any{obj{"inlineData": obj{"mimeType": ev.Media.MediaType, "data": ev.Media.Data}}}, nil, nil))
	case llm.EventCandidate:
		c := ev.Candidate
		if c == nil || c.Index < 1 {
			return nil
		}
		switch c.Kind {
		case llm.CandidateTextDelta:
			if c.Delta == "" {
				return nil
			}
			return s.emit(b.candidateResponse(c.Index, []any{obj{"text": c.Delta}}, nil, nil))
		case llm.CandidateReasoningDelta:
			if c.Delta == "" {
				return nil
			}
			return s.emit(b.candidateResponse(c.Index, []any{obj{"text": c.Delta, "thought": true}}, nil, nil))
		case llm.CandidateMedia:
			if c.Media == nil {
				return nil
			}
			if err := llm.ValidOutputMedia(c.Media); err != nil {
				b.lose("media."+c.Media.Kind, "invalid or unsafe output media")
				return nil
			}
			return s.emit(b.candidateResponse(c.Index, []any{obj{"inlineData": obj{"mimeType": c.Media.MediaType, "data": c.Media.Data}}}, nil, nil))
		case llm.CandidateToolCallStart:
			if s.candCalls == nil {
				s.candCalls = map[int]map[int]*call{}
				s.candOrder = map[int][]int{}
			}
			if s.candCalls[c.Index] == nil {
				s.candCalls[c.Index] = map[int]*call{}
			}
			s.candCalls[c.Index][c.Item] = &call{id: c.CallID, name: c.Name}
			s.candOrder[c.Index] = append(s.candOrder[c.Index], c.Item)
		case llm.CandidateToolInputDelta:
			if m := s.candCalls[c.Index]; m != nil {
				if fc := m[c.Item]; fc != nil {
					fc.args.WriteString(c.Delta)
				}
			}
		case llm.CandidateFinish:
			var parts []any
			for _, item := range s.candOrder[c.Index] {
				if fc := s.candCalls[c.Index][item]; fc != nil {
					parts = append(parts, b.callPart(fc))
				}
			}
			delete(s.candOrder, c.Index)
			delete(s.candCalls, c.Index)
			if s.candFinished == nil {
				s.candFinished = map[int]bool{}
			}
			s.candFinished[c.Index] = true
			return s.emit(b.candidateResponse(c.Index, parts, c.Finish, nil))
		}
	case llm.EventFinish:
		if len(s.candOrder) > 0 {
			idxs := make([]int, 0, len(s.candOrder))
			for idx := range s.candOrder {
				if !s.candFinished[idx] {
					idxs = append(idxs, idx)
				}
			}
			slices.Sort(idxs)
			for _, idx := range idxs {
				var parts []any
				for _, item := range s.candOrder[idx] {
					if fc := s.candCalls[idx][item]; fc != nil {
						parts = append(parts, b.callPart(fc))
					}
				}
				if err := s.emit(b.candidateResponse(idx, parts, &llm.Finish{Reason: llm.FinishStop}, nil)); err != nil {
					return err
				}
			}
			clear(s.candOrder)
			clear(s.candCalls)
		}
		parts := b.codeExecParts(ev.CodeExecutions)
		for _, idx := range s.order {
			parts = append(parts, b.callPart(s.calls[idx]))
		}
		resp := b.response(parts, ev.Finish, ev.Usage)
		if gm := buildGroundingMetadata(s.cited, ev.Sources, ev.SearchQueries, b, maxSegmentTextBytes); gm != nil {
			resp["candidates"].([]any)[0].(obj)["groundingMetadata"] = gm
		}
		return s.emit(resp)
	case llm.EventError:
		return s.errorEvent(ev.Error)
	}
	return nil
}

type aggPart struct {
	kind        string
	text        strings.Builder
	call        *call
	media       *llm.OutputMedia
	citations   []llm.Citation
	mediaBefore int
	resumed     []*aggPart
	partIndex   int
}

func (p *aggPart) latest() *aggPart {
	if n := len(p.resumed); n > 0 {
		return p.resumed[n-1]
	}
	return p
}

func (p *aggPart) textLen() int {
	n := p.text.Len()
	for _, r := range p.resumed {
		n += r.text.Len()
	}
	return n
}

func (p *aggPart) leftEmptyByMedia() bool { return p.text.Len() == 0 && len(p.resumed) > 0 }

func (p *aggPart) citedSegment() citedSegment {
	seg := citedSegment{partIndex: p.partIndex, citations: p.citations}
	texts := []string{p.text.String()}
	at := p.text.Len()
	for _, r := range p.resumed {
		seg.splits = append(seg.splits, textSplit{at: at, partIndex: r.partIndex})
		texts = append(texts, r.text.String())
		at += r.text.Len()
	}
	seg.text = strings.Join(texts, "")
	return seg
}

type candAgg struct {
	order  []*aggPart
	calls  map[int]*call
	finish *llm.Finish
}

type Aggregator struct {
	b              builder
	native         bool
	firstRaw       json.RawMessage
	rawCount       int
	chunks         chunkMerger
	parts          map[int]*aggPart
	order          []*aggPart
	cands          map[int]*candAgg
	finish         *llm.Finish
	usage          *llm.Usage
	sources        []llm.Source
	queries        []string
	codeExecutions []llm.CodeExecution
	meter          replysize.Meter
	media          []*aggPart
	mediaSeen      int
	segText        int
	reserve        int
}

func NewAggregator() *Aggregator { return &Aggregator{parts: map[int]*aggPart{}} }

func (a *Aggregator) Losses() []llm.Loss { return a.b.losses }

func (a *Aggregator) Add(ev llm.Event) {
	a.add(ev)
	for a.Size()+a.reserve > llm.MaxNonStreamedReplyBytes && len(a.media) > 0 {
		p := a.media[len(a.media)-1]
		a.media = a.media[:len(a.media)-1]
		a.meter.Built(-mediaSize(p.media))
		a.b.lose("media."+p.media.Kind, fmt.Sprintf("left out: the reply would pass %d MiB, the limit for a non-streamed reply", llm.MaxNonStreamedReplyBytes>>20))
		p.kind, p.media = "", nil
	}
}

func (a *Aggregator) segmentText(textLen int, cits []llm.Citation) int {
	n := 0
	for _, c := range cits {
		if c.StartIndex != nil && c.EndIndex != nil && *c.EndIndex >= *c.StartIndex {
			n += min(textLen, 4*(*c.EndIndex-*c.StartIndex))
		}
	}
	grown := min(maxSegmentTextBytes, a.segText+n) - a.segText
	a.segText += grown
	if a.segText >= maxSegmentTextBytes {
		a.reserve = 1 << 10
	}
	return grown
}

func (a *Aggregator) add(ev llm.Event) {
	if ev.Type == llm.EventResponseStart {
		a.native = ev.Response.Format == format
	}
	if !a.native {
		a.b.eventLosses(ev)
	}
	if ev.Type == llm.EventToolInputDelta {
		a.meter.Built(replysize.JSON(ev.Delta))
	} else {
		a.meter.Built(replysize.Text(ev.Delta))
	}
	if a.native && len(ev.Raw) > 0 {
		a.addRaw(ev.Raw)
	}
	switch ev.Type {
	case llm.EventResponseStart:
		a.b.id, a.b.model, a.b.upFormat = ev.Response.ID, ev.Response.Model, ev.Response.Format
		a.meter.Built(replysize.Text(a.b.id) + replysize.Text(a.b.model))
	case llm.EventItemStart:
		a.meter.Built(replysize.Text(ev.Item.CallID) + replysize.Text(ev.Item.Name) + partOverhead)
		p := &aggPart{kind: ev.Item.Kind, mediaBefore: a.mediaSeen}
		if ev.Item.Kind == llm.ItemToolCall {
			p.call = a.b.newCall(ev)
			a.meter.Built(replysize.JSON(p.call.signature))
		}
		a.parts[ev.Index] = p
		a.order = append(a.order, p)
	case llm.EventMedia:
		if a.native || ev.Media == nil {
			return
		}
		if err := llm.ValidOutputMedia(ev.Media); err != nil {
			a.b.lose("media."+ev.Media.Kind, "invalid or unsafe output media")
			return
		}
		m := *ev.Media
		a.meter.Built(mediaSize(&m))
		p := &aggPart{kind: llm.EventMedia, media: &m}
		a.order = append(a.order, p)
		a.media = append(a.media, p)
		a.mediaSeen++
	case llm.EventCandidate:
		if a.native || ev.Candidate == nil || ev.Candidate.Index < 1 {
			return
		}
		c := ev.Candidate
		if a.cands == nil {
			a.cands = map[int]*candAgg{}
		}
		ca := a.cands[c.Index]
		if ca == nil {
			ca = &candAgg{calls: map[int]*call{}}
			a.cands[c.Index] = ca
		}
		if c.Kind == llm.CandidateToolInputDelta {
			a.meter.Built(replysize.JSON(c.Delta))
		} else {
			a.meter.Built(replysize.Text(c.Delta))
		}
		switch c.Kind {
		case llm.CandidateTextDelta:
			if c.Delta == "" {
				return
			}
			if n := len(ca.order); n > 0 && ca.order[n-1].kind == llm.ItemMessage {
				ca.order[n-1].text.WriteString(c.Delta)
			} else {
				p := &aggPart{kind: llm.ItemMessage}
				p.text.WriteString(c.Delta)
				ca.order = append(ca.order, p)
				a.meter.Built(partOverhead)
			}
		case llm.CandidateReasoningDelta:
			if c.Delta == "" {
				return
			}
			if n := len(ca.order); n > 0 && ca.order[n-1].kind == llm.ItemReasoning {
				ca.order[n-1].text.WriteString(c.Delta)
			} else {
				p := &aggPart{kind: llm.ItemReasoning}
				p.text.WriteString(c.Delta)
				ca.order = append(ca.order, p)
				a.meter.Built(partOverhead)
			}
		case llm.CandidateToolCallStart:
			a.meter.Built(replysize.Text(c.CallID) + replysize.Text(c.Name) + partOverhead)
			fc := &call{id: c.CallID, name: c.Name}
			ca.calls[c.Item] = fc
			ca.order = append(ca.order, &aggPart{kind: llm.ItemToolCall, call: fc})
		case llm.CandidateToolInputDelta:
			if fc := ca.calls[c.Item]; fc != nil {
				fc.args.WriteString(c.Delta)
			}
		case llm.CandidateMedia:
			if c.Media == nil {
				return
			}
			if err := llm.ValidOutputMedia(c.Media); err != nil {
				a.b.lose("media."+c.Media.Kind, "invalid or unsafe output media")
				return
			}
			m := *c.Media
			a.meter.Built(mediaSize(&m))
			p := &aggPart{kind: llm.EventMedia, media: &m}
			ca.order = append(ca.order, p)
			a.media = append(a.media, p)
		case llm.CandidateFinish:
			ca.finish = c.Finish
			if c.Finish != nil {
				a.meter.Built(replysize.Text(c.Finish.RawReason))
			}
		}
	case llm.EventTextDelta, llm.EventReasoningDelta:
		if p := a.parts[ev.Index]; p != nil && ev.Delta != "" {
			a.textPart(p).text.WriteString(ev.Delta)
		}
	case llm.EventToolInputDelta:
		if p := a.parts[ev.Index]; p != nil && p.call != nil {
			p.call.args.WriteString(ev.Delta)
		}
	case llm.EventItemEnd:
		if o := ev.Opaque; o != nil && o.Format == llm.OpaqueDevin && o.Data != "" && !a.native {
			a.b.lose("content.thoughtSignature", "a Devin reasoning signature, which an unstreamed GenerateContentResponse does not carry")
		}
		if p := a.parts[ev.Index]; p != nil {
			if len(ev.Citations) > 0 {
				p.citations = ev.Citations
				if !a.native {
					for _, c := range ev.Citations {
						a.meter.Built(replysize.Text(c.URL) + replysize.Text(c.Title) + 48)
					}
					a.meter.Built(a.segmentText(p.textLen(), ev.Citations))
				}
			}
			if p.call != nil {
				a.meter.Built(-replysize.JSON(p.call.signature))
				a.b.signature(p.call, ev)
				a.meter.Built(replysize.JSON(p.call.signature))
			}
		}
	case llm.EventFinish:
		a.finish, a.usage, a.sources, a.codeExecutions = ev.Finish, ev.Usage, ev.Sources, ev.CodeExecutions
		a.queries = ev.SearchQueries
		if !a.native {
			for _, q := range ev.SearchQueries {
				a.meter.Built(replysize.Text(q) + len(`"",`))
			}
			for _, s := range ev.Sources {
				a.meter.Built(replysize.Text(s.URL) + replysize.Text(s.Title) + 32)
			}
			for _, ce := range ev.CodeExecutions {
				a.meter.Built(replysize.Text(ce.Code) + replysize.Text(ce.Language) + replysize.Text(ce.Output) + 64)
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

func (a *Aggregator) textPart(item *aggPart) *aggPart {
	p := item.latest()
	if p.mediaBefore == a.mediaSeen || (p.kind != llm.ItemMessage && p.kind != llm.ItemReasoning) {
		return p
	}
	next := &aggPart{kind: p.kind, mediaBefore: a.mediaSeen}
	item.resumed = append(item.resumed, next)
	a.order = append(a.order, next)
	a.meter.Built(partOverhead)
	return next
}

const partOverhead = len(`{"functionCall":{"id":"","name":"","args":{}}},`)

func (a *Aggregator) Size() int { return a.meter.Size() + a.b.lossSize }

func mediaSize(m *llm.OutputMedia) int {
	return replysize.Text(m.MediaType) + replysize.Text(m.Data) + partOverhead
}

func (a *Aggregator) addRaw(raw json.RawMessage) {
	a.meter.Copied(replysize.JSON(raw))
	a.rawCount++
	switch a.rawCount {
	case 1:
		a.firstRaw = raw
		a.meter.Verbatim(len(raw))
		return
	case 2:
		a.meter.NotVerbatim()
		a.chunks.add(a.firstRaw)
		a.firstRaw = nil
	}
	a.chunks.add(raw)
}

func (a *Aggregator) Response() ([]byte, error) {
	if a.native && a.rawCount == 1 {
		return a.firstRaw, nil
	}
	if a.native && a.rawCount > 1 {
		return a.chunks.response(&a.b)
	}
	b := &a.b
	runParts := b.codeExecParts(a.codeExecutions)
	var parts []any
	var citedItems []*aggPart
	runsAt := 0
	for _, p := range a.order {
		switch p.kind {
		case llm.ItemMessage:
			if len(p.citations) > 0 {
				citedItems = append(citedItems, p)
			}
			if p.leftEmptyByMedia() {
				continue
			}
			p.partIndex = len(parts)
			parts = append(parts, obj{"text": p.text.String()})
			runsAt = len(parts)
		case llm.ItemReasoning:
			if p.leftEmptyByMedia() {
				continue
			}
			parts = append(parts, obj{"text": p.text.String(), "thought": true})
			runsAt = len(parts)
		case llm.ItemToolCall:
			parts = append(parts, b.callPart(p.call))
		case llm.EventMedia:
			parts = append(parts, obj{"inlineData": obj{"mimeType": p.media.MediaType, "data": p.media.Data}})
			runsAt = len(parts)
		}
	}
	var cited []citedSegment
	for _, item := range citedItems {
		cited = append(cited, item.citedSegment())
	}
	if a.native {
		runsAt = 0
	}
	parts = slices.Insert(parts, runsAt, runParts...)
	finish := a.finish
	if finish == nil {
		finish = &llm.Finish{Reason: llm.FinishOther}
	}
	resp := b.response(parts, finish, a.usage)
	maxText := maxSegmentTextBytes
	if a.native {
		maxText = math.MaxInt32
	}
	if gm := buildGroundingMetadata(cited, a.sources, a.queries, b, maxText); gm != nil {
		resp["candidates"].([]any)[0].(obj)["groundingMetadata"] = gm
	}
	if len(a.cands) > 0 {
		idxs := make([]int, 0, len(a.cands))
		for idx := range a.cands {
			idxs = append(idxs, idx)
		}
		slices.Sort(idxs)
		cands := resp["candidates"].([]any)
		for _, idx := range idxs {
			ca := a.cands[idx]
			cparts := []any{}
			for _, p := range ca.order {
				switch p.kind {
				case llm.ItemMessage:
					cparts = append(cparts, obj{"text": p.text.String()})
				case llm.ItemReasoning:
					cparts = append(cparts, obj{"text": p.text.String(), "thought": true})
				case llm.ItemToolCall:
					cparts = append(cparts, b.callPart(p.call))
				case llm.EventMedia:
					cparts = append(cparts, obj{"inlineData": obj{"mimeType": p.media.MediaType, "data": p.media.Data}})
				}
			}
			cf := ca.finish
			if cf == nil {
				cf = &llm.Finish{Reason: llm.FinishOther}
			}
			cands = append(cands, obj{
				"content":      obj{"role": "model", "parts": cparts},
				"index":        idx,
				"finishReason": finishReason(cf, b.upFormat),
			})
		}
		resp["candidates"] = cands
	}
	return json.Marshal(resp)
}

func googleStatusOf(status int) string {
	switch status {
	case http.StatusBadRequest:
		return "INVALID_ARGUMENT"
	case http.StatusUnauthorized:
		return "UNAUTHENTICATED"
	case http.StatusForbidden:
		return "PERMISSION_DENIED"
	case http.StatusNotFound:
		return "NOT_FOUND"
	case http.StatusConflict:
		return "ABORTED"
	case http.StatusRequestEntityTooLarge:
		return "INVALID_ARGUMENT"
	case http.StatusTooManyRequests:
		return "RESOURCE_EXHAUSTED"
	case 499:
		return "CANCELLED"
	case http.StatusNotImplemented:
		return "UNIMPLEMENTED"
	case http.StatusServiceUnavailable:
		return "UNAVAILABLE"
	case http.StatusGatewayTimeout:
		return "DEADLINE_EXCEEDED"
	}
	if status >= 500 {
		return "INTERNAL"
	}
	return "FAILED_PRECONDITION"
}

func status(e *llm.Error) int {
	if e.Status >= 400 && e.Status <= 599 {
		return e.Status
	}
	switch e.Code {
	case llm.CodeInvalidRequest, llm.CodeUnsupported:
		return http.StatusBadRequest
	case llm.CodeAuth:
		return http.StatusUnauthorized
	case llm.CodePermission, llm.CodeAccountClosed:
		return http.StatusForbidden
	case llm.CodeNotFound:
		return http.StatusNotFound
	case llm.CodeRateLimit, llm.CodeQuota:
		return http.StatusTooManyRequests
	case llm.CodeUnavailable, llm.CodeExtensionUnavailable:
		return http.StatusServiceUnavailable
	case llm.CodeCancelled:
		return 499
	case llm.CodeInternal:
		return http.StatusInternalServerError
	}
	return http.StatusBadGateway
}

func ErrorResponse(e *llm.Error) (int, []byte) {
	if u := e.UsageLimit; u != nil {
		o := u.ErrorObject()
		e.Pluxy(o)
		b, _ := json.Marshal(obj{"error": o})
		return http.StatusTooManyRequests, b
	}
	st := status(e)
	msg := e.Message
	if msg == "" {
		msg = fmt.Sprintf("%s (%d)", http.StatusText(st), st)
	}
	name := googleStatusOf(st)
	if _, ok := googleStatus[e.ProviderCode]; ok || (isGoogleError(e.Raw) && strings.ToUpper(e.ProviderCode) == e.ProviderCode && e.ProviderCode != "") {
		name = e.ProviderCode
	}
	body := obj{"code": st, "message": msg, "status": name}
	if isGoogleError(e.Raw) {
		// Google's code is a number and its details a list; another format's error can have a
		// details member that means something else.
		var g struct {
			Error struct {
				Code    json.RawMessage `json:"code"`
				Status  string          `json:"status"`
				Details json.RawMessage `json:"details"`
			} `json:"error"`
		}
		var code int
		if json.Unmarshal(e.Raw, &g) == nil && json.Unmarshal(g.Error.Code, &code) == nil {
			var details []json.RawMessage
			if !isNull(g.Error.Details) && json.Unmarshal(g.Error.Details, &details) == nil {
				body["details"] = g.Error.Details
			}
			if _, ok := googleStatus[g.Error.Status]; ok && code == st && e.ProviderCode == llm.ProviderContextLengthExceeded {
				body["status"] = g.Error.Status
			}
		}
	}
	e.QuotaReset(body)
	e.Pluxy(body)
	b, _ := json.Marshal(obj{"error": body})
	return st, b
}
