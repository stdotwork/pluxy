package main

import (
	"context"
	"fmt"
	"net/http"

	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/openaiapi"
	"github.com/stdotwork/pluxy/next/sdk"
)

func endpointCall(ctx context.Context, call sdk.Call, out *sdk.Stream) error {
	format := ""
	if call.Request.Native != nil {
		format = call.Request.Native.Format
	}
	switch format {
	case llm.FormatOpenAIResponsesCompact:
		return compact(ctx, call, out)
	case llm.FormatOpenAIResponsesInputTokens:
		return inputTokens(ctx, call, out)
	case llm.FormatOpenAIEmbeddings:
		return embeddings(ctx, call, out)
	case llm.FormatGeminiEmbedContent, llm.FormatGeminiBatchEmbedContents:
		return geminiEmbeddings(ctx, call, out, format)
	case llm.FormatOpenAIImagesGenerations, llm.FormatOpenAIImagesEdits:
		return images(ctx, call, out)
	case llm.FormatOpenAIAudioSpeech, llm.FormatOpenAIAudioTranscriptions, llm.FormatOpenAIAudioTranslations:
		return audio(ctx, call, out)
	case llm.FormatOpenAIREST:
		return openAIREST(ctx, call, out)
	case llm.FormatXAIVideosRetrieve, llm.FormatXAIVideosEdits, llm.FormatXAIVideosExtensions:
		return videos(ctx, call, out)
	default:
		return &llm.Error{Code: llm.CodeUnsupported, Scope: llm.ScopeCredential, Retryable: true,
			Message: fmt.Sprintf("the OpenAI-compatible extension does not serve %q", format)}
	}
}

func requireOpenAIWire(wire wireInfo, endpoint string) error {
	switch wire.format {
	case llm.FormatOpenAIChat, llm.FormatOpenAIResponses:
		return nil
	default:
		return &llm.Error{
			Code:      llm.CodeUnsupported,
			Scope:     llm.ScopeCredential,
			Retryable: true,
			Message:   "this account's upstream speaks " + formatNames[wire.format] + ", which does not serve " + endpoint,
		}
	}
}

func embeddings(ctx context.Context, call sdk.Call, out *sdk.Stream) error {
	return embeddingsTo(ctx, call, streamOut{Stream: out})
}

func embeddingsTo(ctx context.Context, call sdk.Call, out bodyOut) error {
	s, wire, key, err := account(call)
	if err != nil {
		return err
	}
	if err := requireOpenAIWire(wire, "embeddings"); err != nil {
		return err
	}
	chat := wireInfo{format: llm.FormatOpenAIChat}
	return upstreamFor(s, chat, key, chat.format).Embeddings(ctx, call, out)
}

func upstreamFor(s settings, wire wireInfo, key, errorFormat string) openaiapi.Upstream {
	return openaiapi.Upstream{
		BaseURL: s.BaseURL,
		Client:  client,
		SetKey:  func(req *http.Request, native *llm.Native) { setKey(req, wire, key, native) },
		ReplyError: func(resp *http.Response, model string) *llm.Error {
			return replyError(resp, model, errorFormat)
		},
	}
}
