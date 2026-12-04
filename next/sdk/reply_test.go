package sdk

import (
	"context"
	"errors"
	"io"
	"testing"
	"testing/iotest"

	"github.com/stdotwork/pluxy/next/llm"
)

type zeros struct{}

func (zeros) Read(p []byte) (int, error) {
	clear(p)
	return len(p), nil
}

func TestReadReplyUpToTheNonStreamedLimit(t *testing.T) {
	for _, size := range []int{3, llm.MaxNonStreamedReplyBytes} {
		raw, err := ReadReply(context.Background(), io.LimitReader(zeros{}, int64(size)))
		if err != nil || len(raw) != size {
			t.Errorf("a %d-byte reply: %d bytes, %v", size, len(raw), err)
		}
	}
	raw, err := ReadReply(context.Background(), io.LimitReader(zeros{}, llm.MaxNonStreamedReplyBytes+1))
	var e *llm.Error
	if raw != nil || !errors.As(err, &e) {
		t.Fatalf("a reply over the limit: %d bytes, %v", len(raw), err)
	}
	want := llm.Error{Code: llm.CodeUpstream, Scope: llm.ScopeRequest,
		Message: `the upstream reply is larger than 128 MiB, the limit for a non-streamed response; send the request with "stream": true`}
	if e.Code != want.Code || e.Scope != want.Scope || e.Retryable || e.Message != want.Message {
		t.Errorf("a reply over the limit: %+v, want %+v", e, want)
	}
}

func TestReadReplyReportsAFailedRead(t *testing.T) {
	broken := iotest.ErrReader(errors.New("boom"))
	_, err := ReadReply(context.Background(), broken)
	var e *llm.Error
	if !errors.As(err, &e) || e.Code != llm.CodeUpstream || e.Scope != llm.ScopeEndpoint || e.Message != "reading upstream response: boom" {
		t.Errorf("a failed read: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := ReadReply(ctx, broken); err != context.Canceled {
		t.Errorf("a failed read after the context ended: %v, want context.Canceled", err)
	}
}
