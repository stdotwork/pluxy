package sdk

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/stdotwork/pluxy/internal/jsonscan"
	"github.com/stdotwork/pluxy/sdk/format/sse"
	"github.com/stdotwork/pluxy/sdk/llm"
)

// EventSender is where RelayStream writes the events it decodes: a *Stream, or a wrapper of one.
type EventSender interface {
	Send(llm.Event) error
}

// StreamDecoder turns an upstream's SSE data frames into events. Every decoder in the format
// packages is one. A decoder that also has Losses() []llm.Loss reports them through ReportLosses.
type StreamDecoder interface {
	Decode(data []byte) ([]llm.Event, error)
	Close() ([]llm.Event, error)
	Usage() *llm.Usage
}

// RelayOption changes what RelayStream does.
type RelayOption func(*relayConfig)

type relayConfig struct {
	losses      bool
	bodyReaches bool
	failure     func(status int, body []byte) *llm.Error
}

var lossLog io.Writer = os.Stderr

// ReportLosses writes the decoder's reply losses to standard error when the stream ends, as
// llm.ReplyLosses filters them: bodyReaches says whether the original body reaches the client,
// which makes a loss of what the format dropped harmless.
func ReportLosses(bodyReaches bool) RelayOption {
	return func(c *relayConfig) { c.losses, c.bodyReaches = true, bodyReaches }
}

// StreamFailures makes RelayStream end the stream with an error when a frame is an OpenAI
// Responses "error" event (an Anthropic one too), a "response.failed" event that carries an error,
// or a frame with no "type" whose "error" is an object (the error frame of Gemini, Cloud Code and
// OpenAI Chat Completions), before the decoder sees it. The error is StatusError's, built with opts
// from the failure's status and its body, as StreamFailuresAs says.
func StreamFailures(opts StatusOptions) RelayOption {
	return StreamFailuresAs(func(status int, body []byte) *llm.Error {
		return StatusError(status, http.Header{}, body, opts)
	})
}

// StreamFailuresAs does what StreamFailures does, with the error build makes from the failure's
// status and body, so an extension classifies a failure in a stream as it does the same status in
// an HTTP reply. The status is the error's "code" when it is a number or a string of digits from
// 400 to 599, else the status its code, type or status names (Anthropic's error types such as
// overloaded_error, 529, and OpenAI's codes such as rate_limit_exceeded, 429), else 400 when its
// message says the prompt is over the model's context window, else 502. The error carries the
// decoder's usage when it has none.
//
// With either option RelayStream holds the events that come before the reply's first content (those
// StartOfReply accepts) for at most 5 seconds, 48 events or 1 MiB, so a failure the
// upstream sends right after opening its stream is the first thing the extension sends. Such a
// failure keeps the Retryable that build gave it; once any event was sent it is not retryable,
// because a retry on another account would repeat what the client already has.
func StreamFailuresAs(build func(status int, body []byte) *llm.Error) RelayOption {
	return func(c *relayConfig) { c.failure = build }
}

// StreamReadError keeps the usage seen before a stream broke. A provider sending
// only heartbeats has received the request, so its timeout is never retryable.
func StreamReadError(err error, usage *llm.Usage) *llm.Error {
	var te *timeoutError
	if errors.As(err, &te) && te.kind == timeoutProgress {
		return &llm.Error{Code: llm.CodeExtensionTimeout, Status: http.StatusGatewayTimeout, Scope: llm.ScopeRequest, Message: te.Error(), Usage: usage}
	}
	return &llm.Error{Code: llm.CodeUpstream, Message: "upstream stream broke: " + err.Error(), Scope: llm.ScopeEndpoint, Usage: usage}
}

// RelayStream reads body as SSE and sends the events dec decodes from it to send, until a
// terminal event, the end of the body, or an error. It returns:
//   - nil after a terminal event, or when the body ended and dec accepted that;
//   - ctx's error when the body broke because ctx ended;
//   - StreamReadError with the decoder's usage when the body broke otherwise;
//   - the error dec returns for a frame, marked with llm.MarkContextOverflow when it is the
//     upstream refusing a prompt too long for the model, or the error dec returns at the end of
//     the body;
//   - an error from send, as it is.
//
// After it sent a terminal event it reads a body that is an io.Closer on to its end, so an
// HTTP/1.1 connection can serve the next request: at most 64 KiB and 100 milliseconds, after which
// it closes the body. Such a body's Close must be safe to call during a Read and make that Read
// return, as an http.Response's body does: RelayStream waits for the Read.
func RelayStream(ctx context.Context, body io.Reader, send EventSender, dec StreamDecoder, opts ...RelayOption) error {
	var cfg relayConfig
	for _, opt := range opts {
		opt(&cfg)
	}
	if cfg.losses {
		defer reportLosses(dec, cfg.bodyReaches)
	}
	if cfg.failure == nil {
		return relayFrames(ctx, body, send, dec, nil)
	}
	h := holdStart(send)
	return h.end(relayFrames(ctx, body, h, dec, cfg.failure))
}

func relayFrames(ctx context.Context, body io.Reader, send EventSender, dec StreamDecoder, failure func(int, []byte) *llm.Error) error {
	r := sse.NewReader(body)
	for {
		e, err := r.Next()
		eof := err == io.EOF
		var events []llm.Event
		switch {
		case eof:
			events, err = dec.Close()
			if err != nil {
				return err
			}
		case err != nil:
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return StreamReadError(err, dec.Usage())
		default:
			data := []byte(e.Data)
			if failure != nil {
				if status, raw := streamFailure(data); raw != nil {
					fe := failure(status, raw)
					if fe.Usage == nil {
						fe.Usage = dec.Usage()
					}
					return streamFailed{fe}
				}
			}
			events, err = dec.Decode(data)
			if err != nil {
				return llm.MarkContextOverflow(err)
			}
		}
		for _, ev := range events {
			if err := send.Send(ev); err != nil {
				return err
			}
			if ev.Terminal() {
				if !eof {
					readToEnd(body)
				}
				return nil
			}
		}
		if eof {
			return nil
		}
	}
}

const (
	afterEndBytes = 64 << 10
	afterEndWait  = 100 * time.Millisecond
)

func readToEnd(body io.Reader) {
	c, ok := body.(io.Closer)
	if !ok {
		return
	}
	late := time.AfterFunc(afterEndWait, func() { _ = c.Close() })
	defer late.Stop()
	_, _ = io.CopyN(io.Discard, body, afterEndBytes)
}

type streamFailed struct{ e *llm.Error }

func (f streamFailed) Error() string { return f.e.Error() }

var startOnlyTypes = map[string]bool{
	"ping":                 true,
	"response.in_progress": true,
	"response.queued":      true,
	"response.metadata":    true,
	"codex.rate_limits":    true,
}

// StartOfReply reports whether ev only opens a reply or keeps it alive: a response start, or a
// native event whose upstream type carries nothing of the answer (Anthropic's ping, and the
// Responses events response.in_progress, response.queued, response.metadata and
// codex.rate_limits). Any other event, a native one for a server tool among them, is content.
func StartOfReply(ev llm.Event) bool {
	switch ev.Type {
	case llm.EventResponseStart:
		return true
	case llm.EventNative:
		var head struct {
			Type string `json:"type"`
		}
		return json.Unmarshal(ev.Raw, &head) == nil && startOnlyTypes[head.Type]
	}
	return false
}

var (
	startHeldFor    = 5 * time.Second
	startHeldEvents = 48
	startHeldBytes  = 1 << 20
)

type startHold struct {
	out EventSender

	mu       sync.Mutex
	held     []llm.Event
	size     int
	released bool
	sent     bool
	err      error
	timer    *time.Timer
}

func holdStart(out EventSender) *startHold {
	h := &startHold{out: out}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.timer = time.AfterFunc(startHeldFor, func() {
		h.mu.Lock()
		defer h.mu.Unlock()
		h.release()
	})
	return h
}

func (h *startHold) Send(ev llm.Event) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.released {
		if h.err != nil {
			return h.err
		}
		if err := h.out.Send(ev); err != nil {
			return err
		}
		h.sent = true
		return nil
	}
	h.held = append(h.held, ev)
	h.size += len(ev.Raw)
	if !StartOfReply(ev) || len(h.held) >= startHeldEvents || h.size >= startHeldBytes {
		return h.release()
	}
	return nil
}

func (h *startHold) release() error {
	if h.released {
		return h.err
	}
	h.released = true
	h.timer.Stop()
	held := h.held
	h.held = nil
	for _, ev := range held {
		if h.err = h.out.Send(ev); h.err != nil {
			return h.err
		}
		h.sent = true
	}
	return nil
}

func (h *startHold) end(err error) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	var failed streamFailed
	if errors.As(err, &failed) {
		err = failed.e
		if h.sent {
			failed.e.Retryable = false
		}
	}
	if err != nil && !h.sent {
		h.released = true
		h.timer.Stop()
		h.held = nil
		return err
	}
	if ferr := h.release(); ferr != nil {
		return ferr
	}
	return err
}

func reportLosses(dec StreamDecoder, bodyReaches bool) {
	lr, ok := dec.(interface{ Losses() []llm.Loss })
	if !ok {
		return
	}
	for _, l := range llm.ReplyLosses(lr.Losses(), bodyReaches) {
		fmt.Fprintf(lossLog, "reply loss: %s %s (%s)\n", l.Kind, l.Path, l.Detail)
	}
}

func streamFailure(data []byte) (status int, body []byte) {
	if !mayBeFailure(data) {
		return 0, nil
	}
	return parsedFailure(data)
}

func parsedFailure(data []byte) (status int, body []byte) {
	var head struct {
		Type  string          `json:"type"`
		Error json.RawMessage `json:"error"`
		Resp  struct {
			Error json.RawMessage `json:"error"`
		} `json:"response"`
	}
	if json.Unmarshal(data, &head) != nil {
		return 0, nil
	}
	switch {
	case head.Type == "error":
		body = data
	case head.Type == "response.failed" && len(head.Resp.Error) > 0 && string(head.Resp.Error) != "null":
		body, _ = json.Marshal(map[string]json.RawMessage{"error": head.Resp.Error})
	case head.Type == "" && bytes.HasPrefix(bytes.TrimSpace(head.Error), []byte("{")):
		body = data
	default:
		return 0, nil
	}
	return failureStatus(body), body
}

func mayBeFailure(data []byte) bool {
	var space [16]jsonscan.Member
	members, ok := jsonscan.AppendObject(space[:0], data)
	if !ok {
		return true
	}
	typ, known := jsonscan.FieldValue(members, "type")
	if !known {
		return true
	}
	if typ == nil {
		errValue, known := jsonscan.FieldValue(members, "error")
		return !known || errValue != nil
	}
	switch string(typ) {
	case `""`, `"error"`, `"response.failed"`:
		return true
	}
	return !jsonscan.IsPlainString(typ)
}

func failureStatus(body []byte) int {
	b := ReadStatusBody(body)
	if n := numericStatus(b.Code); n != 0 {
		return n
	}
	if n := numericStatus(frameStatus(body)); n != 0 {
		return n
	}
	names := []string{b.Code, b.Type, b.Status}
	for _, name := range names {
		if n, ok := llm.ErrorNamed(name); ok {
			return n.Status
		}
	}
	for _, name := range names {
		if llm.ErrorNamedInvalid(name) {
			return http.StatusBadRequest
		}
	}
	overflow := &llm.Error{Code: llm.CodeUpstream, Message: b.Message}
	if llm.MarkContextOverflow(overflow); overflow.ProviderCode == llm.ProviderContextLengthExceeded {
		return http.StatusBadRequest
	}
	return http.StatusBadGateway
}

func numericStatus(s string) int {
	if n, err := strconv.Atoi(strings.TrimSpace(s)); err == nil && n >= 400 && n <= 599 {
		return n
	}
	return 0
}

func frameStatus(body []byte) string {
	var f struct {
		Status json.RawMessage `json:"status"`
		Error  struct {
			Status json.RawMessage `json:"status"`
		} `json:"error"`
	}
	if json.Unmarshal(body, &f) != nil {
		return ""
	}
	for _, raw := range []json.RawMessage{f.Status, f.Error.Status} {
		var n json.Number
		if json.Unmarshal(raw, &n) == nil {
			return n.String()
		}
	}
	return ""
}
