package host

import (
	"context"
	"fmt"
	"slices"

	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
)

func ListsModels(info protocol.Info) bool {
	return info.ProtocolMinor >= 3 && slices.Contains(info.Operations, protocol.OpModels)
}

const CapabilitiesMinor = 24

const MaxListedModels = 10000

func (e *Extension) Models(ctx context.Context, account protocol.Account) (*protocol.ModelList, *llm.Error) {
	proxy, perr := e.outbound(&account, nil)
	if perr != nil {
		return nil, perr
	}
	redact := e.accountRedactor(account, proxy)
	ctx, cancel := e.limited(ctx, protocol.OpModels, account.ID)
	defer cancel()
	conn, lerr := e.dial(ctx)
	if lerr != nil {
		return nil, lerr
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	call := protocol.Call{Type: protocol.TypeCall, ID: e.nextID(), Op: protocol.OpModels, Account: &account}
	if err := protocol.WriteFrame(conn, call); err != nil {
		return nil, callError(ctx, e, redact, err)
	}
	var r protocol.Reply
	if err := protocol.ReadFrame(conn, &r); err != nil {
		return nil, callError(ctx, e, redact, err)
	}
	switch {
	case r.Type == protocol.TypeModelsResult && r.Models != nil:
		if len(r.Models.Models) > MaxListedModels {
			return nil, &llm.Error{Code: llm.CodeExtensionProtocol, Message: fmt.Sprintf("extension %s listed %d models, more than %d", e.manifest.ID, len(r.Models.Models), MaxListedModels)}
		}
		list := &protocol.ModelList{OwnedBy: redact.String(r.Models.OwnedBy), Models: make([]protocol.Model, 0, len(r.Models.Models))}
		if e.info.ProtocolMinor >= 18 {
			list.From = redact.String(r.Models.From)
		}
		if e.info.ProtocolMinor >= protocol.NativeModelsMinor && r.Models.NativeFormat == protocol.NativeModelsAnthropic {
			list.NativeFormat = r.Models.NativeFormat
		}
		for _, m := range r.Models.Models {
			if m.ID == "" {
				return nil, &llm.Error{Code: llm.CodeExtensionProtocol, Message: fmt.Sprintf("extension %s listed a model without an id", e.manifest.ID)}
			}
			if e.info.ProtocolMinor < CapabilitiesMinor {
				m.Capabilities = nil
			}
			if !e.keepsNative(m.Native) {
				m.Native = nil
			}
			list.Models = append(list.Models, redactModel(redact, m))
		}
		return list, nil
	case r.Type == llm.EventError && r.Error != nil:
		return nil, e.normalizeEvent(e.accountPieces(account).event(redact.Event(r.Event))).Error
	}
	return nil, &llm.Error{Code: llm.CodeExtensionProtocol, Message: fmt.Sprintf("extension %s replied %q to a models call", e.manifest.ID, redact.String(r.Type))}
}

func (e *Extension) keepsNative(n *protocol.NativeModel) bool {
	if !n.Valid() || e.info.ProtocolMinor < protocol.NativeModelsMinor {
		return false
	}
	return n.Format != protocol.NativeModelsCodex || e.info.ProtocolMinor >= protocol.NativeModelsCodexMinor
}

func redactModel(r *liveRedactor, m protocol.Model) protocol.Model {
	for _, s := range []*string{&m.ID, &m.Name, &m.DisplayName, &m.Description, &m.Version, &m.OwnedBy} {
		*s = r.String(*s)
	}
	for _, list := range [][]string{m.GenerationMethods, m.InputModalities, m.OutputModalities} {
		for i := range list {
			list[i] = r.String(list[i])
		}
	}
	if m.Capabilities != nil {
		c := *m.Capabilities
		c.ReasoningLevels = slices.Clone(c.ReasoningLevels)
		for i := range c.ReasoningLevels {
			c.ReasoningLevels[i] = r.String(c.ReasoningLevels[i])
		}
		m.Capabilities = &c
	}
	if m.Native != nil {
		m.Native = &protocol.NativeModel{Format: m.Native.Format, Entry: r.Raw(m.Native.Entry)}
	}
	return m
}

func (g *Managed) Models(ctx context.Context, account protocol.Account) (*protocol.ModelList, *llm.Error) {
	if !ListsModels(g.Info()) {
		return &protocol.ModelList{}, nil
	}
	defer g.beginCall(ctx)()
	ext, e := g.ensure(ctx)
	if e != nil {
		return nil, e
	}
	return ext.Models(ctx, account)
}
