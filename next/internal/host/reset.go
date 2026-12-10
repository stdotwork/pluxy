package host

import (
	"context"
	"fmt"
	"slices"

	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
)

func UsesResets(info protocol.Info) bool {
	return info.ProtocolMinor >= protocol.ResetMinor && slices.Contains(info.Operations, protocol.OpUseReset)
}

func (e *Extension) UseReset(ctx context.Context, account protocol.Account, use protocol.ResetUse) (*protocol.ResetResult, *llm.Error) {
	proxy, perr := e.outbound(&account, nil)
	if perr != nil {
		return nil, perr
	}
	redact := e.accountRedactor(account, proxy)
	ctx, cancel := e.limited(ctx, protocol.OpUseReset, account.ID)
	defer cancel()
	conn, lerr := e.dial(ctx)
	if lerr != nil {
		return nil, lerr
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	call := protocol.Call{Type: protocol.TypeCall, ID: e.nextID(), Op: protocol.OpUseReset, Account: &account, Reset: &use}
	if err := protocol.WriteFrame(conn, call); err != nil {
		return nil, callError(ctx, e, redact, err)
	}
	var r protocol.Reply
	if err := protocol.ReadFrame(conn, &r); err != nil {
		return nil, callError(ctx, e, redact, err)
	}
	switch {
	case r.Type == protocol.TypeResetResult && r.ResetResult != nil:
		if !protocol.ValidResetOutcome(r.ResetResult.Outcome) {
			return nil, &llm.Error{Code: llm.CodeExtensionProtocol, Message: fmt.Sprintf("extension %s answered a use_reset call with outcome %q", e.manifest.ID, redact.String(r.ResetResult.Outcome))}
		}
		return &protocol.ResetResult{Outcome: r.ResetResult.Outcome, Message: limitBytes(redact.String(r.ResetResult.Message), protocol.MaxResetMessage)}, nil
	case r.Type == llm.EventError && r.Error != nil:
		return nil, e.normalizeEvent(e.accountPieces(account).event(redact.Event(r.Event))).Error
	}
	return nil, &llm.Error{Code: llm.CodeExtensionProtocol, Message: fmt.Sprintf("extension %s replied %q to a use_reset call", e.manifest.ID, redact.String(r.Type))}
}

func limitBytes(s string, n int) string {
	if len(s) <= n {
		return s
	}
	cut := n
	for cut > 0 && s[cut]&0xC0 == 0x80 {
		cut--
	}
	return s[:cut]
}

func (g *Managed) UseReset(ctx context.Context, account protocol.Account, use protocol.ResetUse) (*protocol.ResetResult, *llm.Error) {
	if !UsesResets(g.Info()) {
		return nil, &llm.Error{Code: llm.CodeUnsupported, Message: fmt.Sprintf("extension %s does not use resets", g.Info().ID), Scope: llm.ScopeRequest}
	}
	defer g.beginCall(ctx)()
	ext, e := g.ensure(ctx)
	if e != nil {
		return nil, e
	}
	return ext.UseReset(ctx, account, use)
}
