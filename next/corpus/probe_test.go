package corpus

import (
	"encoding/json"
	"sort"
	"strings"
	"testing"
)

var probeValue = map[string]any{"corpus-probe": true}

func cloneObservation(t testing.TB, o Observation) Observation {
	t.Helper()
	b, err := json.Marshal(o)
	if err != nil {
		t.Fatal(err)
	}
	c, err := decodeObservation(b)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func setAt(t testing.TB, o Observation, segs []segment, v any) any {
	t.Helper()
	var cur any = map[string]any(o)
	for i, s := range segs {
		last := i == len(segs)-1
		switch c := cur.(type) {
		case map[string]any:
			if last {
				old := c[s.key]
				c[s.key] = v
				return old
			}
			cur = c[s.key]
		case []any:
			if last {
				old := c[s.index]
				c[s.index] = v
				return old
			}
			cur = c[s.index]
		default:
			t.Fatalf("setAt %s: no container at segment %d", formatPath(segs), i)
		}
	}
	return nil
}

func nodePaths(o Observation) [][]segment {
	var out [][]segment
	var walk func(path []segment, v any)
	walk = func(path []segment, v any) {
		if len(path) > 0 {
			out = append(out, clonePath(path))
		}
		switch c := v.(type) {
		case map[string]any:
			keys := make([]string, 0, len(c))
			for k := range c {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			for _, k := range keys {
				walk(append(clonePath(path), segment{key: k, index: -1}), c[k])
			}
		case []any:
			for i, child := range c {
				walk(append(clonePath(path), segment{index: i}), child)
			}
		}
	}
	walk(nil, map[string]any(o))
	return out
}

func probeSurvivors(t testing.TB, scope Scope, want, got Observation, caseEx, globalEx []Exception) []string {
	t.Helper()
	var out []string
	probe := cloneObservation(t, got)
	for _, segs := range nodePaths(probe) {
		old := setAt(t, probe, segs, probeValue)
		ok := JudgeIn(scope, want, probe, caseEx, globalEx).OK()
		setAt(t, probe, segs, old)
		if ok {
			out = append(out, formatPath(segs))
		}
	}
	return out
}

func loadCorpus(t *testing.T) (*Global, map[string]*Case) {
	t.Helper()
	global, err := LoadGlobal("cases")
	if err != nil {
		t.Fatal(err)
	}
	cases, err := LoadCases("cases")
	if err != nil {
		t.Fatal(err)
	}
	byName := map[string]*Case{}
	for _, c := range cases {
		byName[c.Format+"/"+c.Provider+"/"+c.Name] = c
	}
	return global, byName
}

func recordedOf(t *testing.T, c *Case) Observation {
	t.Helper()
	o, err := decodeObservation(c.Recorded)
	if err != nil {
		t.Fatalf("%s: %v", c.Name, err)
	}
	return o
}

func TestArbitraryReplyFailsEveryCase(t *testing.T) {
	global, cases := loadCorpus(t)
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			ref := recordedOf(t, c)
			got := cloneObservation(t, ref)
			got["client"] = map[string]any{
				"status":  json.Number("200"),
				"headers": map[string]any{"Content-Type": "text/plain"},
				"body":    "an arbitrary reply",
			}
			if v := JudgeIn(c.ScopeOf(), ref, got, c.Exceptions, global.Exceptions); v.OK() {
				t.Errorf("an arbitrary 200 reply passed the case")
			}
		})
	}
}

func TestReplacedChoiceFails(t *testing.T) {
	global, cases := loadCorpus(t)
	c := cases["openai-chat/openai-compatible/nonstream-multiple-choices"]
	if c == nil {
		t.Fatal("case nonstream-multiple-choices is missing")
	}
	ref := recordedOf(t, c)
	got := cloneObservation(t, ref)
	segs, err := parsePath("client.body.choices[1]")
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := Lookup(got, "client.body.choices[1]").(map[string]any); !ok {
		t.Fatalf("the case has no second choice")
	}
	setAt(t, got, segs, "an arbitrary string")
	if v := Judge(ref, got, c.Exceptions, global.Exceptions); v.OK() {
		t.Errorf("a replaced choice passed the case")
	}
}

func TestProbeWithoutExceptionsRejectsEverything(t *testing.T) {
	_, cases := loadCorpus(t)
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			ref := recordedOf(t, c)
			if got := probeSurvivors(t, Scope{}, ref, ref, nil, nil); len(got) > 0 {
				t.Errorf("probes survived with no exceptions at: %s", strings.Join(got, ", "))
			}
		})
	}
}

func probeCase(t *testing.T, want, got Observation, c *Case, global *Global) {
	t.Helper()
	if s := probeSurvivors(t, c.ScopeOf(), want, got, c.Exceptions, global.Exceptions); len(s) > 0 {
		t.Errorf("an exception hides a corrupted value: replacing %s still passes the case", strings.Join(s, "; replacing "))
	}
}
