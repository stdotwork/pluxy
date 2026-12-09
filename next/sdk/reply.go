package sdk

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"github.com/stdotwork/pluxy/next/bounded"
	"github.com/stdotwork/pluxy/next/llm"
)

// ReadReply reads the whole body of an upstream's reply to a call (a model call, a token count, an
// endpoint call), up to llm.MaxNonStreamedReplyBytes, into one buffer of the reply's Content-Length
// when it has one. A larger body, or a Content-Length that says so, is an *llm.Error scoped to the
// request; a read that fails after ctx ended returns ctx's error, and any other failure an
// endpoint-scoped *llm.Error.
func ReadReply(ctx context.Context, resp *http.Response) ([]byte, error) {
	if resp.ContentLength > llm.MaxNonStreamedReplyBytes {
		return nil, replyTooLarge()
	}
	raw, err := bounded.ReadAllSized(resp.Body, resp.ContentLength, llm.MaxNonStreamedReplyBytes)
	switch {
	case err == nil:
		return raw, nil
	case errors.Is(err, bounded.ErrTooLarge):
		return nil, replyTooLarge()
	case ctx.Err() != nil:
		return nil, ctx.Err()
	}
	return nil, &llm.Error{Code: llm.CodeUpstream, Message: "reading upstream response: " + err.Error(), Scope: llm.ScopeEndpoint}
}

func replyTooLarge() *llm.Error {
	return &llm.Error{Code: llm.CodeUpstream, Scope: llm.ScopeRequest,
		Message: fmt.Sprintf("the upstream reply is larger than %d MiB, the most pluxy reads of a reply it does not stream", llm.MaxNonStreamedReplyBytes>>20)}
}
