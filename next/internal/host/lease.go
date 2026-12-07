package host

import (
	"context"
	"fmt"
	"slices"

	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
)

func Leases(info protocol.Info) bool {
	return info.ProtocolMinor >= protocol.LeaseMinor && slices.Contains(info.Operations, protocol.OpLease)
}

func (e *Extension) Lease(ctx context.Context, account protocol.Account) (*protocol.Credential, *llm.Error) {
	proxy, perr := e.outbound(&account, nil)
	if perr != nil {
		return nil, perr
	}
	redact := e.accountRedactor(account, proxy)
	ctx, cancel := e.limited(ctx, protocol.OpLease, account.ID)
	defer cancel()
	conn, lerr := e.dial(ctx)
	if lerr != nil {
		return nil, lerr
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	release, minted := e.out.hold(), false
	defer func() { release(minted) }()
	call := protocol.Call{Type: protocol.TypeCall, ID: e.nextID(), Op: protocol.OpLease, Account: &account}
	if err := protocol.WriteFrame(conn, call); err != nil {
		return nil, callError(ctx, e, redact, err)
	}
	var r protocol.Reply
	if err := protocol.ReadFrame(conn, &r); err != nil {
		return nil, callError(ctx, e, redact, err)
	}
	switch {
	case r.Type == protocol.TypeLeaseDone && r.Grant != nil:
		if problem := protocol.LeaseProblem(account.Credential, r.Grant.Credential); problem != "" {
			return nil, &llm.Error{Code: llm.CodeExtensionProtocol, Message: fmt.Sprintf("extension %s answered a lease with one that %s", e.manifest.ID, problem)}
		}
		e.held.add(account.ID, r.Grant.Credential)
		minted = true
		return r.Grant.Credential, nil
	case r.Type == llm.EventError && r.Error != nil:
		return nil, e.normalizeEvent(e.accountPieces(account).event(redact.Event(r.Event))).Error
	}
	return nil, &llm.Error{Code: llm.CodeExtensionProtocol, Message: fmt.Sprintf("extension %s replied %q to a lease", e.manifest.ID, redact.String(r.Type))}
}

func (g *Managed) Lease(ctx context.Context, account protocol.Account) (*protocol.Credential, *llm.Error) {
	if c := account.Credential; c != nil && c.Kind == protocol.CredentialAPIKey {
		lease := *c
		lease.Data = slices.Clone(c.Data)
		return &lease, nil
	}
	if !Leases(g.Info()) {
		return nil, &llm.Error{Code: llm.CodeUnsupported, Scope: llm.ScopeCredential, Message: fmt.Sprintf("extension %s leases no credentials", g.Info().ID)}
	}
	defer g.beginCall()()
	ext, e := g.ensure(ctx)
	if e != nil {
		return nil, e
	}
	return ext.Lease(ctx, account)
}
