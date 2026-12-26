package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/stdotwork/pluxy/internal/configdoc"
	"github.com/stdotwork/pluxy/management"
)

const anyExtension = "<id>"

type settingRow struct {
	management.Setting
	Value json.RawMessage `json:"value"`
	set   bool
}

type settingsListReply struct {
	Settings []settingRow `json:"settings"`
	Hash     string       `json:"hash,omitempty"`
}

func (x *invocation) settingsNow() ([]management.Setting, map[string]any, error) {
	var values map[string]any
	if _, err := x.client.Call(x.ctx, http.MethodGet, "/settings", nil, nil, &values); err != nil {
		return nil, nil, err
	}
	var schema management.SettingsSchema
	if _, err := x.client.Call(x.ctx, http.MethodGet, "/settings/schema", nil, nil, &schema); err != nil {
		return nil, nil, err
	}
	return schema.Settings, values, nil
}

func settingRows(schema []management.Setting, values map[string]any) []settingRow {
	var rows []settingRow
	for _, s := range schema {
		path := strings.Split(s.Name, ".")
		at := slices.Index(path, anyExtension)
		if at < 0 {
			v, ok := valueAt(values, path)
			rows = append(rows, settingRow{Setting: s, Value: rawJSON(v, ok), set: ok})
			continue
		}
		parent, _ := valueAt(values, path[:at])
		ids, _ := parent.(map[string]any)
		found := false
		for _, id := range sortedNames(ids) {
			named := slices.Clone(path)
			named[at] = id
			v, ok := valueAt(values, named)
			if !ok {
				continue
			}
			found = true
			row := settingRow{Setting: s, Value: rawJSON(v, true), set: true}
			row.Name = strings.Join(named, ".")
			rows = append(rows, row)
		}
		if !found {
			rows = append(rows, settingRow{Setting: s, Value: json.RawMessage("null")})
		}
	}
	return rows
}

func unsetExtensionSetting(schema []management.Setting, name string) (settingRow, bool) {
	path, err := settingPath(name)
	if err != nil {
		return settingRow{}, false
	}
	s := findSetting(schema, path)
	if s == nil || !slices.Contains(strings.Split(s.Name, "."), anyExtension) {
		return settingRow{}, false
	}
	row := settingRow{Setting: *s, Value: json.RawMessage("null")}
	row.Name = name
	return row, true
}

func sortedNames(m map[string]any) []string {
	names := make([]string, 0, len(m))
	for k := range m {
		names = append(names, k)
	}
	slices.Sort(names)
	return names
}

func valueAt(values any, path []string) (any, bool) {
	v := values
	for _, k := range path {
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

func rawJSON(v any, ok bool) json.RawMessage {
	if !ok {
		return json.RawMessage("null")
	}
	b, err := json.Marshal(v)
	if err != nil {
		return json.RawMessage("null")
	}
	return b
}

func shownJSON(raw json.RawMessage, unset string) string {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || string(raw) == "null" {
		return unset
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		if s == "" {
			return `""`
		}
		return s
	}
	return string(raw)
}

func settingType(s management.Setting) string {
	t := s.Type
	if len(s.Values) > 0 {
		t = strings.Join(s.Values, "|")
	}
	if s.Unit != "" {
		t += ", " + s.Unit
	}
	return t
}

func settingAboutLine(s management.Setting) string {
	about := s.About
	if s.Restart {
		about += " Used after a restart."
	}
	if s.Home != "" {
		about = "Managed on your home " + s.Home + ". " + about
	}
	return about
}

func runSettings(x *invocation) error {
	schema, values, err := x.settingsNow()
	if err != nil {
		return err
	}
	rows := settingRows(schema, values)
	if len(x.args) > 0 {
		prefix := x.args[0]
		if name, _, ok := strings.Cut(prefix, "="); ok {
			return usageError{"pluxy settings shows settings; to change " + name + ", run: pluxy settings set " + quoteArg(prefix)}
		}
		all := rows
		rows = slices.DeleteFunc(slices.Clone(rows), func(r settingRow) bool { return !inGroup(r.Name, prefix) && !inGroup(r.Setting.Name, prefix) })
		if len(rows) == 0 {
			rows = settingsAbout(all, prefix)
		}
		if len(rows) == 0 {
			return usageError{configdoc.UnknownSettings([]string{prefix})}
		}
	}
	if x.json {
		hash, _ := values["hash"].(string)
		b, err := json.MarshalIndent(settingsListReply{Settings: rows, Hash: hash}, "", "  ")
		if err != nil {
			return err
		}
		return x.writeBody(b)
	}
	if x.draw(func(width int) []line { return settingLines(rows, width) }) {
		return nil
	}
	table := [][]string{{"NAME", "VALUE", "DEFAULT", "TYPE", "ABOUT"}}
	for _, r := range rows {
		table = append(table, []string{r.Name, shownJSON(r.Value, "-"), shownJSON(r.Default, "-"), settingType(r.Setting), settingAboutLine(r.Setting)})
	}
	x.table(table)
	return nil
}

func inGroup(name, prefix string) bool {
	return name == prefix || strings.HasPrefix(name, strings.TrimSuffix(prefix, ".")+".")
}

func runSettingsGet(x *invocation) error {
	schema, values, err := x.settingsNow()
	if err != nil {
		return err
	}
	rows := settingRows(schema, values)
	var unknown []string
	var picked []settingRow
	for _, name := range x.args {
		i := slices.IndexFunc(rows, func(r settingRow) bool { return r.Name == name })
		if i >= 0 {
			picked = append(picked, rows[i])
			continue
		}
		if row, ok := unsetExtensionSetting(schema, name); ok {
			picked = append(picked, row)
			continue
		}
		unknown = append(unknown, name)
	}
	if len(unknown) > 0 {
		return usageError{configdoc.UnknownSettings(unknown)}
	}
	if x.json {
		out := map[string]json.RawMessage{}
		for _, r := range picked {
			out[r.Name] = r.Value
		}
		b, err := json.MarshalIndent(out, "", "  ")
		if err != nil {
			return err
		}
		return x.writeBody(b)
	}
	if len(picked) == 1 {
		x.printf("%s\n", x.cell(shownJSON(picked[0].Value, "")))
		return nil
	}
	table := [][]string{}
	for _, r := range picked {
		table = append(table, []string{r.Name, shownJSON(r.Value, "-")})
	}
	x.table(table)
	return nil
}

func runSettingsSet(x *invocation) error {
	var schema management.SettingsSchema
	if _, err := x.client.Call(x.ctx, http.MethodGet, "/settings/schema", nil, nil, &schema); err != nil {
		return err
	}
	body := map[string]any{}
	var names []string
	for _, pair := range x.args {
		name, value, ok := strings.Cut(pair, "=")
		if !ok || name == "" {
			return usageError{fmt.Sprintf("%q is not name=value: name a setting as pluxy settings list prints it, such as logs.to_file=true", pair)}
		}
		path, err := settingPath(name)
		if err != nil {
			return err
		}
		if err := nestSetting(body, name, path, settingJSON(findSetting(schema.Settings, path), value)); err != nil {
			return err
		}
		names = append(names, name)
	}
	var after map[string]any
	return x.call(http.MethodPatch, "/settings", nil, body, &after, func() {
		table := [][]string{}
		for _, name := range names {
			path, _ := settingPath(name)
			v, ok := valueAt(after, path)
			table = append(table, []string{name, shownJSON(rawJSON(v, ok), "-")})
		}
		x.table(table)
		var notes settingsNotes
		if b, err := json.Marshal(after); err == nil && json.Unmarshal(b, &notes) == nil {
			_, listenSet := body["listen"]
			printSettingsNotes(x, notes, listenSet)
		}
	})
}

type settingsNotes struct {
	Listen             string                   `json:"listen"`
	ListenAfterRestart string                   `json:"listen_after_restart"`
	TLS                management.TLSSettings   `json:"tls"`
	TLSAfterRestart    *management.TLSSettings  `json:"tls_after_restart"`
	CanRestart         bool                     `json:"can_restart"`
	StaleClients       []management.StaleClient `json:"stale_clients"`
}

func printSettingsNotes(x *invocation, s settingsNotes, listenSet bool) {
	switch {
	case s.ListenAfterRestart != "":
		x.eprintf("note: saved. Until pluxy restarts, it answers at %s.%s\n", x.errCell(s.Listen), restartAdvice(s.CanRestart))
	case s.TLSAfterRestart != nil:
		scheme := "http"
		if s.TLS.Enable {
			scheme = "https"
		}
		x.eprintf("note: saved. Until pluxy restarts, it answers over %s.%s\n", scheme, restartAdvice(s.CanRestart))
	}
	if len(s.StaleClients) > 0 {
		names := make([]string, len(s.StaleClients))
		connectable := false
		for i, c := range s.StaleClients {
			names[i] = x.errCell(c.Name)
			connectable = connectable || c.CanConnect
		}
		if connectable {
			x.eprintf("note: these tools are not set up for %s: %s. pluxy tool connect --all updates them.\n", x.errCell(s.Listen), strings.Join(names, ", "))
		} else {
			x.eprintf("note: these tools are not set up for %s: %s. Change their settings by hand.\n", x.errCell(s.Listen), strings.Join(names, ", "))
		}
	}
	if listenSet {
		x.eprintf("note: programs pluxy cannot update itself, such as T3 Code on another computer, need the new address: %s.\n", x.errCell(cmpOr(s.ListenAfterRestart, s.Listen)))
	}
}

func restartAdvice(canRestart bool) string {
	if canRestart {
		return " pluxy restart applies it now."
	}
	return " Restart pluxy to apply it."
}

func settingPath(name string) ([]string, error) {
	parts := strings.Split(name, ".")
	if parts[0] == "extensions" && len(parts) > 3 {
		parts = []string{parts[0], strings.Join(parts[1:len(parts)-1], "."), parts[len(parts)-1]}
	}
	if slices.Contains(parts, "") {
		return nil, usageError{fmt.Sprintf("%q is not a setting's name: its parts between dots cannot be empty", name)}
	}
	return parts, nil
}

func findSetting(schema []management.Setting, path []string) *management.Setting {
	for i, s := range schema {
		p := strings.Split(s.Name, ".")
		if len(p) != len(path) {
			continue
		}
		same := true
		for j := range p {
			if p[j] != path[j] && p[j] != anyExtension {
				same = false
				break
			}
		}
		if same {
			return &schema[i]
		}
	}
	return nil
}

func settingJSON(s *management.Setting, text string) json.RawMessage {
	trimmed := strings.TrimSpace(text)
	if trimmed == "null" {
		return json.RawMessage("null")
	}
	asText := func() json.RawMessage {
		b, _ := json.Marshal(text)
		return b
	}
	if v, ok := friendlyValue(s, text); ok {
		return v
	}
	if s != nil {
		switch s.Type {
		case string(configdoc.Text):
			var v string
			if json.Unmarshal([]byte(trimmed), &v) == nil {
				return json.RawMessage(trimmed)
			}
			return asText()
		case string(configdoc.List):
			if strings.HasPrefix(trimmed, "[") && json.Valid([]byte(trimmed)) {
				return json.RawMessage(trimmed)
			}
			items := []string{}
			for item := range strings.SplitSeq(text, ",") {
				if item = strings.TrimSpace(item); item != "" {
					items = append(items, item)
				}
			}
			b, _ := json.Marshal(items)
			return b
		}
	}
	if json.Valid([]byte(trimmed)) {
		return json.RawMessage(trimmed)
	}
	return asText()
}

func nestSetting(body map[string]any, name string, parts []string, value json.RawMessage) error {
	node := body
	for i, part := range parts {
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
