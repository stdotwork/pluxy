package main

import (
	"github.com/stdotwork/pluxy/sdk"
	"github.com/stdotwork/pluxy/sdk/format/anthropicmessages"
	"github.com/stdotwork/pluxy/sdk/format/openairesponses"
	"github.com/stdotwork/pluxy/sdk/llm"
)

type reporting struct {
	*sdk.Stream
	tr      *llm.Translation
	headers map[string]string
	names   map[string]string
	account string
	calls   *openairesponses.CustomCallCheck
	native  bool
}

const schemaFailed = "schema_enforcement_failed"

func schemaFailure(usage *llm.Usage) *llm.Error {
	return &llm.Error{Code: llm.CodeUpstream, Scope: llm.ScopeRequest, ProviderCode: schemaFailed, Usage: usage,
		Message: "Claude could not make this reply match the JSON schema you asked for, so it is not safe to use (" + schemaFailed + "). Send the request again; if it keeps failing, simplify the schema"}
}

func (r *reporting) Send(ev llm.Event) error {
	if ev.Type == llm.EventResponseStart && ev.Response != nil {
		info := *ev.Response
		info.Translation = r.tr
		info.Headers = r.headers
		ev.Response = &info
	}
	if ev.Type == llm.EventItemStart && ev.Item != nil && ev.Item.Kind == llm.ItemToolCall {
		if name, ok := r.names[ev.Item.Name]; ok {
			item := *ev.Item
			item.Name = name
			ev.Item = &item
		}
	}
	if !r.native && ev.Type == llm.EventFinish && ev.Finish != nil && ev.Finish.RawReason == schemaFailed {
		return schemaFailure(ev.Usage)
	}
	if err := r.calls.Check(ev); err != nil {
		return err
	}
	rememberSearchResults(ev.Raw, r.account)
	return r.Stream.Send(ev)
}

func replyNames(req llm.Request, tr *llm.Translation) map[string]string {
	if tr.Passthrough {
		return nil
	}
	back := map[string]string{}
	for from, to := range anthropicmessages.ToolNames(req) {
		back[to] = from
	}
	return back
}
