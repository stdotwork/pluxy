package main

import (
	"context"
	"net/http"

	"github.com/stdotwork/pluxy/internal/openaiapi"
	"github.com/stdotwork/pluxy/sdk"
	"github.com/stdotwork/pluxy/sdk/llm"
)

var openAIAPIFormats = []string{llm.FormatOpenAIEmbeddings, llm.FormatOpenAIAudioSpeech, llm.FormatOpenAIAudioTranscriptions, llm.FormatOpenAIAudioTranslations, llm.FormatOpenAIREST}

func openAIAPI(ctx context.Context, call sdk.Call, out openaiapi.BodyOut) error {
	ctx, s, a, err := accountFor(ctx, call.Account)
	if err != nil {
		return err
	}
	if !a.byKey() {
		return &llm.Error{Code: llm.CodeUnsupported, Scope: llm.ScopeCredential, Retryable: true,
			Message: "a ChatGPT subscription does not serve " + call.Request.Native.Format + "; only an OpenAI API key does"}
	}
	up := openaiapi.Upstream{
		BaseURL: baseURL(s, a),
		Client:  client,
		SetKey: func(req *http.Request, native *llm.Native) {
			req.Header.Set("Authorization", "Bearer "+a.token)
			var sent map[string]string
			if native != nil {
				sent = native.Headers
			}
			setIdentity(req.Header, sent, s, a)
		},
		ReplyError: func(resp *http.Response, model string) *llm.Error {
			return endpointStatusError(resp, model, s.ModelLevelCooling)
		},
	}
	switch format := call.Request.Native.Format; format {
	case llm.FormatOpenAIEmbeddings:
		return up.Embeddings(ctx, call, out)
	case llm.FormatOpenAIREST:
		in, err := openaiapi.ParseREST(call)
		if err != nil {
			return err
		}
		return up.REST(ctx, call, in, out, out.BodyWriter())
	default:
		return up.Audio(ctx, call, out)
	}
}
