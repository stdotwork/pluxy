package rules

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/stdotwork/pluxy/next/internal/contrib"
	"github.com/stdotwork/pluxy/next/llm"
)

func (s *Set) ReplyEdit(_ context.Context, _ *contrib.Reply) contrib.Edit {
	e := &editor{set: s}
	for _, r := range s.reply {
		r.stats.requests.Add(1)
	}
	return e.edit
}

type editor struct {
	set    *Set
	chains []*chain
	spent  time.Duration
	off    bool
	ended  bool
}

type chain struct {
	typ   string
	index int
	held  []string
	prev  []byte
}

func (e *editor) edit(ev llm.Event, emit func(llm.Event)) {
	if e.ended {
		return
	}
	if e.off {
		emit(ev)
		return
	}
	if ev.Type != llm.EventTextDelta && ev.Type != llm.EventReasoningDelta {
		e.flush(emit)
		if !e.ended {
			emit(ev)
		}
		return
	}
	c := e.chain(ev.Type, ev.Index)
	before := slices.Clone(c.held)
	t := e.set.now()
	out, ok := e.push(c, ev.Delta, false, e.deadline(t))
	if e.overran(e.took(t, ok), emit) {
		if !e.ended {
			c.held = before
			e.release(emit)
			emit(ev)
		}
		return
	}
	if out != "" {
		ev.Delta = out
		emit(ev)
	}
}

func (e *editor) chain(typ string, index int) *chain {
	for _, c := range e.chains {
		if c.typ == typ && c.index == index {
			return c
		}
	}
	c := &chain{typ: typ, index: index, held: make([]string, len(e.set.reply)), prev: make([]byte, len(e.set.reply))}
	e.chains = append(e.chains, c)
	return c
}

func (e *editor) flush(emit func(llm.Event)) {
	before := make([][]string, len(e.chains))
	for i, c := range e.chains {
		before[i] = slices.Clone(c.held)
	}
	t := e.set.now()
	outs := make([]string, len(e.chains))
	ok := true
	for i, c := range e.chains {
		if outs[i], ok = e.push(c, "", true, e.deadline(t)); !ok {
			break
		}
	}
	if e.overran(e.took(t, ok), emit) {
		if !e.ended {
			for i, c := range e.chains {
				c.held = before[i]
			}
			e.release(emit)
		}
		return
	}
	for i, c := range e.chains {
		if outs[i] != "" {
			emit(llm.Event{Type: c.typ, Index: c.index, Delta: outs[i]})
		}
	}
	e.chains = nil
}

func (e *editor) deadline(t time.Time) time.Time {
	return t.Add(e.set.budget - e.spent)
}

func (e *editor) took(t time.Time, finished bool) time.Duration {
	d := e.set.now().Sub(t)
	if !finished {
		d = max(d, e.set.budget-e.spent+1)
	}
	return d
}

func (e *editor) overran(d time.Duration, emit func(llm.Event)) bool {
	e.spent += d
	for _, r := range e.set.reply {
		r.stats.timeNS.Add(int64(d) / int64(len(e.set.reply)))
	}
	if e.spent <= e.set.budget {
		return false
	}
	for _, r := range e.set.reply {
		r.stats.overruns.Add(1)
	}
	e.off = true
	for _, r := range e.set.reply {
		if r.OnError == OnErrorRefuse {
			r.noteRefusal()
			e.ended = true
			e.chains = nil
			emit(llm.Event{Type: llm.EventError, Error: &llm.Error{Code: llm.CodeUnavailable, RefusedBy: e.set.Package,
				Message: fmt.Sprintf("%s could not check this reply within its %v budget (rule %s), and its rules refuse what they cannot check", e.set.name(), e.set.budget, r.ID)}})
			break
		}
	}
	return true
}

func (e *editor) release(emit func(llm.Event)) {
	for _, c := range e.chains {
		var b strings.Builder
		for k := len(c.held) - 1; k >= 0; k-- {
			b.WriteString(c.held[k])
		}
		if b.Len() > 0 {
			emit(llm.Event{Type: c.typ, Index: c.index, Delta: b.String()})
		}
	}
	e.chains = nil
}

func (e *editor) push(c *chain, text string, final bool, deadline time.Time) (string, bool) {
	for k, r := range e.set.reply {
		var ok bool
		if text, ok = c.step(k, r, text, final, deadline, e.set.now); !ok {
			return "", false
		}
		if text == "" && !final {
			return "", true
		}
	}
	return text, true
}

func (c *chain) step(k int, r *Rule, chunk string, final bool, deadline time.Time, now func() time.Time) (string, bool) {
	t := c.held[k] + chunk
	cut := len(t)
	if !final {
		cut = holdFrom(r, t)
	}
	lit := string(r.literal)
	var b strings.Builder
	last, off := 0, 0
	for n := 1; off < cut; n++ {
		if n%checkEvery == 0 && !now().Before(deadline) {
			return "", false
		}
		i := strings.Index(t[off:min(len(t), cut+len(lit)-1)], lit)
		if i < 0 {
			break
		}
		s := off + i
		if r.wordStart && c.wordBefore(k, t, s) {
			off = s + 1
			continue
		}
		m := r.anchored.FindStringIndex(t[s:min(len(t), s+r.maxLen+1)])
		if m == nil || m[1] == 0 {
			off = s + 1
			continue
		}
		end := s + m[1]
		b.WriteString(t[last:s])
		b.Write(r.replace)
		r.noteMatches(1)
		last, off = end, end
	}
	emitEnd := max(cut, last)
	b.WriteString(t[last:emitEnd])
	c.held[k] = t[emitEnd:]
	out := b.String()
	if out != "" {
		c.prev[k] = out[len(out)-1]
	}
	return out, true
}

func (c *chain) wordBefore(k int, t string, s int) bool {
	if s > 0 {
		return isWord(t[s-1])
	}
	return isWord(c.prev[k])
}

func holdFrom(r *Rule, t string) int {
	tail := max(0, len(t)-r.maxLen)
	if i := strings.Index(t[tail:], string(r.literal)); i >= 0 {
		return runeStart(t, tail+i)
	}
	return runeStart(t, max(tail, len(t)-(len(r.literal)-1)))
}

func runeStart(t string, i int) int {
	for i > 0 && i < len(t) && !utf8.RuneStart(t[i]) {
		i--
	}
	return i
}
