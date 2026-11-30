package rules

import (
	"context"
	"fmt"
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
		if !e.flush(emit) {
			return
		}
		emit(ev)
		return
	}
	c := e.chain(ev.Type, ev.Index)
	t := time.Now()
	out := e.push(c, ev.Delta, false)
	if !e.charge(time.Since(t), emit) {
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

func (e *editor) flush(emit func(llm.Event)) bool {
	t := time.Now()
	var outs []string
	for _, c := range e.chains {
		outs = append(outs, e.push(c, "", true))
	}
	chains := e.chains
	e.chains = nil
	if !e.charge(time.Since(t), emit) {
		return false
	}
	for i, c := range chains {
		if outs[i] != "" {
			emit(llm.Event{Type: c.typ, Index: c.index, Delta: outs[i]})
		}
	}
	return true
}

func (e *editor) charge(d time.Duration, emit func(llm.Event)) bool {
	e.spent += d
	for _, r := range e.set.reply {
		r.stats.timeNS.Add(int64(d) / int64(len(e.set.reply)))
	}
	if e.spent <= e.set.budget {
		return true
	}
	for _, r := range e.set.reply {
		r.stats.overruns.Add(1)
	}
	for _, r := range e.set.reply {
		if r.OnError == OnErrorRefuse {
			r.stats.refused.Add(1)
			e.ended = true
			emit(llm.Event{Type: llm.EventError, Error: &llm.Error{Code: llm.CodeUnavailable, RefusedBy: e.set.Package,
				Message: fmt.Sprintf("%s could not check this reply within its %v budget (rule %s), and its rules refuse what they cannot check", e.set.name(), e.set.budget, r.ID)}})
			return false
		}
	}
	e.off = true
	for _, c := range e.chains {
		if held := strings.Join(c.held, ""); held != "" {
			emit(llm.Event{Type: c.typ, Index: c.index, Delta: held})
		}
	}
	e.chains = nil
	return false
}

func (e *editor) push(c *chain, text string, final bool) string {
	for k, r := range e.set.reply {
		text = c.step(k, r, text, final)
		if text == "" && !final {
			return ""
		}
	}
	return text
}

func (c *chain) step(k int, r *Rule, chunk string, final bool) string {
	t := c.held[k] + chunk
	cut := len(t)
	if !final {
		cut = holdFrom(r, t)
	}
	var b strings.Builder
	last, off := 0, 0
	for off < cut {
		m := r.re.FindStringIndex(t[off:])
		if m == nil {
			break
		}
		s, end := off+m[0], off+m[1]
		if s >= cut {
			break
		}
		if end == s || (r.wordStart && c.wordBefore(k, t, s)) {
			off = s + 1
			continue
		}
		b.WriteString(t[last:s])
		b.Write(r.replace)
		r.stats.matches.Add(1)
		last, off = end, end
	}
	emitEnd := max(cut, last)
	b.WriteString(t[last:emitEnd])
	c.held[k] = t[emitEnd:]
	out := b.String()
	if out != "" {
		c.prev[k] = out[len(out)-1]
	}
	return out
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
