package sdk

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/stdotwork/pluxy/next/llm"
)

type zeros struct{}

func (zeros) Read(p []byte) (int, error) {
	clear(p)
	return len(p), nil
}

func reply(body io.Reader, length int64) *http.Response {
	return &http.Response{Body: io.NopCloser(body), ContentLength: length}
}

func TestReadReplyUpToTheNonStreamedLimit(t *testing.T) {
	for _, size := range []int64{3, llm.MaxNonStreamedReplyBytes} {
		for _, length := range []int64{-1, size} {
			raw, err := ReadReply(context.Background(), reply(io.LimitReader(zeros{}, size), length))
			if err != nil || int64(len(raw)) != size {
				t.Errorf("a %d-byte reply with Content-Length %d: %d bytes, %v", size, length, len(raw), err)
			}
		}
	}
	want := llm.Error{Code: llm.CodeUpstream, Scope: llm.ScopeRequest,
		Message: "the upstream reply is larger than 128 MiB, the most pluxy reads of a reply it does not stream"}
	for _, length := range []int64{-1, llm.MaxNonStreamedReplyBytes + 1} {
		raw, err := ReadReply(context.Background(), reply(io.LimitReader(zeros{}, llm.MaxNonStreamedReplyBytes+1), length))
		var e *llm.Error
		if raw != nil || !errors.As(err, &e) {
			t.Fatalf("a reply over the limit with Content-Length %d: %d bytes, %v", length, len(raw), err)
		}
		if e.Code != want.Code || e.Scope != want.Scope || e.Retryable || e.Message != want.Message {
			t.Errorf("a reply over the limit with Content-Length %d: %+v, want %+v", length, e, want)
		}
	}
}

func TestReadReplyRefusesALongerContentLengthUnread(t *testing.T) {
	unread := iotest.ErrReader(errors.New("the body was read"))
	_, err := ReadReply(context.Background(), reply(unread, llm.MaxNonStreamedReplyBytes+1))
	var e *llm.Error
	if !errors.As(err, &e) || e.Scope != llm.ScopeRequest || !strings.Contains(e.Message, "larger than 128 MiB") {
		t.Errorf("a Content-Length over the limit: %v", err)
	}
}

func TestReadReplyReportsAFailedRead(t *testing.T) {
	broken := iotest.ErrReader(errors.New("boom"))
	_, err := ReadReply(context.Background(), reply(broken, -1))
	var e *llm.Error
	if !errors.As(err, &e) || e.Code != llm.CodeUpstream || e.Scope != llm.ScopeEndpoint || e.Message != "reading upstream response: boom" {
		t.Errorf("a failed read: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := ReadReply(ctx, reply(broken, 5)); err != context.Canceled {
		t.Errorf("a failed read after the context ended: %v, want context.Canceled", err)
	}
}
