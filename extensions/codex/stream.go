package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"sort"
	"strings"
	"sync/atomic"

	"github.com/stdotwork/pluxy/sdk"
	"github.com/stdotwork/pluxy/sdk/format/openairesponses"
	"github.com/stdotwork/pluxy/sdk/llm"
	"github.com/stdotwork/pluxy/sdk/wirecase"
)

type reporting struct {
	*sdk.Stream
	tr      *llm.Translation
	headers map[string]string
	owner   reasoningOwner
}

func (r *reporting) Send(ev llm.Event) error {
	if ev.Type == llm.EventResponseStart && ev.Response != nil {
		info := *ev.Response
		info.Translation = r.tr
		info.Headers = r.headers
		ev.Response = &info
	}
	if ev.Type == llm.EventItemEnd && ev.Opaque != nil {
		seenReasoning.remember(reasoningMade, r.owner.key(ev.Opaque.Data))
	}
	return r.Stream.Send(ev)
}

type renamer struct {
	eventSender
	names map[string]string
}

func (r renamer) Send(ev llm.Event) error {
	if ev.Type == llm.EventItemStart && ev.Item != nil && r.names[ev.Item.Name] != "" {
		item := *ev.Item
		item.Name = r.names[item.Name]
		ev.Item = &item
	}
	return r.eventSender.Send(ev)
}

type eventSender interface{ Send(llm.Event) error }

func relay(ctx context.Context, resp *http.Response, out eventSender, rep *repairs) error {
	rep.limit = activeLimit(resp.Header)
	out = &turnStateSender{eventSender: out, rep: rep}
	body := bufio.NewReader(resp.Body)
	if completeReply(resp.Header.Get("Content-Type"), body) {
		whole := *resp
		whole.Body = io.NopCloser(body)
		raw, err := sdk.ReadReply(ctx, &whole)
		if err != nil {
			return err
		}
		events, losses, err := openairesponses.DecodeResponseLosses(raw)
		for _, l := range llm.ReplyLosses(losses, rep.req.BodyReachesClient(llm.FormatOpenAIResponses, false)) {
			fmt.Fprintf(os.Stderr, "reply loss: %s %s (%s)\n", l.Kind, l.Path, l.Detail)
		}
		if err != nil {
			return rep.classify(err)
		}
		for _, ev := range events {
			if err := out.Send(ev); err != nil {
				return err
			}
		}
		return nil
	}
	b := holdBootstrap(out)
	dec := &repairingDecoder{StreamDecoder: openairesponses.NewStreamDecoder(), rep: rep}
	return b.end(sdk.RelayStream(ctx, bufferedBody{body, resp.Body}, b, dec, sdk.ReportLosses(rep.req.BodyReachesClient(llm.FormatOpenAIResponses, true))))
}

type bufferedBody struct {
	io.Reader
	io.Closer
}

func completeReply(contentType string, body *bufio.Reader) bool {
	if contentType == "" {
		return startsWithObject(body)
	}
	return !wirecase.IsEventStream(contentType)
}

func startsWithObject(body *bufio.Reader) bool {
	for n := 1; ; n++ {
		b, _ := body.Peek(n)
		if len(b) < n {
			return false
		}
		switch b[n-1] {
		case ' ', '\t', '\r', '\n':
		default:
			return b[n-1] == '{'
		}
	}
}

type repairingDecoder struct {
	sdk.StreamDecoder
	rep *repairs
}

func (d *repairingDecoder) Decode(data []byte) ([]llm.Event, error) {
	d.rep.frameQuota(data)
	d.rep.frameTurnState(data)
	data, err := d.rep.apply(data)
	if err != nil {
		return nil, err
	}
	events, err := d.StreamDecoder.Decode(data)
	if err != nil {
		return events, d.rep.classify(failedFirst(events, err))
	}
	return events, nil
}

func (d *repairingDecoder) Close() ([]llm.Event, error) {
	events, err := d.StreamDecoder.Close()
	if err != nil {
		return events, d.rep.classify(err)
	}
	return events, nil
}

func (d *repairingDecoder) Losses() []llm.Loss {
	if lr, ok := d.StreamDecoder.(interface{ Losses() []llm.Loss }); ok {
		return lr.Losses()
	}
	return nil
}

func emptyIncomplete() *llm.Error {
	return &llm.Error{Code: llm.CodeUpstream, Status: http.StatusBadGateway, Scope: llm.ScopeRequest,
		Message: "stream error: upstream terminated with incomplete empty response (0 tokens)"}
}

type repairs struct {
	done              map[int]json.RawMessage
	produced          bool
	keepOutput        bool
	req               *llm.Request
	model             string
	modelLevelCooling bool
	limit             string
	quotaOut          *sdk.Stream
	turnState         string
	inbandTurnState   atomic.Bool
}

const turnStateKey = "x-codex-turn-state"

func (p *repairs) frameTurnState(data []byte) {
	if p.inbandTurnState.Load() || !bytes.Contains(data, []byte(`"response.metadata"`)) {
		return
	}
	var f struct {
		Type string `json:"type"`
	}
	if json.Unmarshal(data, &f) == nil && f.Type == "response.metadata" && frameHeaders(data).Get(turnStateKey) != "" {
		p.inbandTurnState.Store(true)
	}
}

type turnStateSender struct {
	eventSender
	rep *repairs
}

func (t *turnStateSender) Send(ev llm.Event) error {
	if err := t.eventSender.Send(ev); err != nil {
		return err
	}
	if ev.Type != llm.EventResponseStart || t.rep.turnState == "" || t.rep.inbandTurnState.Load() {
		return nil
	}
	raw, err := json.Marshal(map[string]any{"type": "response.metadata", "headers": map[string]string{turnStateKey: t.rep.turnState}})
	if err != nil {
		return err
	}
	return t.eventSender.Send(llm.Event{Type: llm.EventNative, Raw: raw})
}

func newRepairs() *repairs { return &repairs{done: map[int]json.RawMessage{}} }

func (p *repairs) classify(err error) error {
	return classify(err, p.model, p.modelLevelCooling, p.limit)
}

func (p *repairs) apply(data []byte) ([]byte, error) {
	var ev map[string]json.RawMessage
	if json.Unmarshal(data, &ev) != nil {
		return data, nil
	}
	var typ string
	_ = json.Unmarshal(ev["type"], &typ)
	switch typ {
	case "response.output_text.delta", "response.reasoning_text.delta", "response.reasoning_summary_text.delta", "response.function_call_arguments.delta":
		var delta string
		if json.Unmarshal(ev["delta"], &delta) == nil && strings.TrimSpace(delta) != "" {
			p.produced = true
		}
		return data, nil
	case "response.output_item.done":
		var item map[string]json.RawMessage
		if json.Unmarshal(ev["item"], &item) == nil && item != nil {
			p.produced = true
		}
		var idx int
		if json.Unmarshal(ev["output_index"], &idx) == nil {
			p.done[idx] = ev["item"]
		}
		return data, nil
	case "response.done":
		ev["type"] = raw("response.completed")
	case "response.completed", "response.incomplete":
	default:
		return data, nil
	}
	var r map[string]json.RawMessage
	_ = json.Unmarshal(ev["response"], &r)
	var output []json.RawMessage
	_ = json.Unmarshal(r["output"], &output)
	if typ == "response.incomplete" && !p.produced && len(output) == 0 && r != nil {
		var usage map[string]json.RawMessage
		if json.Unmarshal(r["usage"], &usage) == nil && string(bytes.TrimSpace(usage["output_tokens"])) == "0" {
			return nil, emptyIncomplete()
		}
	}
	if r != nil && len(p.done) > 0 {
		if len(output) == 0 {
			if p.keepOutput {
				return raw(ev), nil
			}
			idx := make([]int, 0, len(p.done))
			for i := range p.done {
				idx = append(idx, i)
			}
			sort.Ints(idx)
			for _, i := range idx {
				output = append(output, p.done[i])
			}
			r["output"] = raw(output)
			ev["response"] = raw(r)
		} else if !p.keepOutput && p.restoreIDs(output) {
			r["output"] = raw(output)
			ev["response"] = raw(r)
		}
	}
	return raw(ev), nil
}

func (p *repairs) restoreIDs(output []json.RawMessage) bool {
	changed := false
	for i, it := range output {
		var item map[string]json.RawMessage
		if json.Unmarshal(it, &item) != nil || item == nil || hasID(item["id"]) {
			continue
		}
		var finished struct {
			ID string `json:"id"`
		}
		if json.Unmarshal(p.done[i], &finished) != nil || strings.TrimSpace(finished.ID) == "" {
			continue
		}
		item["id"] = raw(finished.ID)
		output[i] = raw(item)
		changed = true
	}
	return changed
}

func hasID(v json.RawMessage) bool {
	var s string
	if json.Unmarshal(v, &s) == nil {
		return strings.TrimSpace(s) != ""
	}
	return len(v) > 0
}
