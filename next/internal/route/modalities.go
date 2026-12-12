package route

import (
	"fmt"
	"slices"
	"strings"

	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
)

func (r *Router) inputModalities(a *Account, upstream string) []string {
	catalogue := r.catalogueFunc()
	var list *protocol.ModelList
	r.lists.mu.Lock()
	if e := r.lists.entries[a.ID]; e != nil {
		list = e.list
	}
	r.lists.mu.Unlock()
	m, _, _ := r.listedModel(catalogue, a, Name{Upstream: upstream}, list, upstream)
	return m.InputModalities
}

func takesNoImages(modalities []string) bool {
	return len(modalities) > 0 && !slices.Contains(modalities, "image")
}

func withoutImages(req llm.Request, model string) (llm.Request, []llm.Loss) {
	detail := fmt.Sprintf("model %s takes no image input (its input_modalities do not list image)", model)
	var losses []llm.Loss
	var items []llm.Item
	for i, it := range req.Items {
		at := slices.IndexFunc(it.Content, func(p llm.Part) bool { return p.Type == llm.PartImage })
		if at < 0 {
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
		items[i].Content = kept
	}
	if items == nil {
		return req, nil
	}
	req.Items = slices.DeleteFunc(items, func(it llm.Item) bool {
		return it.Type == llm.ItemTypeMessage && len(it.Content) == 0
	})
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
