package rawjson

import (
	"bytes"
	"encoding/json"
	"maps"
	"slices"

	"github.com/stdotwork/pluxy/sdk/llm"
)

type fieldRule func(v json.RawMessage, path string) (lost []string)

type fieldRules map[string]fieldRule

func (r fieldRules) lost(m map[string]json.RawMessage, path string) []string {
	var lost []string
	for _, k := range slices.Sorted(maps.Keys(m)) {
		v, at := m[k], Join(path, k)
		if isNullValue(v) {
			continue
		}
		if rule := r[k]; rule != nil {
			lost = append(lost, rule(v, at)...)
		} else {
			lost = append(lost, at)
		}
	}
	return lost
}

func (r fieldRules) object(v json.RawMessage, path string) []string {
	m := Object(v)
	if m == nil {
		return []string{path}
	}
	return r.lost(m, path)
}

func (r fieldRules) with(field string, rule fieldRule) fieldRules {
	out := maps.Clone(r)
	out[field] = rule
	return out
}

func fieldsAt(path string) fieldRule {
	return func(v json.RawMessage, _ string) []string { return fieldRules{}.object(v, path) }
}

func kept(json.RawMessage, string) []string { return nil }

func keptIf(carried bool, harmless func(json.RawMessage) bool) fieldRule {
	return func(v json.RawMessage, path string) []string {
		if carried || harmless(v) {
			return nil
		}
		return []string{path}
	}
}

func keptIfString(ok func(string) bool) fieldRule {
	return keptIf(false, func(v json.RawMessage) bool {
		var s string
		return json.Unmarshal(v, &s) == nil && ok(s)
	})
}

func never(json.RawMessage) bool { return false }

func isTrue(v json.RawMessage) bool {
	var b bool
	return json.Unmarshal(v, &b) == nil && b
}

func isApproximateOrEmpty(s string) bool { return s == "" || s == "approximate" }

func isCountryOrEmpty(s string) bool { return s == "" || IsCountryCode(s) }

func isNullValue(raw json.RawMessage) bool {
	t := bytes.TrimSpace(raw)
	return len(t) == 0 || bytes.Equal(t, []byte("null"))
}

func isEmptyArray(raw json.RawMessage) bool {
	var a []json.RawMessage
	return json.Unmarshal(raw, &a) == nil && len(a) == 0
}

func isEmptyString(raw json.RawMessage) bool {
	var s string
	return json.Unmarshal(raw, &s) == nil && s == ""
}

func toolPath(t llm.Tool, fallback string) string {
	if t.Origin != nil && t.Origin.Path != "" {
		return t.Origin.Path
	}
	return fallback
}

func originObject(t llm.Tool) (map[string]json.RawMessage, string) {
	if t.Origin == nil || len(t.Origin.Raw) == 0 {
		return nil, ""
	}
	return Object(t.Origin.Raw), t.Origin.Format
}

func toolLosses(target string, paths []string) []llm.Loss {
	var losses []llm.Loss
	for _, p := range paths {
		losses = append(losses, llm.Loss{Kind: llm.LossDropped, Path: p, Detail: "no place for it in " + target})
	}
	return losses
}
