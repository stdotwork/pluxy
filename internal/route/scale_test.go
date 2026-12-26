package route

import (
	"context"
	"fmt"
	"testing"

	"github.com/stdotwork/pluxy/sdk/llm"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

func largePool(b *testing.B, accounts, models int) *Router {
	list := &protocol.ModelList{From: protocol.ModelListFromAccount}
	for i := range models {
		list.Models = append(list.Models, protocol.Model{ID: fmt.Sprintf("vendor/model-%04d", i)})
	}
	var ids []string
	for i := range accounts {
		ids = append(ids, fmt.Sprintf("a%02d", i))
	}
	attempt := func(context.Context, string, protocol.Account, llm.Request) Stream { return &fakeStream{events: ok()} }
	r, err := New(Config{}, accts(ids...), attempt, nil)
	if err != nil {
		b.Fatal(err)
	}
	r.UseCatalog(func(context.Context, Account, *protocol.Credential) (*protocol.ModelList, *llm.Error) {
		return list, nil
	})
	r.ServedModels(b.Context())
	return r
}

func BenchmarkRequestAcrossALargePool(b *testing.B) {
	r := largePool(b, 50, 300)
	b.ReportAllocs()
	for b.Loop() {
		s := r.Generate(b.Context(), Request{LLM: llm.Request{Model: "vendor/model-0150"}})
		for ev := s.Next(); ev.Type != llm.EventFinish; ev = s.Next() {
			if ev.Type == llm.EventError {
				b.Fatal(ev.Error)
			}
		}
		s.Close()
	}
}

func BenchmarkServedModelsOfALargePool(b *testing.B) {
	r := largePool(b, 10, 300)
	b.ReportAllocs()
	for b.Loop() {
		r.ServedModels(b.Context())
	}
}
