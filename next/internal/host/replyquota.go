package host

import (
	"time"

	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
)

const ReplyQuotaMinor = 51

func (e *Extension) takeQuota(account string, ev llm.Event, redact *liveRedactor, p pieces) llm.Event {
	q, readMS := ev.AccountQuota, ev.AccountQuotaAt
	ev.AccountQuotaAt = 0
	if q == nil {
		return ev
	}
	ev.AccountQuota = nil
	if e.info.ProtocolMinor < ReplyQuotaMinor || e.opts.ReplyQuota == nil || account == "" {
		return ev
	}
	switch ev.Type {
	case llm.EventResponseStart, llm.EventFinish, llm.EventError:
	default:
		return ev
	}
	clean, err := e.cleanQuota(q, func(s string) string { return protocol.RemovePieces(redact.String(s), p...) })
	if err != nil {
		return ev
	}
	var read time.Time
	if readMS > 0 {
		read = time.UnixMilli(readMS)
	}
	e.opts.ReplyQuota(e.manifest.ID, account, clean, read)
	return ev
}
