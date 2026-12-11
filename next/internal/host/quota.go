package host

import (
	"bytes"
	"context"
	"fmt"
	"math"
	"slices"

	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
)

const (
	featureMinor  = 19
	planTierMinor = 37
)

func ReportsQuota(info protocol.Info) bool {
	return info.ProtocolMinor >= 5 && slices.Contains(info.Operations, protocol.OpQuota)
}

func ReadsOnlyQuota(info protocol.Info) bool {
	return ReportsQuota(info) && !slices.Contains(info.Operations, protocol.OpGenerate)
}

func (e *Extension) Quota(ctx context.Context, account protocol.Account) (*protocol.Quota, *llm.Error) {
	proxy, perr := e.outbound(&account, nil)
	if perr != nil {
		return nil, perr
	}
	redact := e.accountRedactor(account, proxy)
	ctx, cancel := e.limited(ctx, protocol.OpQuota, account.ID)
	defer cancel()
	conn, lerr := e.dial(ctx)
	if lerr != nil {
		return nil, lerr
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	call := protocol.Call{Type: protocol.TypeCall, ID: e.nextID(), Op: protocol.OpQuota, Account: &account}
	if err := protocol.WriteFrame(conn, call); err != nil {
		return nil, callError(ctx, e, redact, err)
	}
	var r protocol.Reply
	if err := protocol.ReadFrame(conn, &r); err != nil {
		return nil, callError(ctx, e, redact, err)
	}
	switch {
	case r.Type == protocol.TypeQuotaResult && r.Quota != nil:
		if raw := bytes.TrimSpace(r.Quota.Raw); len(raw) > 0 && raw[0] != '{' {
			return nil, &llm.Error{Code: llm.CodeExtensionProtocol, Message: fmt.Sprintf("extension %s sent a quota raw that is not a JSON object", e.manifest.ID)}
		}
		out, qerr := e.cleanQuota(r.Quota, redact.String)
		if qerr != nil {
			return nil, qerr
		}
		out.Raw = redact.Raw(r.Quota.Raw)
		return out, nil
	case r.Type == llm.EventError && r.Error != nil:
		return nil, e.normalizeEvent(e.accountPieces(account).event(redact.Event(r.Event))).Error
	}
	return nil, &llm.Error{Code: llm.CodeExtensionProtocol, Message: fmt.Sprintf("extension %s replied %q to a quota call", e.manifest.ID, redact.String(r.Type))}
}

func (e *Extension) cleanQuota(q *protocol.Quota, str func(string) string) (*protocol.Quota, *llm.Error) {
	if len(q.Limits) > protocol.MaxQuotaLimits {
		return nil, &llm.Error{Code: llm.CodeExtensionProtocol, Message: fmt.Sprintf("extension %s reported %d quota limits, more than %d", e.manifest.ID, len(q.Limits), protocol.MaxQuotaLimits)}
	}
	if e.info.ProtocolMinor >= protocol.ResetMinor && len(q.Resets) > protocol.MaxQuotaResets {
		return nil, &llm.Error{Code: llm.CodeExtensionProtocol, Message: fmt.Sprintf("extension %s reported %d banked resets, more than %d", e.manifest.ID, len(q.Resets), protocol.MaxQuotaResets)}
	}
	out := &protocol.Quota{Plan: str(q.Plan), PlanEndsAt: q.PlanEndsAt, Limits: make([]protocol.QuotaLimit, 0, len(q.Limits))}
	if e.info.ProtocolMinor >= planTierMinor && slices.Contains(protocol.PlanTiers, q.PlanTier) {
		out.PlanTier = q.PlanTier
	}
	for i, l := range q.Limits {
		if l.ID == "" {
			return nil, &llm.Error{Code: llm.CodeExtensionProtocol, Message: fmt.Sprintf("extension %s reported quota limit %d without an id", e.manifest.ID, i)}
		}
		for _, f := range []*float64{l.UsedPercent, l.Used, l.Limit, l.Remaining} {
			if f != nil && (math.IsNaN(*f) || math.IsInf(*f, 0)) {
				return nil, &llm.Error{Code: llm.CodeExtensionProtocol, Message: fmt.Sprintf("extension %s reported quota limit %q with an amount that is not a number", e.manifest.ID, str(l.ID))}
			}
		}
		l.ID, l.Label, l.Unit = str(l.ID), str(l.Label), str(l.Unit)
		if e.info.ProtocolMinor < featureMinor {
			l.Feature = false
		}
		if e.info.ProtocolMinor < protocol.ExtraUsageMinor {
			l.ExtraUsage, l.Note = false, ""
		}
		if l.Note = str(l.Note); len(l.Note) > protocol.MaxLimitNote {
			l.Note = ""
		}
		l.Models = slices.Clone(l.Models)
		for j := range l.Models {
			l.Models[j] = str(l.Models[j])
		}
		out.Limits = append(out.Limits, l)
	}
	if e.info.ProtocolMinor >= protocol.ResetMinor && len(q.Resets) > 0 {
		out.Resets = make([]protocol.QuotaReset, 0, len(q.Resets))
		for i, r := range q.Resets {
			if r.ID == "" || len(r.ID) > protocol.MaxResetIDBytes {
				return nil, &llm.Error{Code: llm.CodeExtensionProtocol, Message: fmt.Sprintf("extension %s reported banked reset %d with an empty id or one over %d bytes", e.manifest.ID, i, protocol.MaxResetIDBytes)}
			}
			r.ID, r.Label, r.Reason = str(r.ID), str(r.Label), str(r.Reason)
			r.Clears = slices.Clone(r.Clears)
			for j := range r.Clears {
				r.Clears[j] = str(r.Clears[j])
			}
			out.Resets = append(out.Resets, r)
		}
	}
	return out, nil
}

func (g *Managed) Quota(ctx context.Context, account protocol.Account) (*protocol.Quota, *llm.Error) {
	if !ReportsQuota(g.Info()) {
		return nil, &llm.Error{Code: llm.CodeUnsupported, Message: fmt.Sprintf("extension %s does not report quota", g.Info().ID), Scope: llm.ScopeRequest}
	}
	defer g.beginCall(ctx)()
	ext, e := g.ensure(ctx)
	if e != nil {
		return nil, e
	}
	return ext.Quota(ctx, account)
}
