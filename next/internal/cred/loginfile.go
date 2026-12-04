package cred

import (
	"context"
	"fmt"
	"slices"

	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
)

type FileReader interface {
	LoginFile(ctx context.Context, existing *protocol.Account, login protocol.Login) (*protocol.FileAccount, *llm.Error)
}

type FileMethod struct {
	Extension string
	Method    protocol.LoginMethod
}

func (m *Manager) FileMethods(importName string) []FileMethod {
	var out []FileMethod
	for _, id := range slices.Sorted(slices.Values(m.provs.Running())) {
		p := m.provs.Provider(id)
		if p == nil {
			continue
		}
		info := p.Info()
		if !slices.Contains(info.Operations, protocol.OpLogin) || !slices.Contains(info.Operations, protocol.OpLoginFile) {
			continue
		}
		for _, lm := range info.LoginMethods {
			if lm.File != nil && lm.File.Import == importName && lm.File.Input != "" {
				out = append(out, FileMethod{Extension: info.ID, Method: lm})
			}
		}
	}
	return out
}

func (m *Manager) ReadLoginFile(ctx context.Context, f FileMethod, existing *Record, input map[string]string) (*protocol.FileAccount, *llm.Error) {
	r, ok := m.provs.Provider(f.Extension).(FileReader)
	if !ok {
		return nil, &llm.Error{Code: llm.CodeExtensionUnavailable, Message: fmt.Sprintf("extension %s does not run", f.Extension)}
	}
	var account *protocol.Account
	if existing != nil {
		account = &protocol.Account{ID: existing.ID, Settings: existing.Account.Settings, Credential: &protocol.Credential{Kind: existing.Credential.Kind}}
	}
	return r.LoginFile(ctx, account, protocol.Login{Method: f.Method.Method, Input: input})
}
