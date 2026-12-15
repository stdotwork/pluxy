package main

import (
	"context"

	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/sdk"
)

func audio(ctx context.Context, call sdk.Call, out *sdk.Stream) error {
	return audioTo(ctx, call, streamOut{Stream: out})
}

func audioTo(ctx context.Context, call sdk.Call, out bodyOut) error {
	if call.Request.Native == nil {
		return &llm.Error{Code: llm.CodeInvalidRequest, Message: "the request has no endpoint body", Scope: llm.ScopeRequest}
	}
	s, wire, key, err := account(call)
	if err != nil {
		return err
	}
	return upstreamFor(s, wire, key, "").Audio(ctx, call, out)
}
