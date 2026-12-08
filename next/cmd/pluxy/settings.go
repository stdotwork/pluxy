package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strings"

	"github.com/stdotwork/pluxy/next/management"
)

func runSettings(x *invocation) error {
	var s management.Settings
	return x.call(http.MethodGet, "/settings", nil, nil, &s, func() { printFlat(x, s) })
}

func printFlat(x *invocation, v any) {
	b, _ := json.Marshal(v)
	d := json.NewDecoder(bytes.NewReader(b))
	d.UseNumber()
	var tree any
	if d.Decode(&tree) != nil {
		return
	}
	var rows [][]string
	var walk func(prefix string, t any)
	walk = func(prefix string, t any) {
		switch t := t.(type) {
		case map[string]any:
			for k, v := range t {
				walk(strings.TrimPrefix(prefix+"."+k, "."), v)
			}
		case []any:
			if len(t) == 0 {
				rows = append(rows, []string{prefix, "[]"})
			}
			for i, v := range t {
				walk(fmt.Sprintf("%s[%d]", prefix, i), v)
			}
		case nil:
			rows = append(rows, []string{prefix, "null"})
		default:
			rows = append(rows, []string{prefix, fmt.Sprint(t)})
		}
	}
	walk("", tree)
	sort.Slice(rows, func(i, j int) bool { return rows[i][0] < rows[j][0] })
	x.table(rows)
}

func runSettingsSet(x *invocation) error {
	body := map[string]any{}
	for _, pair := range x.args {
		name, value, ok := strings.Cut(pair, "=")
		if !ok || name == "" {
			return usageError{fmt.Sprintf("%q is not name=value: name a setting as pluxy settings prints it, such as observability.logs.logging-to-file=true", pair)}
		}
		var raw json.RawMessage
		if json.Valid([]byte(value)) {
			raw = json.RawMessage(value)
		} else {
			raw, _ = json.Marshal(value)
		}
		if err := nestSetting(body, name, raw); err != nil {
			return err
		}
	}
	var s management.Settings
	return x.call(http.MethodPatch, "/settings", nil, body, &s, func() { printFlat(x, s) })
}

func nestSetting(body map[string]any, name string, value json.RawMessage) error {
	parts := strings.Split(name, ".")
	node := body
	for i, part := range parts {
		if part == "" {
			return usageError{fmt.Sprintf("%q is not a setting's name: its parts between dots cannot be empty", name)}
		}
		if i == len(parts)-1 {
			if _, taken := node[part]; taken {
				return usageError{fmt.Sprintf("%q is given twice, or also as a part of another name", name)}
			}
			node[part] = value
			return nil
		}
		next, ok := node[part].(map[string]any)
		if !ok {
			if _, taken := node[part]; taken {
				return usageError{fmt.Sprintf("%q is given twice, or also as a part of another name", name)}
			}
			next = map[string]any{}
			node[part] = next
		}
		node = next
	}
	return nil
}
