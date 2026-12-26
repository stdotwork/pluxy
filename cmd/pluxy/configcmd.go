package main

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/stdotwork/pluxy/internal/private"
	"github.com/stdotwork/pluxy/management"
)

func runConfigHistory(x *invocation) error {
	var h management.ConfigHistory
	return x.call(http.MethodGet, "/config/history", nil, nil, &h, func() {
		if len(h.Entries) > 0 && x.draw(func(width int) []line { return x.around(true, false).historyLines(h.Entries, width) }) {
			return
		}
		if len(h.Entries) == 0 {
			x.printf("No config revisions are kept yet.\n")
			return
		}
		rows := [][]string{{"ID", "WHAT", "WHEN", "BY", "CHANGED", "WHY"}}
		for _, e := range h.Entries {
			id := strconv.FormatUint(e.ID, 10)
			if e.Current {
				id += " *"
			}
			rows = append(rows, []string{id, x.cell(historyWhat(e.Kind, e.Account)), e.At.Local().Format(time.DateTime), historyBy(e.By), dash(x.cell(strings.Join(e.Sections, ","))), x.cell(e.Why)})
		}
		x.table(rows)
		x.printf("\n* is what is in use now: the config file, each account's settings and the appearance. pluxy config restore <id> puts a revision back.\n")
	})
}

var historyByWords = map[string]string{
	"cli":   "pluxy command",
	"panel": "panel",
	"app":   "app",
	"api":   "another program",
	"file":  "file edited by hand",
	"start": "file read at start",
}

func historyWhat(kind, account string) string {
	switch kind {
	case management.HistoryAccount:
		return "account " + account
	case management.HistoryAppearance:
		return "appearance"
	}
	return "config file"
}

func historyBy(code string) string {
	if w, ok := historyByWords[code]; ok {
		return w
	}
	return "pluxy"
}

func revisionID(arg string) (string, error) {
	id, err := strconv.ParseUint(arg, 10, 64)
	if err != nil {
		return "", usageError{fmt.Sprintf("%q is not a config revision number: pluxy config history lists them", arg)}
	}
	return strconv.FormatUint(id, 10), nil
}

func runConfigHistoryShow(x *invocation) error {
	id, err := revisionID(x.args[0])
	if err != nil {
		return err
	}
	var v management.ConfigHistoryVersion
	return x.call(http.MethodGet, "/config/history/"+id, nil, nil, &v, func() {
		if stdoutIsTerminal(x.stdout) {
			_ = writeEscapedText(x.stdout, []byte(v.Content))
		} else {
			x.printf("%s", v.Content)
		}
		if !strings.HasSuffix(v.Content, "\n") {
			x.printf("\n")
		}
	})
}

func runConfigRestore(x *invocation) error {
	id, err := revisionID(x.args[0])
	if err != nil {
		return err
	}
	var r management.ConfigRestored
	return x.call(http.MethodPost, "/config/history/"+id+"/restore", nil, nil, &r, func() {
		what := historyWhat(r.Kind, r.Account)
		switch {
		case !r.Changed && r.Kind == management.HistoryAccount:
			x.printf("revision %d is what %s has now; nothing changed\n", r.Restored, x.cell(what))
		case !r.Changed && r.Kind == management.HistoryAppearance:
			x.printf("revision %d is the appearance now; nothing changed\n", r.Restored)
		case !r.Changed:
			x.printf("config revision %d is what core runs already; nothing changed\n", r.Restored)
		case r.Kind == management.HistoryAccount:
			x.printf("revision %d of %s is back (its sign-in, keys and other secrets stay as they are now)\n", r.Restored, x.cell(what))
		case r.Kind == management.HistoryAppearance:
			x.printf("revision %d of the appearance is back\n", r.Restored)
		default:
			x.printf("config revision %d is back (client, quota and agent keys and the management key stay as they are now)\n", r.Restored)
		}
		for _, n := range r.Notes {
			x.printf("  %s\n", x.cell(n))
		}
	})
}

func readConfigInput(x *invocation) ([]byte, error) {
	if x.args[0] == "-" {
		return io.ReadAll(x.stdin)
	}
	text, err := private.ReadFile(x.args[0])
	return text, missingFile(err, x.args[0], "a config file")
}

func runConfigValidate(x *invocation) error {
	text, err := readConfigInput(x)
	if err != nil {
		return err
	}
	var r struct {
		Valid   bool     `json:"valid"`
		Error   string   `json:"error"`
		Notices []string `json:"notices"`
	}
	body, err := x.client.Call(x.ctx, http.MethodPost, "/config/validate", nil, map[string]string{"content": string(text)}, &r)
	if err != nil {
		return err
	}
	if x.json {
		if _, err := x.stdout.Write(body); err != nil {
			return err
		}
	} else if r.Valid {
		x.printf("valid\n")
		for _, n := range r.Notices {
			x.printf("note: %s\n", x.cell(n))
		}
	}
	if !r.Valid {
		return errors.New("config is not valid: " + r.Error)
	}
	return nil
}

func runConfigApply(x *invocation) error {
	text, err := readConfigInput(x)
	if err != nil {
		return err
	}
	var c management.Config
	return x.call(http.MethodPut, "/config", nil, map[string]string{"content": string(text)}, &c, func() {
		if c.Hash != "" {
			x.printf("config applied (%s)\n", x.cell(c.Hash))
			return
		}
		x.printf("config applied\n")
	})
}

func runAppearance(x *invocation) error {
	var a management.Appearance
	return x.call(http.MethodGet, "/appearance", nil, nil, &a, func() { printAppearance(x, a) })
}

func printAppearance(x *invocation, a management.Appearance) {
	rows := [][]string{{"NAME", "VALUE"},
		{"theme", dash(x.cell(a.Theme))},
		{"mode", dash(a.Mode)},
		{"plans", dash(a.Plans)},
		{"density", dash(a.Density)}}
	for _, name := range []string{"frame", "nav", "list", "detail", "width", "tabs"} {
		rows = append(rows, []string{"layout." + name, dash(a.Layout[name])})
	}
	x.table(rows)
}

func runAppearanceSet(x *invocation) error {
	body := map[string]any{}
	layout := map[string]any{}
	for _, pair := range x.args {
		name, value, ok := strings.Cut(pair, "=")
		if !ok || name == "" {
			return usageError{fmt.Sprintf("%q is not name=value: name an appearance setting as pluxy appearance prints it, such as mode=dark", pair)}
		}
		if value == "null" {
			value = ""
		}
		switch option, isLayout := strings.CutPrefix(name, "layout."); {
		case isLayout:
			layout[option] = value
		case name == "theme", name == "mode", name == "plans", name == "density":
			body[name] = value
		default:
			return usageError{fmt.Sprintf("%q is not an appearance setting: they are theme, mode, plans, density and layout.<option>; pluxy appearance lists them", name)}
		}
	}
	if len(layout) > 0 {
		body["layout"] = layout
	}
	var a management.Appearance
	return x.call(http.MethodPatch, "/appearance", nil, body, &a, func() { printAppearance(x, a) })
}
