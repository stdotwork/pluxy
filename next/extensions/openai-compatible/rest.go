package main

import (
	"context"
	"io"
	"net/http"

	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/openaiapi"
	"github.com/stdotwork/pluxy/next/protocol/nativeonly"
	"github.com/stdotwork/pluxy/next/sdk"
)

func openAIREST(ctx context.Context, call sdk.Call, out *sdk.Stream) error {
	return openAIRESTTo(ctx, call, out, out.BodyWriter())
}

func openAIRESTTo(ctx context.Context, call sdk.Call, out bodySender, bw io.WriteCloser) error {
	in, err := openaiapi.ParseREST(call)
	if err != nil {
		return err
	}
	return sendREST(ctx, call, in, out, bw)
}

func sendREST(ctx context.Context, call sdk.Call, in llm.OpenAIREST, out bodySender, bw io.WriteCloser) error {
	s, wire, key, err := account(call)
	if err != nil {
		return err
	}
	if err := requireOpenAIWire(wire, "OpenAI's files, uploads, batches, stored responses or videos"); err != nil {
		return err
	}
	if openaiapi.CreatesResponse(in) && wire.format != llm.FormatOpenAIResponses {
		return &llm.Error{Code: llm.CodeUnsupported, Scope: llm.ScopeCredential, Retryable: true,
			Message: "this account's upstream speaks " + formatNames[wire.format] + ", which does not serve background responses"}
	}
	return upstreamFor(s, wire, key, wire.format).REST(ctx, call, in, out, bw)
}

func storedFileNotHere(err error, req llm.Request) error {
	previous := ""
	if n := req.Native; n != nil {
		switch n.Format {
		case llm.FormatOpenAIResponses, llm.FormatOpenAIResponsesCompact, llm.FormatOpenAIResponsesInputTokens:
			previous = openaiapi.PreviousResponseID(n.Body)
		}
		if len(req.Items) == 0 && needsFileIDCheck(err) {
			_ = nativeonly.Parse(&req)
		}
	}
	return openaiapi.StoredNotHere(err, requestFileIDs(req), previous)
}

func needsFileIDCheck(err error) bool {
	e, ok := err.(*llm.Error)
	return ok && (e.Status == http.StatusBadRequest || e.Status == http.StatusNotFound) && !(e.Code == llm.CodeNotFound && e.Retryable)
}

func requestFileIDs(req llm.Request) []string {
	var ids []string
	for _, it := range req.Items {
		for _, p := range it.Content {
			if p.FileID != "" {
				ids = append(ids, p.FileID)
			}
		}
	}
	return ids
}
