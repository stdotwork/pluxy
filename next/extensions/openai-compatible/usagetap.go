package main

import (
	"bytes"
	"encoding/json"
	"io"
	"math"

	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
	"github.com/stdotwork/pluxy/next/sdk"
)

var maxUsageBody = protocol.MaxFrame

const maxUsageRaw = 64 << 10

type bodyOut interface {
	bodySender
	BodyWriter() io.WriteCloser
}

type streamOut struct{ *sdk.Stream }

func (s streamOut) BodyWriter() io.WriteCloser { return s.Stream.BodyWriter() }

type usageTap struct {
	sse     bool
	limit   int
	buf     []byte
	skip    bool
	afterCR bool
	tooBig  bool
	usage   json.RawMessage
}

func newUsageTap(sse bool) *usageTap {
	return &usageTap{sse: sse, limit: maxUsageBody}
}

func (t *usageTap) Write(p []byte) (int, error) {
	n := len(p)
	if !t.sse {
		if t.tooBig {
			return n, nil
		}
		if len(t.buf)+len(p) > t.limit {
			t.tooBig, t.buf = true, nil
			return n, nil
		}
		t.buf = append(t.buf, p...)
		return n, nil
	}
	for len(p) > 0 {
		if t.afterCR {
			t.afterCR = false
			if p[0] == '\n' {
				p = p[1:]
				continue
			}
		}
		i := bytes.IndexAny(p, "\r\n")
		if i < 0 {
			t.hold(p)
			break
		}
		t.hold(p[:i])
		t.endLine()
		t.afterCR = p[i] == '\r'
		p = p[i+1:]
	}
	return n, nil
}

func (t *usageTap) hold(p []byte) {
	if t.skip {
		return
	}
	if len(t.buf)+len(p) > t.limit {
		t.skip, t.buf = true, nil
		return
	}
	t.buf = append(t.buf, p...)
}

func (t *usageTap) endLine() {
	if !t.skip && bytes.HasPrefix(t.buf, []byte("data:")) && bytes.Contains(t.buf, []byte(`"usage"`)) {
		if raw := usageField(bytes.TrimSpace(t.buf[len("data:"):])); raw != nil {
			t.usage = raw
		}
	}
	t.buf, t.skip = t.buf[:0], false
}

func (t *usageTap) Usage() *llm.Usage {
	raw := t.usage
	if !t.sse {
		if t.tooBig {
			return nil
		}
		raw = usageField(t.buf)
	} else if len(t.buf) > 0 && !t.skip {
		t.endLine()
		raw = t.usage
	}
	return endpointUsage(raw)
}

func usageField(body []byte) json.RawMessage {
	var v struct {
		Usage json.RawMessage `json:"usage"`
	}
	if json.Unmarshal(body, &v) != nil {
		return nil
	}
	return v.Usage
}

func endpointUsage(raw json.RawMessage) *llm.Usage {
	if len(raw) == 0 {
		return nil
	}
	var u struct {
		PromptTokens *int64 `json:"prompt_tokens"`
		InputTokens  *int64 `json:"input_tokens"`
		OutputTokens *int64 `json:"output_tokens"`
	}
	if json.Unmarshal(raw, &u) != nil {
		return nil
	}
	input := u.InputTokens
	if input == nil {
		input = u.PromptTokens
	}
	if input == nil && u.OutputTokens == nil {
		return nil
	}
	if input != nil && *input < 0 || u.OutputTokens != nil && *u.OutputTokens < 0 {
		return nil
	}
	if input != nil && u.OutputTokens != nil && *input > math.MaxInt64-*u.OutputTokens {
		return nil
	}
	usage := &llm.Usage{InputTokens: input, OutputTokens: u.OutputTokens}
	if len(raw) <= maxUsageRaw {
		usage.Raw = raw
	}
	return usage
}

func relayWithUsage(dst io.Writer, src io.Reader, sse bool) (*llm.Usage, error) {
	tap := newUsageTap(sse)
	_, err := io.Copy(io.MultiWriter(dst, tap), src)
	if err != nil {
		return nil, err
	}
	return tap.Usage(), nil
}
