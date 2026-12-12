package route

import (
	"fmt"
	"slices"
	"strings"

	"github.com/stdotwork/pluxy/next/llm"
)

func (r *Router) inputModalities(a *Account, upstream string) []string {
	if len(a.Models) > 0 {
		return nil
	}
	model, _ := llm.SplitThinkingSuffix(upstream)
	r.lists.mu.Lock()
	defer r.lists.mu.Unlock()
	e := r.lists.entries[a.ID]
	if e == nil || e.list == nil {
		return nil
	}
	for _, m := range e.list.Models {
		if m.ID == model {
			return m.InputModalities
		}
	}
	return nil
}

func takesNoImages(modalities []string) bool {
	return len(modalities) > 0 && !slices.ContainsFunc(modalities, func(m string) bool { return strings.EqualFold(m, "image") })
}

func withoutImages(req llm.Request, model string) (llm.Request, []llm.Loss) {
	detail := fmt.Sprintf("model %s takes no image input (its input_modalities do not list image)", model)
	placeholder := fmt.Sprintf("[image omitted: model %s takes no image input]", model)
	var losses []llm.Loss
	var items []llm.Item
	for i, it := range req.Items {
		if !slices.ContainsFunc(it.Content, func(p llm.Part) bool { return p.Type == llm.PartImage }) {
			continue
		}
		if items == nil {
			items = slices.Clone(req.Items)
		}
		path := fmt.Sprintf("items[%d]", i)
		if it.Origin != nil && it.Origin.Path != "" {
			path = it.Origin.Path
		}
		kept := make([]llm.Part, 0, len(it.Content))
		for k, p := range it.Content {
			if p.Type != llm.PartImage {
				kept = append(kept, p)
				continue
			}
			pp := fmt.Sprintf("%s.content[%d]", path, k)
			if p.Origin != nil && p.Origin.Path != "" {
				pp = p.Origin.Path
			}
			losses = llm.AddLoss(losses, llm.Loss{Kind: llm.LossDropped, Path: pp, Detail: detail})
		}
		switch {
		case it.Type == llm.ItemTypeToolResult && it.Output == "" && len(kept) == 0:
			items[i].Output = placeholder
		case it.Type == llm.ItemTypeMessage && len(kept) == 0:
			kept = append(kept, llm.Part{Type: llm.PartText, Text: placeholder})
		}
		items[i].Content = kept
	}
	if items == nil {
		return req, nil
	}
	req.Items = items
	req.Native = nil
	return req, losses
}

func refuseImages(model string, losses []llm.Loss) *llm.Error {
	paths := make([]string, 0, len(losses))
	for _, l := range losses {
		paths = append(paths, l.Path)
	}
	return &llm.Error{Code: llm.CodeUnsupported, Scope: llm.ScopeModel, Retryable: true, Dropped: paths,
		Message: fmt.Sprintf("model %s takes no image input: %s", model, strings.Join(paths, ", "))}
}

func withLosses(ev llm.Event, lost []llm.Loss) llm.Event {
	if len(lost) == 0 || ev.Type != llm.EventResponseStart {
		return ev
	}
	var info llm.ResponseInfo
	if ev.Response != nil {
		info = *ev.Response
	}
	var t llm.Translation
	if info.Translation != nil {
		t = *info.Translation
		t.Losses = slices.Clone(t.Losses)
	}
	for _, l := range lost {
		t.Losses = llm.AddLoss(t.Losses, l)
	}
	info.Translation = &t
	ev.Response = &info
	return ev
}
