package main

import (
	"encoding/json"
	"flag"
	"net/http"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/stdotwork/pluxy/management"
)

func init() {
	commands = append(commands, command{words: "undo",
		routes:  []string{"GET /config/history", "GET /config/history/{id}", "POST /config/history/{id}/restore"},
		summary: "take back the newest change to the settings, an account's settings or the appearance: it says what changes and asks first; run again, it puts the change back",
		flags: func(fs *flag.FlagSet, o *opts) {
			fs.BoolVar(&o.yes, "yes", false, "take it back without asking")
		},
		run: runUndo})
}

var sectionWords = map[string]string{
	"disabled": "on or off", "disabled_until": "on or off", "label": "name", "client_keys": "client keys", "client_key_labels": "client keys",
	"routing": "how requests are shared", "listen": "address", "models": "models", "logs": "logs", "usage": "usage",
}

func sectionsText(sections []string) string {
	var out []string
	for _, s := range sections {
		if w := cmpOr(sectionWords[s], strings.ReplaceAll(s, "_", " ")); !slices.Contains(out, w) {
			out = append(out, w)
		}
	}
	return strings.Join(out, ", ")
}

func (o *overview) historyOf(e management.ConfigHistoryEntry) line {
	switch e.Kind {
	case management.HistoryAccount:
		for _, a := range o.accounts {
			if a.ID == e.Account {
				return line{swatch(slotOf("provider", a.Extension), "● "), {text: shownName(a)}}
			}
		}
		return text(e.Account + ", gone now")
	case management.HistoryAppearance:
		return text("Appearance")
	}
	return text("Settings")
}

func (o *overview) historyLines(entries []management.ConfigHistoryEntry, width int) []line {
	cols := []column{{head: "When"}, {head: "What", min: 12}, {head: "Changed", min: 14, wraps: true}, {head: "By", drop: 1}, {head: "Number", right: true}}
	var rows [][]line
	for _, e := range entries {
		changed := text(cmpOr(sectionsText(e.Sections), e.Why))
		if len(e.Sections) == 0 {
			changed = toned(quiet, "as it was before")
		}
		if e.Current {
			changed = changed.say(good, "  in use")
		}
		rows = append(rows, []line{toned(quiet, clock(e.At, o.at)), o.historyOf(e), changed, toned(quiet, historyBy(e.By)), toned(quiet, strconv.FormatUint(e.ID, 10))})
	}
	out := append(fitGrid(cols, rows, width), nil)
	return append(out, hint("Take back the newest change: ", "pluxy undo").say(quiet, "   Go back to one: ").say(accent, "pluxy config restore <number>").wrap(width)...)
}

type changedValue struct{ name, from, to string }

func leaves(at string, v any, out map[string]any) {
	m, ok := v.(map[string]any)
	if !ok || len(m) == 0 {
		if at != "" {
			out[at] = v
		}
		return
	}
	for k, v := range m {
		leaves(strings.TrimPrefix(at+"."+k, "."), v, out)
	}
}

func changedValues(now, then string) []changedValue {
	var a, b any
	if json.Unmarshal([]byte(now), &a) != nil || json.Unmarshal([]byte(then), &b) != nil {
		return nil
	}
	from, to := map[string]any{}, map[string]any{}
	leaves("", a, from)
	leaves("", b, to)
	said := func(m map[string]any, k string) string {
		v, ok := m[k]
		if !ok {
			return "not set"
		}
		if s, ok := v.(string); ok && s != "" {
			return s
		}
		raw, _ := json.Marshal(v)
		return cutText(string(raw), 40)
	}
	if (from["disabled"] == true) != (to["disabled"] == true) {
		word := map[bool]string{true: "off", false: "on"}
		now, then := word[from["disabled"] == true], word[to["disabled"] == true]
		for _, m := range []map[string]any{from, to} {
			delete(m, "disabled")
		}
		from["on or off"], to["on or off"] = now, then
	}
	var out []changedValue
	for k := range from {
		if _, ok := to[k]; !ok || !reflect.DeepEqual(from[k], to[k]) {
			out = append(out, changedValue{k, said(from, k), said(to, k)})
		}
	}
	for k := range to {
		if _, ok := from[k]; !ok {
			out = append(out, changedValue{k, said(from, k), said(to, k)})
		}
	}
	slices.SortFunc(out, func(a, b changedValue) int { return strings.Compare(a.name, b.name) })
	return out
}

func newestChange(entries []management.ConfigHistoryEntry) (change, before *management.ConfigHistoryEntry) {
	for i := range entries {
		e := &entries[i]
		if !e.Current || (change != nil && !e.At.After(change.At)) {
			continue
		}
		var last *management.ConfigHistoryEntry
		for j := range entries {
			b := &entries[j]
			if b.Kind == e.Kind && b.Account == e.Account && b.ID < e.ID && (last == nil || b.ID > last.ID) {
				last = b
			}
		}
		if last != nil {
			change, before = e, last
		}
	}
	return change, before
}

func runUndo(x *invocation) error {
	var h management.ConfigHistory
	if _, err := x.client.Call(x.ctx, http.MethodGet, "/config/history", nil, nil, &h); err != nil {
		return err
	}
	change, before := newestChange(h.Entries)
	if change == nil {
		return withNextStep{notFoundError{"pluxy keeps no earlier settings to go back to"}, "it keeps them from the first change on; pluxy config history lists them"}
	}
	var v management.ConfigHistoryVersion
	path := "/config/history/" + strconv.FormatUint(before.ID, 10)
	if _, err := x.client.Call(x.ctx, http.MethodGet, path, nil, nil, &v); err != nil {
		return err
	}
	what := x.around(true, false).historyOf(*change)
	when := clock(change.At, time.Now())
	values := changedValues(v.Now, v.Content)
	if v.Content == v.Now {
		return withNextStep{usageError{"the newest change (" + strings.TrimPrefix(what.plain(), "● ") + ", " + when + ": " + change.Why + ") is not one pluxy can take back"}, "keys and sign-ins stay as they are; pluxy config history lists the earlier changes, and pluxy config restore <number> goes back to one"}
	}
	if !x.opts.yes && !x.prompts() {
		return usageError{"pluxy undo asks before it takes a change back: add --yes to take back the newest one (" + change.Why + ")"}
	}
	if !x.json {
		x.eprintf("The newest change: %s, %s, by %s\n", x.errCell(strings.TrimPrefix(what.plain(), "● ")), when, historyBy(change.By))
		for _, c := range values {
			x.eprintf("  %s: %s now, %s before\n", x.errCell(c.name), x.errCell(c.from), x.errCell(c.to))
		}
		if len(values) == 0 {
			x.eprintf("  %s\n", x.errCell(change.Why))
		}
	}
	if !x.opts.yes && !confirm(x.stdin, x.stderr, "Take it back? [y/N]: ") {
		x.eprintf("Nothing changed.\n")
		return nil
	}
	var r management.ConfigRestored
	return x.call(http.MethodPost, path+"/restore", nil, nil, &r, func() {
		x.printf("It is as it was before. pluxy undo again puts the change back.\n")
		for _, n := range r.Notes {
			x.printf("  %s\n", x.cell(n))
		}
	})
}
