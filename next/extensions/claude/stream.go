package main

import (
	"github.com/stdotwork/pluxy/next/format/anthropicmessages"
	"github.com/stdotwork/pluxy/next/format/openairesponses"
	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/sdk"
)

type reporting struct {
	*sdk.Stream
	tr      *llm.Translation
	headers map[string]string
	names   map[string]string
	account string
	calls   *openairesponses.CustomCallCheck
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
