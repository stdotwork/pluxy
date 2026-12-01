package host

import (
	"sync/atomic"

	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
)

type liveRedactor struct {
	base *protocol.Redactor
	held *held
	rev  uint64
	late atomic.Pointer[lateRedactor]
	all  bool
}

type lateRedactor struct {
	rev uint64
	r   *protocol.Redactor
}

func (e *Extension) live(base *protocol.Redactor, rev uint64) *liveRedactor {
	return &liveRedactor{base: base, held: &e.held, rev: rev}
}

func (e *Extension) liveHeld() *liveRedactor {
	rev := e.held.gen.Load()
	base, _ := e.held.redactor()
	return &liveRedactor{base: base, held: &e.held, rev: rev, all: true}
}

func (l *liveRedactor) plain() *protocol.Redactor {
	if l == nil {
		return nil
	}
	return l.base
}

func (l *liveRedactor) later() *protocol.Redactor {
	if l == nil || l.held == nil {
		return nil
	}
	if l.all {
		return l.laterHeld()
	}
	cur := l.held.pkgRev.Load()
	if cur == l.rev {
		return nil
	}
	if p := l.late.Load(); p != nil && p.rev >= cur {
		return p.r
	}
	p := l.held.packageRedactor()
	l.late.Store(p)
	return p.r
}

func (l *liveRedactor) String(s string) string {
	return l.later().String(l.plain().String(s))
}

func (l *liveRedactor) Event(ev llm.Event) llm.Event {
	return l.later().Event(l.plain().Event(ev))
}

func (l *liveRedactor) Raw(b []byte) []byte {
	return l.later().Raw(l.plain().Raw(b))
}

func (l *liveRedactor) diagnostic(d protocol.Diagnostic) protocol.Diagnostic {
	d = redactDiagnostic(l.plain(), d)
	if later := l.later(); later != nil {
		d = redactDiagnostic(later, d)
	}
	return d
}

type liveBody struct {
	live   *liveRedactor
	stages []*protocol.BodyRedactor
	last   *protocol.Redactor
}

func (l *liveRedactor) Body() *liveBody {
	return &liveBody{live: l, stages: []*protocol.BodyRedactor{l.plain().Body()}}
}

func (b *liveBody) follow() {
	if later := b.live.later(); later != nil && later != b.last {
		b.stages = append(b.stages, later.Body())
		b.last = later
	}
}

func (b *liveBody) Write(piece string) string {
	b.follow()
	for _, st := range b.stages {
		piece = st.Write(piece)
	}
	return piece
}

func (b *liveBody) Flush() string {
	if b == nil {
		return ""
	}
	b.follow()
	rest := b.stages[0].Flush()
	for _, st := range b.stages[1:] {
		rest = st.Write(rest) + st.Flush()
	}
	return rest
}

func (l *liveRedactor) laterHeld() *protocol.Redactor {
	cur := l.held.gen.Load()
	if cur == l.rev {
		return nil
	}
	if p := l.late.Load(); p != nil && p.rev >= cur {
		return p.r
	}
	r, _ := l.held.redactor()
	l.late.Store(&lateRedactor{rev: cur, r: r})
	return r
}
