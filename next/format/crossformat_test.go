package format_test

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/format/internal/clienttools"
	"github.com/stdotwork/pluxy/next/llm"
)

func TestCrossFormatRequestInvariants(t *testing.T) {
	pairs := map[string]int{}
	checked := map[string]int{}
	var broken []string
	for _, c := range clientRequests(t, false) {
		req, err := c.format.parse(c.Model, c.Stream, c.Body)
		if err != nil {
			continue
		}
		req.Native = nil
		for _, up := range wireFormats {
			if up.name == c.format.name {
				continue
			}
			out, losses, err := up.encode(req)
			if err != nil {
				continue
			}
			sent, err := up.parse(req.Model, req.Stream, out)
			if err != nil {
				sent = llm.Request{}
			}
			pairs[c.format.name+" -> "+up.name]++
			for _, it := range req.Items {
				switch {
				case it.Type == llm.ItemTypeToolCall && !it.Custom:
					checked["tool calls"]++
				case it.Type == llm.ItemTypeMessage && len(it.Content) > 0:
					checked["messages"]++
				}
			}
			for _, p := range requestInvariants(up, req, sent, losses) {
				broken = append(broken, fmt.Sprintf("%s -> %s: %s: %s; losses %s\n    in:  %s\n    out: %s", c.format.name, up.name, c.Name, p, lossList(losses), c.Body, out))
			}
		}
	}
	for _, from := range wireFormats {
		for _, to := range wireFormats {
			if from.name != to.name && pairs[from.name+" -> "+to.name] < 50 {
				t.Errorf("only %d requests went %s -> %s", pairs[from.name+" -> "+to.name], from.name, to.name)
			}
		}
	}
	for _, what := range []string{"messages", "tool calls"} {
		if checked[what] < 100 {
			t.Errorf("only %d %s were checked across formats", checked[what], what)
		}
	}
	if len(broken) > 0 {
		t.Errorf("%d requests lose a message text, a tool call or its arguments without a loss for it:\n  %s", len(broken), strings.Join(broken, "\n  "))
	}
}

func requestInvariants(up wireFormat, req, sent llm.Request, losses []llm.Loss) []string {
	names := map[string]string{}
	if up.toolNames != nil {
		names = up.toolNames(req)
	}
	req, _ = clienttools.Lower(req)
	var problems []string
	var texts []string
	calls := map[string]llm.Item{}
	for _, it := range sent.Items {
		switch it.Type {
		case llm.ItemTypeMessage:
			for _, p := range it.Content {
				if p.Type == llm.PartText {
					texts = append(texts, p.Text)
				}
			}
		case llm.ItemTypeToolCall:
			calls[it.CallID] = it
		}
	}
	for i, it := range req.Items {
		wire := wireOf(req, fmt.Sprintf("items[%d]", i))
		switch it.Type {
		case llm.ItemTypeMessage:
			for j, p := range it.Content {
				if p.Type != llm.PartText || strings.TrimSpace(p.Text) == "" {
					continue
				}
				if !containsText(texts, p.Text) && !lossCovers(losses, wire) && !lossCovers(losses, wireOf(req, fmt.Sprintf("items[%d].content[%d]", i, j))) {
					problems = append(problems, fmt.Sprintf("the text of %s (%q) is not sent", wire, clip(p.Text)))
				}
			}
		case llm.ItemTypeToolCall:
			if it.Custom || lossCovers(losses, wire) {
				continue
			}
			got, ok := calls[it.CallID]
			want := it.Name
			if to, renamed := names[want]; renamed {
				want = to
			}
			switch {
			case !ok:
				problems = append(problems, fmt.Sprintf("the tool call %s (id %q) is not sent", wire, it.CallID))
			case got.Name != want:
				problems = append(problems, fmt.Sprintf("the tool call %s is sent named %q, want %q", wire, got.Name, want))
			case !sameArguments(it.Arguments, got.Arguments):
				problems = append(problems, fmt.Sprintf("the tool call %s is sent with arguments %s, want %s", wire, got.Arguments, it.Arguments))
			}
		}
	}
	return problems
}

func containsText(texts []string, s string) bool {
	for _, t := range texts {
		if strings.Contains(t, s) {
			return true
		}
	}
	return false
}

func sameArguments(a, b string) bool {
	if strings.TrimSpace(a) == "" {
		a = "{}"
	}
	if strings.TrimSpace(b) == "" {
		b = "{}"
	}
	x, errA := decodeJSON([]byte(a))
	y, errB := decodeJSON([]byte(b))
	if errA != nil || errB != nil {
		return a == b
	}
	var d []string
	jsonDiff("", x, y, &d)
	return len(d) == 0
}

func clip(s string) string {
	if len(s) > 60 {
		return s[:60] + "..."
	}
	return s
}

func TestCrossFormatReplyInvariants(t *testing.T) {
	pairs := map[string]int{}
	checked := map[string]int{}
	var broken []string
	for _, r := range corpusReplies(t) {
		evs, _, err := decodeReply(r.format, r)
		if err != nil {
			continue
		}
		want := replySummary(evs)
		for _, client := range wireFormats {
			if client.name == r.format.name {
				continue
			}
			var got replyFacts
			var losses []llm.Loss
			if r.Frames == nil {
				out, renLosses, err := renderBody(client, evs)
				if err != nil {
					broken = append(broken, fmt.Sprintf("%s -> %s: %s: cannot render: %v", r.format.name, client.name, r.Name, err))
					continue
				}
				back, _, err := client.decodeBody(out)
				if err != nil {
					broken = append(broken, fmt.Sprintf("%s -> %s: %s: the client reply does not decode: %v\n    %s", r.format.name, client.name, r.Name, err, out))
					continue
				}
				got, losses = replySummary(wireEvents(back)), renLosses
			} else {
				frames, renLosses, err := renderStream(client, evs)
				if err != nil {
					broken = append(broken, fmt.Sprintf("%s -> %s: %s: cannot render: %v", r.format.name, client.name, r.Name, err))
					continue
				}
				back, _, err := decodeFrames(client, frames)
				if err != nil {
					broken = append(broken, fmt.Sprintf("%s -> %s: %s: the client stream does not decode: %v", r.format.name, client.name, r.Name, err))
					continue
				}
				got, losses = replySummary(back), renLosses
			}
			pairs[r.format.name+" -> "+client.name]++
			if want.text != "" {
				checked["texts"]++
			}
			checked["tool calls"] += len(want.calls)
			for _, v := range want.usage {
				if v != 0 {
					checked["usage numbers"]++
				}
			}
			for _, p := range want.missingFrom(got, losses) {
				broken = append(broken, fmt.Sprintf("%s -> %s: %s: %s; losses %s", r.format.name, client.name, r.Name, p, lossList(losses)))
			}
		}
	}
	for _, from := range wireFormats {
		for _, to := range wireFormats {
			if from.name != to.name && pairs[from.name+" -> "+to.name] < 10 {
				t.Errorf("only %d replies went %s -> %s", pairs[from.name+" -> "+to.name], from.name, to.name)
			}
		}
	}
	for _, what := range []string{"texts", "tool calls", "usage numbers"} {
		if checked[what] < 100 {
			t.Errorf("only %d %s were checked across formats", checked[what], what)
		}
	}
	if len(broken) > 0 {
		t.Errorf("%d replies lose text, a tool call or a usage number without a loss for it:\n  %s", len(broken), strings.Join(broken, "\n  "))
	}
}

type replyCall struct {
	id, name, args string
}

type replyFacts struct {
	text  string
	calls []replyCall
	usage map[string]int64
}

func replySummary(evs []llm.Event) replyFacts {
	var f replyFacts
	open := map[int]int{}
	for _, ev := range evs {
		switch ev.Type {
		case llm.EventTextDelta:
			f.text += ev.Delta
		case llm.EventItemStart:
			if ev.Item != nil && ev.Item.Kind == llm.ItemToolCall {
				open[ev.Index] = len(f.calls)
				f.calls = append(f.calls, replyCall{id: ev.Item.CallID, name: ev.Item.Name})
			}
		case llm.EventToolInputDelta:
			if i, ok := open[ev.Index]; ok {
				f.calls[i].args += ev.Delta
			}
		case llm.EventItemEnd:
			delete(open, ev.Index)
		}
		if u := ev.Usage; u != nil {
			f.usage = map[string]int64{}
			for name, v := range map[string]*int64{"input_tokens": u.InputTokens, "output_tokens": u.OutputTokens,
				"cached_input_tokens": u.CachedInputTokens, "cache_write_input_tokens": u.CacheWriteInputTokens, "reasoning_tokens": u.ReasoningTokens} {
				if v != nil {
					f.usage[name] = *v
				}
			}
		}
	}
	return f
}

func (want replyFacts) missingFrom(got replyFacts, losses []llm.Loss) []string {
	var problems []string
	if got.text != want.text {
		problems = append(problems, fmt.Sprintf("the text %q arrives as %q", clip(want.text), clip(got.text)))
	}
	if len(got.calls) != len(want.calls) {
		problems = append(problems, fmt.Sprintf("%d tool calls arrive as %d", len(want.calls), len(got.calls)))
	} else {
		for i, w := range want.calls {
			g := got.calls[i]
			switch {
			case w.id != "" && g.id != w.id:
				problems = append(problems, fmt.Sprintf("the tool call %q arrives with id %q", w.id, g.id))
			case g.name != w.name:
				problems = append(problems, fmt.Sprintf("the tool call %q arrives named %q, want %q", w.id, g.name, w.name))
			case !sameArguments(w.args, g.args):
				problems = append(problems, fmt.Sprintf("the tool call %q arrives with arguments %s, want %s", w.id, g.args, w.args))
			}
		}
	}
	for _, name := range slices.Sorted(maps.Keys(want.usage)) {
		if v := want.usage[name]; got.usage[name] != v && !tokenCountLost(losses) {
			problems = append(problems, fmt.Sprintf("usage %s %d arrives as %v", name, v, usageValue(got.usage, name)))
		}
	}
	return problems
}

func usageValue(u map[string]int64, name string) string {
	if v, ok := u[name]; ok {
		b, _ := json.Marshal(v)
		return string(b)
	}
	return "nothing"
}

func tokenCountLost(losses []llm.Loss) bool {
	for _, l := range losses {
		if under(l.Path, "usage") && strings.Contains(l.Path, "token") {
			return true
		}
	}
	return false
}
