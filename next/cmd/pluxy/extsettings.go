package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/stdotwork/pluxy/next/internal/extconfig"
	"github.com/stdotwork/pluxy/next/management"
)

type extSettingsReply struct {
	Schema json.RawMessage            `json:"schema"`
	Values map[string]json.RawMessage `json:"values"`
	Set    []string                   `json:"set"`
}

var extSettingsCommand = command{words: "ext settings", args: []string{"package", "name=value"}, optional: true, more: true,
	routes:  []string{"GET /extensions/{publisher}/{name}/config", "PATCH /extensions/{publisher}/{name}/config"},
	summary: "a package's settings, or change them with name=value (name= clears one; name=- reads the value from standard input)",
	run:     runExtSettings}

func extSettingsPath(id string) string {
	return "/extensions" + strings.TrimPrefix(management.PackagePath(id), "/packages") + "/config"
}

func runExtSettings(x *invocation) error {
	id := x.args[0]
	if publisher, name, ok := strings.Cut(id, "/"); !ok || publisher == "" || name == "" || strings.Contains(name, "/") {
		return usageError{fmt.Sprintf("%q is not a package ID: write it as publisher/name, as pluxy ext list shows it", id)}
	}
	pairs := x.args[1:]
	given := map[string]string{}
	var order []string
	for _, pair := range pairs {
		name, value, ok := strings.Cut(pair, "=")
		if !ok || name == "" {
			return usageError{fmt.Sprintf("%q is not name=value: name a setting as pluxy ext settings %s prints it", pair, id)}
		}
		if _, dup := given[name]; dup {
			return usageError{fmt.Sprintf("%q is given twice: give each setting once", name)}
		}
		given[name] = value
		order = append(order, name)
	}
	if len(pairs) == 0 {
		var r extSettingsReply
		return x.call(http.MethodGet, extSettingsPath(id), nil, nil, &r, func() { printExtSettings(x, r) })
	}
	var current extSettingsReply
	if _, err := x.client.Call(x.ctx, http.MethodGet, extSettingsPath(id), nil, nil, &current); err != nil {
		return err
	}
	schema, err := extconfig.Parse(current.Schema)
	if err != nil {
		return fmt.Errorf("core sent a settings schema pluxy cannot read: %w", err)
	}
	values := map[string]json.RawMessage{}
	var lines *lineReader
	defer func() {
		if lines != nil {
			lines.close()
		}
	}()
	for _, name := range order {
		text := given[name]
		field, known := schema.Field(name)
		switch {
		case text == "":
			values[name] = json.RawMessage("null")
			continue
		case text == "-":
			if lines == nil {
				lines = newLineReader(x.stdin, x.terminal(), x.stderr)
			}
			line, err := x.settingLine(lines, name, field, known)
			if err != nil {
				return err
			}
			text = line
		}
		values[name] = settingValue(field, known, text)
	}
	var r extSettingsReply
	return x.call(http.MethodPatch, extSettingsPath(id), nil, map[string]any{"values": values}, &r, func() { printExtSettings(x, r) })
}

func (x *invocation) settingLine(lines *lineReader, name string, f extconfig.Field, known bool) (string, error) {
	if x.json && x.tty {
		return "", usageError{fmt.Sprintf("with --json nothing is asked on a terminal: write the value of %s on standard input", name)}
	}
	if known && f.WriteOnly {
		if err := lines.hide(name, "write it on standard input from a pipe or a file instead of this terminal"); err != nil {
			return "", err
		}
	} else {
		lines.show()
	}
	if x.prompts() {
		x.eprintf("%s: ", x.errCell(name))
	}
	r, err := lines.next(x.ctx)
	if err != nil {
		return "", err
	}
	if lines.hidden() || x.prompts() {
		x.eprintf("\n")
	}
	lines.show()
	switch {
	case !r.ok:
		return "", usageError{fmt.Sprintf("%s=- reads a line from standard input, which had none", name)}
	case r.tooLong:
		return "", usageError{fmt.Sprintf("the value of %s is longer than the %d bytes pluxy reads", name, maxInputValue)}
	case r.text == "":
		return "", usageError{fmt.Sprintf("the line for %s was empty: write %s= to clear it", name, name)}
	}
	return r.text, nil
}

func settingValue(f extconfig.Field, known bool, text string) json.RawMessage {
	if known {
		switch f.Type {
		case "integer", "number":
			if json.Valid([]byte(text)) && strings.ContainsAny(text[:1], "-0123456789") {
				return json.RawMessage(text)
			}
		case "boolean":
			if text == "true" || text == "false" {
				return json.RawMessage(text)
			}
		}
	}
	b, _ := json.Marshal(text)
	return b
}

func printExtSettings(x *invocation, r extSettingsReply) {
	schema, err := extconfig.Parse(r.Schema)
	if err != nil {
		x.eprintf("core sent a settings schema pluxy cannot read: %s\n", x.errCell(err.Error()))
		return
	}
	rows := [][]string{{"NAME", "TYPE", "VALUE", "ABOUT"}}
	for _, f := range schema.Fields {
		rows = append(rows, []string{f.Name, f.Type, settingShown(f, r), dash(settingAbout(f))})
	}
	x.table(rows)
}

func settingShown(f extconfig.Field, r extSettingsReply) string {
	if f.WriteOnly {
		if slices.Contains(r.Set, f.Name) {
			return "(set)"
		}
		return "(not set)"
	}
	raw, ok := r.Values[f.Name]
	if !ok || string(bytes.TrimSpace(raw)) == "null" {
		return "-"
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return dash(s)
	}
	return string(bytes.TrimSpace(raw))
}

func settingAbout(f extconfig.Field) string {
	about := f.Title
	if f.Description != "" {
		if about != "" {
			about += ": "
		}
		about += f.Description
	}
	if f.Required {
		about += " (required)"
	}
	return about
}
