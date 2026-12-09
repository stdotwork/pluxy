package format_test

import (
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/llm"
)

func TestSameFormatRequestRoundTrip(t *testing.T) {
	checked := map[string]int{}
	gaps := map[string]int{}
	var unreported []string
	for _, c := range clientRequests(t, true) {
		req, err := c.format.parse(c.Model, c.Stream, c.Body)
		if err != nil {
			continue
		}
		req.Native = nil
		out, losses, err := c.format.encode(req)
		if err != nil {
			unreported = append(unreported, fmt.Sprintf("%s: %s refuses to encode what it parsed: %v", c.Name, c.format.name, err))
			continue
		}
		again, err := c.format.parse(req.Model, req.Stream, out)
		if err != nil {
			unreported = append(unreported, fmt.Sprintf("%s: %s cannot parse what it encoded: %v\n    %s", c.Name, c.format.name, err, out))
			continue
		}
		checked[c.format.name]++
		before, after := comparable(c.format, req, again)
		for _, d := range requestDifferences(c.format, before, after) {
			if d.coveredBy(losses) {
				continue
			}
			if gap := knownRoundTripGap(c.format, before, after, d.root()); gap != "" {
				gaps[gap]++
				continue
			}
			unreported = append(unreported, fmt.Sprintf("%s: %s changes %s (wire %q) and reports no loss for it; losses %s\n    in:  %s\n    out: %s",
				c.Name, c.format.name, d.model, d.wire, lossList(losses), c.Body, out))
		}
	}
	for _, f := range wireFormats {
		if checked[f.name] < 100 {
			t.Errorf("only %d %s requests round-tripped; the corpus or the parser changed", checked[f.name], f.name)
		}
	}
	for _, g := range knownRoundTripGaps {
		if gaps[g.name] == 0 {
			t.Errorf("known gap %q is no longer seen: take it out of knownRoundTripGaps", g.name)
		}
	}
	if len(unreported) > 0 {
		t.Errorf("%d differences after parse, encode to the same format and parse again are not reported as losses:\n  %s",
			len(unreported), strings.Join(unreported, "\n  "))
	}
}

type roundTripGap struct {
	name   string
	format string
	field  *regexp.Regexp
	holds  func(before, after llm.Item) bool
}

var knownRoundTripGaps = []roundTripGap{
	{
		name:   "a Gemini functionResponse.response object is sent back as a JSON string under result",
		format: llm.FormatGeminiGenerate,
		field:  regexp.MustCompile(`^items\[\d+\]\.(output|content\[0\]\.text)$`),
		holds: func(before, after llm.Item) bool {
			return before.Type == llm.ItemTypeToolResult && after.Type == llm.ItemTypeToolResult &&
				wrappedOutput(after.Output) == before.Output
		},
	},
	{
		name:   "a Responses function_call_output loses its id",
		format: llm.FormatOpenAIResponses,
		field:  regexp.MustCompile(`^items\[\d+\]\.id$`),
		holds: func(before, after llm.Item) bool {
			return before.Type == llm.ItemTypeToolResult && before.ID != "" && after.ID == ""
		},
	},
	{
		name:   "a Messages message's own fields (cache_control, unknown fields) are left out",
		format: llm.FormatAnthropicMessages,
		field:  regexp.MustCompile(`^items\[\d+\]`),
		holds: func(before, after llm.Item) bool {
			if before.Type != llm.ItemTypeMessage || before.Origin == nil || len(before.Origin.Raw) == 0 {
				return false
			}
			if len(before.Content) == 0 {
				return true
			}
			b := before
			o := *b.Origin
			o.Raw = nil
			b.Origin = &o
			x, _ := json.Marshal(canonical(mustTree(b)))
			y, _ := json.Marshal(canonical(mustTree(after)))
			return string(x) == string(y)
		},
	},
}

func mustTree(v any) any {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	t, err := decodeJSON(b)
	if err != nil {
		panic(err)
	}
	return t
}

func wrappedOutput(s string) string {
	var m map[string]string
	if json.Unmarshal([]byte(s), &m) != nil || len(m) != 1 {
		return "\x00"
	}
	for _, k := range []string{"result", "error"} {
		if v, ok := m[k]; ok {
			return v
		}
	}
	return "\x00"
}

func knownRoundTripGap(f wireFormat, before, after llm.Request, d difference) string {
	m := itemPath.FindStringSubmatch(d.model)
	if m == nil {
		return ""
	}
	i, _ := strconv.Atoi(m[1])
	if i >= len(before.Items) {
		return ""
	}
	var a llm.Item
	if i < len(after.Items) {
		a = after.Items[i]
	}
	for _, g := range knownRoundTripGaps {
		if g.format == f.name && g.field.MatchString(d.model) && g.holds(before.Items[i], a) {
			return g.name
		}
	}
	return ""
}

func lossList(losses []llm.Loss) string {
	if len(losses) == 0 {
		return "none"
	}
	var s []string
	for _, l := range losses {
		s = append(s, l.Kind+" "+l.Path)
	}
	return strings.Join(s, ", ")
}

type difference struct {
	model string
	wire  string
	at    int
	from  *difference
}

func (d difference) root() difference {
	if d.from != nil {
		return *d.from
	}
	return d
}

func (d difference) coveredBy(losses []llm.Loss) bool {
	r := d.root()
	return r.wire != "" && lossCovers(losses, r.wire)
}

var (
	itemPath   = regexp.MustCompile(`^items\[(\d+)\](?:\.content\[(\d+)\])?`)
	toolPath   = regexp.MustCompile(`^tools\[(\d+)\]`)
	optionPath = regexp.MustCompile(`^options\.([a-z_]+)`)
	originPath = regexp.MustCompile(`^origin\.raw\.([^.\[]+)`)
)

func comparable(f wireFormat, before, after llm.Request) (llm.Request, llm.Request) {
	before, after = withoutEmptyMessages(renamedTools(f, before)), withoutEmptyMessages(after)
	return withoutDefaultToolChoice(before), withoutDefaultToolChoice(after)
}

func requestDifferences(f wireFormat, before, after llm.Request) []difference {
	a, b := requestTree(before), requestTree(after)
	sameFormatEncoderFields(f, a, b)
	var paths []string
	jsonDiff("", a, b, &paths)
	var out []difference
	first := -1
	for _, p := range paths {
		d := difference{model: p, wire: wireOf(before, p), at: -1}
		if m := itemPath.FindStringSubmatch(p); m != nil {
			d.at, _ = strconv.Atoi(m[1])
			if first < 0 || d.at < first {
				first = d.at
			}
		}
		out = append(out, d)
	}
	if len(before.Items) == len(after.Items) || first < 0 {
		return out
	}
	var shift *difference
	for i := range out {
		if out[i].at == first {
			shift = &out[i]
			break
		}
	}
	root := *shift
	for i := range out {
		if out[i].at > first {
			out[i].from = &root
		}
	}
	return out
}

func wireOf(r llm.Request, p string) string {
	if m := itemPath.FindStringSubmatch(p); m != nil {
		i, _ := strconv.Atoi(m[1])
		if i >= len(r.Items) {
			return ""
		}
		it := r.Items[i]
		if m[2] != "" {
			if j, _ := strconv.Atoi(m[2]); j < len(it.Content) && it.Content[j].Origin != nil && it.Content[j].Origin.Path != "" {
				return it.Content[j].Origin.Path
			}
		}
		if it.Origin != nil {
			return it.Origin.Path
		}
		return ""
	}
	if m := toolPath.FindStringSubmatch(p); m != nil {
		i, _ := strconv.Atoi(m[1])
		if i < len(r.Tools) && r.Tools[i].Origin != nil && r.Tools[i].Origin.Path != "" {
			return r.Tools[i].Origin.Path
		}
		return "tools"
	}
	if m := optionPath.FindStringSubmatch(p); m != nil {
		return m[1]
	}
	if m := originPath.FindStringSubmatch(p); m != nil {
		return m[1]
	}
	return p
}

func renamedTools(f wireFormat, r llm.Request) llm.Request {
	if f.toolNames == nil {
		return r
	}
	names := f.toolNames(r)
	if len(names) == 0 {
		return r
	}
	rename := func(n string) string {
		if to, ok := names[n]; ok {
			return to
		}
		return n
	}
	r.Tools = slices.Clone(r.Tools)
	for i := range r.Tools {
		if r.Tools[i].IsFunction() {
			r.Tools[i].Name = rename(r.Tools[i].Name)
		}
	}
	r.Items = slices.Clone(r.Items)
	for i := range r.Items {
		if r.Items[i].Type == llm.ItemTypeToolCall && !r.Items[i].Custom {
			r.Items[i].Name = rename(r.Items[i].Name)
		}
	}
	if tc := r.Options.ToolChoice; tc != nil {
		c := *tc
		c.Name = rename(c.Name)
		c.Allowed = slices.Clone(c.Allowed)
		for i := range c.Allowed {
			c.Allowed[i] = rename(c.Allowed[i])
		}
		r.Options.ToolChoice = &c
	}
	return r
}

func withoutEmptyMessages(r llm.Request) llm.Request {
	r.Items = slices.DeleteFunc(slices.Clone(r.Items), func(it llm.Item) bool {
		return it.Type == llm.ItemTypeMessage && len(it.Content) == 0 && it.ID == "" && (it.Origin == nil || len(it.Origin.Raw) == 0)
	})
	return r
}

func withoutDefaultToolChoice(r llm.Request) llm.Request {
	if tc := r.Options.ToolChoice; tc != nil && tc.Mode == llm.ToolChoiceAuto && len(tc.Allowed) == 0 && len(r.Tools) == 0 {
		r.Options.ToolChoice = nil
	}
	return r
}

func requestTree(r llm.Request) any {
	r.Native, r.DropPolicy, r.Caller = nil, "", ""
	b, err := json.Marshal(r)
	if err != nil {
		panic(err)
	}
	v, err := decodeJSON(b)
	if err != nil {
		panic(err)
	}
	return canonical(v)
}

func canonical(v any) any {
	switch x := v.(type) {
	case map[string]any:
		if _, ok := x["format"]; ok {
			delete(x, "path")
		}
		delete(x, "text_content")
		for k, y := range x {
			x[k] = canonical(y)
			if o, ok := x[k].(map[string]any); ok && k == "origin" && len(o) == 1 && o["format"] != nil {
				delete(x, k)
			}
		}
		return x
	case []any:
		for i := range x {
			x[i] = canonical(x[i])
		}
		return x
	case string:
		if len(x) > 5 && strings.EqualFold(x[:5], "data:") {
			if head, rest, ok := strings.Cut(x, ","); ok {
				return strings.ToLower(head) + "," + rest
			}
		}
		return x
	}
	return v
}

func sameFormatEncoderFields(f wireFormat, before, after any) {
	a, _ := before.(map[string]any)
	b, _ := after.(map[string]any)
	switch f.name {
	case llm.FormatGeminiGenerate:
		ra := originRaw(a)
		rb := originRaw(b)
		if rb != nil {
			delete(rb, "model")
			if ra == nil || ra["safetySettings"] == nil {
				delete(rb, "safetySettings")
			}
			if len(rb) == 0 {
				delete(b, "origin")
			}
		}
		if ra != nil {
			delete(ra, "model")
			if len(ra) == 0 {
				delete(a, "origin")
			}
		}
	case llm.FormatAnthropicMessages:
		oa, _ := a["options"].(map[string]any)
		ob, _ := b["options"].(map[string]any)
		if oa != nil && ob != nil && oa["max_output_tokens"] == nil && ob["max_output_tokens"] == json.Number("32000") {
			delete(ob, "max_output_tokens")
		}
		ta, _ := a["tools"].([]any)
		tb, _ := b["tools"].([]any)
		for i := range min(len(ta), len(tb)) {
			pa, _ := ta[i].(map[string]any)["parameters"].(map[string]any)
			pb, _ := tb[i].(map[string]any)["parameters"].(map[string]any)
			if props, ok := pb["properties"].(map[string]any); ok && len(props) == 0 && pa != nil && pa["properties"] == nil {
				delete(pb, "properties")
			}
		}
	}
}

func originRaw(m map[string]any) map[string]any {
	o, _ := m["origin"].(map[string]any)
	r, _ := o["raw"].(map[string]any)
	return r
}

func TestSameFormatReplyRoundTrip(t *testing.T) {
	gaps := map[string]int{}
	checked := map[string]int{}
	var unreported []string
	for _, r := range corpusReplies(t) {
		evs, decLosses, err := decodeReply(r.format, r)
		if err != nil {
			continue
		}
		var diffs []string
		var losses []llm.Loss
		if r.Frames == nil {
			out, renLosses, err := renderBody(r.format, evs)
			if err != nil {
				unreported = append(unreported, fmt.Sprintf("%s: %s cannot render what it decoded: %v", r.Name, r.format.name, err))
				continue
			}
			losses = append(decLosses, renLosses...)
			a, _ := decodeJSON(r.Body)
			b, err := decodeJSON(out)
			if err != nil {
				unreported = append(unreported, fmt.Sprintf("%s: %s renders a reply that is not JSON: %v", r.Name, r.format.name, err))
				continue
			}
			jsonDiff("", a, b, &diffs)
		} else {
			frames, renLosses, err := renderStream(r.format, evs)
			if err != nil {
				unreported = append(unreported, fmt.Sprintf("%s: %s cannot render what it decoded: %v", r.Name, r.format.name, err))
				continue
			}
			losses = append(decLosses, renLosses...)
			again, againLosses, err := decodeFrames(r.format, frames)
			if err != nil {
				unreported = append(unreported, fmt.Sprintf("%s: %s cannot decode the stream it rendered: %v", r.Name, r.format.name, err))
				continue
			}
			losses = append(losses, againLosses...)
			before, after := mustTree(evs), mustTree(again)
			for _, d := range eventDifferences(before, after) {
				switch gap := knownReplyGap(r.format, before, after, d); {
				case gap != "":
					gaps[gap]++
				case !leafCovers(losses, d):
					unreported = append(unreported, fmt.Sprintf("%s: %s changes event %s and reports no loss for it; losses %s", r.Name, r.format.name, d, lossList(losses)))
				}
			}
			checked[r.format.name]++
			continue
		}
		checked[r.format.name]++
		for _, d := range diffs {
			if !lossCovers(losses, d) {
				unreported = append(unreported, fmt.Sprintf("%s: %s changes %s and reports no loss for it; losses %s", r.Name, r.format.name, d, lossList(losses)))
			}
		}
	}
	for _, f := range wireFormats {
		if checked[f.name] < 10 {
			t.Errorf("only %d %s replies round-tripped; the corpus or the decoder changed", checked[f.name], f.name)
		}
	}
	for _, g := range knownReplyGaps {
		if gaps[g.name] == 0 {
			t.Errorf("known gap %q is no longer seen: take it out of knownReplyGaps", g.name)
		}
	}
	if len(unreported) > 0 {
		t.Errorf("%d differences after decoding a reply and rendering it to a client of the same format are not reported as losses:\n  %s",
			len(unreported), strings.Join(unreported, "\n  "))
	}
}

var eventPath = regexp.MustCompile(`^\[(\d+)\]\.?(.*)$`)

func eventDifferences(before, after any) []string {
	a, _ := before.([]any)
	b, _ := after.([]any)
	for i, ev := range a {
		if output, ok := atPath(ev, "raw", "response", "output"); ok && (output == nil || isEmptyList(output)) && i < len(b) {
			if m, ok := atPath(b[i], "raw", "response"); ok {
				delete(m.(map[string]any), "output")
			}
			delete(mustMap(atPath(ev, "raw", "response")), "output")
		}
	}
	var paths []string
	jsonDiff("", before, after, &paths)
	return paths
}

func atPath(v any, keys ...string) (any, bool) {
	for _, k := range keys {
		m, ok := v.(map[string]any)
		if !ok {
			return nil, false
		}
		if v, ok = m[k]; !ok {
			return nil, false
		}
	}
	return v, true
}

func mustMap(v any, _ bool) map[string]any {
	m, _ := v.(map[string]any)
	return m
}

func isEmptyList(v any) bool {
	l, ok := v.([]any)
	return ok && len(l) == 0
}

func leafCovers(losses []llm.Loss, path string) bool {
	segments := strings.FieldsFunc(path, func(r rune) bool { return r == '.' || r == '[' || r == ']' })
	for _, l := range losses {
		leaf := l.Path[strings.LastIndexAny(l.Path, ".")+1:]
		leaf, _, _ = strings.Cut(leaf, "[")
		if leaf != "" && slices.Contains(segments, leaf) {
			return true
		}
	}
	return false
}

type replyGap struct {
	name   string
	format string
	field  string
	holds  func(before, after any) bool
}

var knownReplyGaps = []replyGap{
	{
		name:   "a Chat stream leaves out a tool call's extra_content (Gemini's thought_signature)",
		format: llm.FormatOpenAIChat,
		field:  "raw",
		holds: func(before, after any) bool {
			kind, _ := atPath(before, "type")
			extra, ok := atPath(before, "raw", "extra_content")
			_, kept := atPath(after, "raw", "extra_content")
			return kind == llm.EventItemEnd && ok && extra != nil && !kept
		},
	},
	{
		name:   "a Responses stream whose response.completed has no output ends with stop after a function call",
		format: llm.FormatOpenAIResponses,
		field:  "finish.reason",
		holds: func(before, after any) bool {
			was, _ := atPath(before, "finish", "reason")
			now, _ := atPath(after, "finish", "reason")
			return was == llm.FinishStop && now == llm.FinishToolCalls
		},
	},
}

func knownReplyGap(f wireFormat, before, after any, d string) string {
	m := eventPath.FindStringSubmatch(d)
	if m == nil {
		return ""
	}
	i, _ := strconv.Atoi(m[1])
	a, _ := before.([]any)
	b, _ := after.([]any)
	if i >= len(a) || i >= len(b) {
		return ""
	}
	for _, g := range knownReplyGaps {
		if g.format == f.name && m[2] == g.field && g.holds(a[i], b[i]) {
			return g.name
		}
	}
	return ""
}
