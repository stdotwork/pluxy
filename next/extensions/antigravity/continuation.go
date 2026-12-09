package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/sdk"
)

const (
	maxLegs     = 32
	legAttempts = 3
)

var budgetSpentTexts = []string{
	"max_output_tokens",
	"has already been exhausted",
	"the input token count exceeds the maximum number of tokens allowed",
	"more than the max tokens limit allowed",
}

type legs struct {
	base     map[string]int64
	next     map[string]int64
	token    string
	paused   []byte
	stopped  []byte
	unpaused []byte
}

func (l *legs) take(frame []byte, earlier *llm.Usage) ([]byte, bool) {
	if l.base == nil && !bytes.Contains(frame, []byte(`"continuationToken"`)) {
		return frame, false
	}
	var obj map[string]json.RawMessage
	if json.Unmarshal(frame, &obj) != nil || obj == nil {
		return frame, false
	}
	var cands []map[string]json.RawMessage
	token := ""
	if json.Unmarshal(obj["candidates"], &cands) == nil && len(cands) > 0 {
		for i, c := range cands {
			t, _ := stringOf(c["continuationToken"])
			delete(c, "continuationToken")
			if reason, _ := stringOf(c["finishReason"]); i == 0 && reason == "CONTINUATION" && t != "" {
				token = t
			}
		}
		obj["candidates"], _ = json.Marshal(cands)
	}
	if usage, ok := obj["usageMetadata"]; ok && l.base != nil {
		obj["usageMetadata"] = addCounts(l.base, usage)
	}
	out, err := json.Marshal(obj)
	if err != nil {
		return frame, false
	}
	if token == "" {
		return out, false
	}
	l.token, l.unpaused = token, out
	l.next = tokenCounts(obj["usageMetadata"])
	if l.next == nil && earlier != nil {
		l.next = tokenCounts(earlier.Raw)
	}
	delete(cands[0], "finishReason")
	obj["candidates"], _ = json.Marshal(cands)
	l.paused, _ = json.Marshal(obj)
	cands[0]["finishReason"] = json.RawMessage(`"MAX_TOKENS"`)
	obj["candidates"], _ = json.Marshal(cands)
	l.stopped, _ = json.Marshal(obj)
	return out, true
}

func (l *legs) clear() {
	l.next, l.token, l.paused, l.stopped, l.unpaused = nil, "", nil, nil, nil
}

func tokenCounts(raw json.RawMessage) map[string]int64 {
	var u map[string]json.RawMessage
	if json.Unmarshal(raw, &u) != nil || u == nil {
		return nil
	}
	counts := map[string]int64{}
	for k, v := range u {
		var n int64
		if json.Unmarshal(v, &n) == nil {
			counts[k] = n
		}
	}
	return counts
}

func addCounts(base map[string]int64, raw json.RawMessage) json.RawMessage {
	var u map[string]json.RawMessage
	if json.Unmarshal(raw, &u) != nil || u == nil {
		return raw
	}
	for k, n := range base {
		var v int64
		if cur, ok := u[k]; ok && json.Unmarshal(cur, &v) != nil {
			continue
		}
		u[k], _ = json.Marshal(v + n)
	}
	out, err := json.Marshal(u)
	if err != nil {
		return raw
	}
	return out
}

func (d *streamDecoder) pending() string { return d.legs.token }

func (d *streamDecoder) nextLeg() ([]llm.Event, error) {
	frame, base := d.legs.paused, d.legs.next
	d.legs.clear()
	if base != nil {
		d.legs.base = base
	}
	return d.decodeFrame(frame)
}

func (d *streamDecoder) dropContinuation() ([]llm.Event, error) {
	frame := d.legs.unpaused
	if frame == nil {
		return nil, nil
	}
	d.legs.clear()
	return d.decodeFrame(frame)
}

func (d *streamDecoder) stop() ([]llm.Event, error) {
	frame := d.legs.stopped
	d.legs.clear()
	out, err := d.decodeFrame(frame)
	if err != nil {
		return out, err
	}
	end, err := d.Close()
	return append(out, end...), err
}

func relayLegs(ctx context.Context, resp *http.Response, send sdk.EventSender, dec *streamDecoder, openNext func(token string) (*http.Response, error)) error {
	for leg := 1; ; leg++ {
		err := relayLeg(ctx, resp, send, dec)
		if err != nil {
			return brokenLeg(err, leg, send, dec)
		}
		token := dec.pending()
		if token == "" {
			return nil
		}
		if leg == maxLegs {
			return emit(send, dec.stop)
		}
		resp, err = openLeg(ctx, openNext, token)
		switch {
		case err == nil:
			if err := emit(send, dec.nextLeg); err != nil {
				resp.Body.Close()
				return err
			}
		case budgetSpent(err):
			return emit(send, dec.stop)
		default:
			return brokenLeg(err, leg+1, send, dec)
		}
	}
}

func relayLeg(ctx context.Context, resp *http.Response, send sdk.EventSender, dec *streamDecoder) error {
	defer resp.Body.Close()
	return sdk.RelayStream(ctx, resp.Body, send, dec, sdk.StreamFailures(statusOptions("")))
}

func openLeg(ctx context.Context, open func(token string) (*http.Response, error), token string) (*http.Response, error) {
	for attempt := 1; ; attempt++ {
		resp, err := open(token)
		wait, again := legRetry(err)
		if err == nil || !again || attempt == legAttempts {
			return resp, err
		}
		if err := sleep(ctx, wait); err != nil {
			return nil, err
		}
	}
}

func legRetry(err error) (time.Duration, bool) {
	e := asLLMError(err)
	if e == nil || e.RetryAfterMS <= 0 || (e.Code != llm.CodeUnavailable && e.Code != llm.CodeRateLimit) {
		return 0, false
	}
	wait := time.Duration(e.RetryAfterMS) * time.Millisecond
	return wait, wait <= maxOverloadPause
}

func budgetSpent(err error) bool {
	e := asLLMError(err)
	if e == nil || e.Code == llm.CodeQuota || e.Code == llm.CodeRateLimit {
		return false
	}
	msg := strings.ToLower(e.Message)
	for _, t := range budgetSpentTexts {
		if strings.Contains(msg, t) {
			return true
		}
	}
	return false
}

func brokenLeg(err error, leg int, send sdk.EventSender, dec *streamDecoder) error {
	held := dec.pending() != ""
	if sendErr := emit(send, dec.dropContinuation); sendErr != nil {
		return sendErr
	}
	e := asLLMError(err)
	if e == nil {
		return err
	}
	if held || (leg > 1 && e.Usage == nil) {
		e.Usage = dec.Usage()
	}
	if leg > 1 {
		e.Retryable = false
	}
	return e
}

func emit(send sdk.EventSender, events func() ([]llm.Event, error)) error {
	out, err := events()
	for _, ev := range out {
		if sendErr := send.Send(ev); sendErr != nil {
			return sendErr
		}
	}
	return err
}

func withContinuation(body []byte, token string) ([]byte, error) {
	var env map[string]json.RawMessage
	if err := json.Unmarshal(body, &env); err != nil {
		return nil, err
	}
	inner, ok := object(env["request"])
	if !ok {
		return nil, &llm.Error{Code: llm.CodeInvalidRequest, Message: "the request envelope has no request object", Scope: llm.ScopeRequest}
	}
	inner["continuationToken"], _ = json.Marshal(token)
	env["request"], _ = json.Marshal(inner)
	return json.Marshal(env)
}

func sleep(ctx context.Context, wait time.Duration) error {
	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
