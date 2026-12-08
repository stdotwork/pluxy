package sdk

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"

	"github.com/stdotwork/pluxy/next/format/sse"
	"github.com/stdotwork/pluxy/next/llm"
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
	failures    bool
	failureOpts StatusOptions
}

var lossLog io.Writer = os.Stderr

// ReportLosses writes the decoder's reply losses to standard error when the stream ends, as
// llm.ReplyLosses filters them: bodyReaches says whether the original body reaches the client,
// which makes a loss of what the format dropped harmless.
func ReportLosses(bodyReaches bool) RelayOption {
	return func(c *relayConfig) { c.losses, c.bodyReaches = true, bodyReaches }
}

// StreamFailures makes RelayStream end the stream with an error when a frame is an OpenAI
// Responses "error" event, a "response.failed" event that carries an error, or a frame with no
// "type" whose "error" is an object (the error frame of Gemini, Cloud Code and OpenAI Chat
// Completions), before the decoder sees it. The error is StatusError's, built with opts from the
// failure's status (the error's "code" when it is a number or a string of digits from 400 to 599,
// otherwise 502) and its body, with the decoder's usage when the error has none. It is not
// retryable once any event was sent to the client, because a retry on another account would
// repeat what the client already has.
func StreamFailures(opts StatusOptions) RelayOption {
	return func(c *relayConfig) { c.failures, c.failureOpts = true, opts }
}

// RelayStream reads body as SSE and sends the events dec decodes from it to send, until a
// terminal event, the end of the body, or an error. It returns:
//   - nil after a terminal event, or when the body ended and dec accepted that;
//   - ctx's error when the body broke because ctx ended;
//   - an upstream, endpoint-scoped error carrying dec's usage when the body broke otherwise;
//   - the error dec returns for a frame, marked with llm.MarkContextOverflow when it is the
//     upstream refusing a prompt too long for the model, or the error dec returns at the end of
//     the body;
//   - an error from send, as it is.
func RelayStream(ctx context.Context, body io.Reader, send EventSender, dec StreamDecoder, opts ...RelayOption) error {
	var cfg relayConfig
	for _, opt := range opts {
		opt(&cfg)
	}
	if cfg.losses {
		defer reportLosses(dec, cfg.bodyReaches)
	}
	r := sse.NewReader(body)
	sent := false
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
			return &llm.Error{Code: llm.CodeUpstream, Message: "upstream stream broke: " + err.Error(), Scope: llm.ScopeEndpoint, Usage: dec.Usage()}
		default:
			if cfg.failures {
				if status, failure := streamFailure([]byte(e.Data)); failure != nil {
					fe := StatusError(status, http.Header{}, failure, cfg.failureOpts)
					if fe.Usage == nil {
						fe.Usage = dec.Usage()
					}
					fe.Retryable = fe.Retryable && !sent
					return fe
				}
			}
			events, err = dec.Decode([]byte(e.Data))
			if err != nil {
				return llm.MarkContextOverflow(err)
			}
		}
		for _, ev := range events {
			if err := send.Send(ev); err != nil {
				return err
			}
			sent = true
			if ev.Terminal() {
				return nil
			}
		}
		if eof {
			return nil
		}
	}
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

func failureStatus(body []byte) int {
	var ev struct {
		Error struct {
			Code any `json:"code"`
		} `json:"error"`
	}
	_ = json.Unmarshal(body, &ev)
	switch c := ev.Error.Code.(type) {
	case float64:
		if c >= 400 && c <= 599 {
			return int(c)
		}
	case string:
		if n, err := strconv.Atoi(strings.TrimSpace(c)); err == nil && n >= 400 && n <= 599 {
			return n
		}
	}
	return http.StatusBadGateway
}
