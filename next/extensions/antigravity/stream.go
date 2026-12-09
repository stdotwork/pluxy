package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"strings"

	"github.com/stdotwork/pluxy/next/format/geminigenerate"
	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/sdk"
)

type streamDecoder struct {
	*geminigenerate.StreamDecoder
	added   placeholders
	started bool
	held    []byte
	notice  *llm.Error
	legs    legs
}

func newStreamDecoder(added placeholders) *streamDecoder {
	return &streamDecoder{
		StreamDecoder: geminigenerate.NewStreamDecoder(),
		added:         added,
	}
}

func (d *streamDecoder) Decode(data []byte) ([]llm.Event, error) {
	out, err := d.dropContinuation()
	if err != nil {
		return out, err
	}
	frame, paused := d.legs.take(d.added.strip(unwrap(data)), d.StreamDecoder.Usage())
	if paused {
		return out, nil
	}
	if !d.started && d.held == nil {
		if d.notice = noticeError(frame); d.notice != nil {
			d.held = frame
			return out, nil
		}
	}
	events, err := d.decodeFrame(frame)
	return append(out, events...), err
}

func (d *streamDecoder) decodeFrame(frame []byte) ([]llm.Event, error) {
	d.started = true
	var out []llm.Event
	if d.held != nil {
		events, err := d.StreamDecoder.Decode(d.held)
		d.held, d.notice = nil, nil
		if err != nil {
			return events, err
		}
		out = events
	}
	events, err := d.StreamDecoder.Decode(frame)
	return append(out, events...), err
}

func (d *streamDecoder) Close() ([]llm.Event, error) {
	if d.pending() != "" {
		return nil, nil
	}
	if d.notice != nil {
		return nil, d.notice
	}
	return d.StreamDecoder.Close()
}

func unwrap(raw []byte) []byte {
	var env struct {
		Response json.RawMessage `json:"response"`
	}
	if json.Unmarshal(raw, &env) == nil && len(env.Response) > 0 && env.Response[0] == '{' {
		return env.Response
	}
	return raw
}

const (
	retiredNotice    = " is no longer available. Please switch to "
	restrictedNotice = "Request is blocked due to the account restrictions"
)

func noticeError(reply []byte) *llm.Error {
	if bytes.Contains(reply, []byte(`"finishReason"`)) {
		return nil
	}
	var r struct {
		Candidates []struct {
			Content struct {
				Parts []map[string]json.RawMessage `json:"parts"`
			} `json:"content"`
			FinishReason string `json:"finishReason"`
		} `json:"candidates"`
	}
	if json.Unmarshal(reply, &r) != nil || len(r.Candidates) != 1 {
		return nil
	}
	c := r.Candidates[0]
	if c.FinishReason != "" || len(c.Content.Parts) != 1 || len(c.Content.Parts[0]) != 1 {
		return nil
	}
	var text string
	if json.Unmarshal(c.Content.Parts[0]["text"], &text) != nil {
		return nil
	}
	text = strings.TrimSpace(text)
	switch {
	case strings.Contains(text, retiredNotice):
		return &llm.Error{Code: llm.CodeUnsupported, Status: http.StatusNotFound, Scope: llm.ScopeCredential, Retryable: true, Message: sdk.UpstreamText(text)}
	case strings.HasPrefix(text, restrictedNotice):
		return &llm.Error{Code: llm.CodePermission, Status: http.StatusForbidden, Scope: llm.ScopeModel, Retryable: true, Message: sdk.UpstreamText(text)}
	}
	return nil
}
