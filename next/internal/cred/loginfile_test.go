package cred

import (
	"context"
	"testing"

	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
)

type infoProvider struct{ info protocol.Info }

func (p infoProvider) Info() protocol.Info { return p.info }

func (p infoProvider) Login(context.Context, protocol.Account, protocol.Login) LoginCall {
	panic("not used")
}

func (p infoProvider) Refresh(context.Context, protocol.Account, string) (*protocol.Credential, *llm.Error) {
	panic("not used")
}

type infoProviders map[string]protocol.Info

func (ps infoProviders) Provider(id string) Provider {
	if info, ok := ps[id]; ok {
		return infoProvider{info}
	}
	return nil
}

func (ps infoProviders) Running() []string {
	var ids []string
	for id := range ps {
		ids = append(ids, id)
	}
	return ids
}

func fileProvider(id, importName string, ops ...string) protocol.Info {
	return protocol.Info{ID: id, Operations: ops, LoginMethods: []protocol.LoginMethod{
		{Method: "plain", Kind: protocol.LoginAPIKey},
		{Method: "file", Kind: protocol.LoginAPIKey, File: &protocol.LoginFile{Import: importName, Input: "file"}},
	}}
}

func TestFileMethodsListsEveryRunningClaimer(t *testing.T) {
	m := &Manager{provs: infoProviders{
		"b/one":     fileProvider("b/one", "vertex", protocol.OpLogin, protocol.OpLoginFile),
		"a/two":     fileProvider("a/two", "vertex", protocol.OpLogin, protocol.OpLoginFile),
		"c/other":   fileProvider("c/other", "other", protocol.OpLogin, protocol.OpLoginFile),
		"d/no-read": fileProvider("d/no-read", "vertex", protocol.OpLogin),
	}}
	got := m.FileMethods("vertex")
	if len(got) != 2 || got[0].Extension != "a/two" || got[1].Extension != "b/one" || got[0].Method.Method != "file" {
		t.Fatalf("FileMethods = %+v; want a/two and b/one, by their file method", got)
	}
	if got := m.FileMethods("none"); len(got) != 0 {
		t.Errorf("FileMethods(none) = %+v; want nothing", got)
	}
}
