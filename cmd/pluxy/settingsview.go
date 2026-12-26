package main

import (
	"bytes"
	"encoding/json"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/stdotwork/pluxy/management"
)

var settingGroups = []struct{ prefix, title string }{
	{"routing", "Sharing requests"}, {"logs", "Logs"}, {"usage", "Usage history"}, {"models", "Models"}, {"update", "Updates"}, {"packages", "Extensions"},
	{"extensions", "Extensions"}, {"listen", "Reaching pluxy"}, {"management_allow_remote", "Reaching pluxy"}, {"tls", "Reaching pluxy"},
	{"cors", "Reaching pluxy"}, {"trusted_proxies", "Reaching pluxy"}, {"proxy_url", "Reaching pluxy"},
}

func settingGroup(name string) string {
	for _, g := range settingGroups {
		if inGroup(name, g.prefix) {
			return g.title
		}
	}
	return "Requests and tools"
}

func settingWords(s management.Setting, raw json.RawMessage) string {
	v := strings.TrimSpace(string(raw))
	switch v {
	case "true":
		return "on"
	case "false":
		return "off"
	case "", "null", `""`, "[]", "{}":
		return "not set"
	}
	var items []string
	if json.Unmarshal(raw, &items) == nil {
		return strings.Join(items, ", ")
	}
	n, err := strconv.ParseInt(v, 10, 64)
	switch {
	case err != nil || n == 0 || s.Unit == "":
		return shownJSON(raw, "not set")
	case s.Unit != "ms":
		return v + " " + s.Unit
	case n < 1000:
		return v + "ms"
	case n%1000 != 0:
		return strconv.FormatFloat(float64(n)/1000, 'f', -1, 64) + "s"
	}
	return shortSeconds(time.Duration(n) * time.Millisecond)
}

func shortSeconds(d time.Duration) string {
	var out []string
	for _, u := range []struct {
		size time.Duration
		mark string
	}{{24 * time.Hour, "d"}, {time.Hour, "h"}, {time.Minute, "m"}, {time.Second, "s"}} {
		if n := d / u.size; n > 0 {
			out, d = append(out, strconv.FormatInt(int64(n), 10)+u.mark), d%u.size
		}
	}
	return strings.Join(out, " ")
}

func (r settingRow) isUnset() bool {
	v := string(bytes.TrimSpace(r.Value))
	return v == "" || v == "null"
}

func (r settingRow) changed() bool {
	return !r.isUnset() && !strings.Contains(r.Name, anyExtension) && settingWords(r.Setting, r.Value) != settingWords(r.Setting, r.Default) && r.Name != "listen"
}

func (r settingRow) now() string {
	if r.isUnset() {
		return settingWords(r.Setting, r.Default)
	}
	return settingWords(r.Setting, r.Value)
}

func settingsAbout(rows []settingRow, said string) []settingRow {
	words := strings.Fields(strings.ToLower(said))
	return slices.DeleteFunc(slices.Clone(rows), func(r settingRow) bool {
		text := strings.ToLower(r.Name + " " + r.About + " " + settingGroup(r.Name))
		return slices.ContainsFunc(words, func(w string) bool { return !strings.Contains(text, w) })
	})
}

func settingLines(rows []settingRow, width int) []line {
	if len(rows) == 1 {
		return oneSettingLines(rows[0], width)
	}
	full := len(rows) <= 8
	var cells [][]line
	seen := ""
	var titles []string
	for _, r := range rows {
		if g := settingGroup(r.Name); !slices.Contains(titles, g) {
			titles = append(titles, g)
		}
	}
	slices.SortStableFunc(rows, func(a, b settingRow) int {
		return slices.Index(titles, settingGroup(a.Name)) - slices.Index(titles, settingGroup(b.Name))
	})
	size, valued := 0, 0
	for _, r := range rows {
		size, valued = max(size, textWidth(r.Name)), max(valued, min(textWidth(r.now()), 24))
	}
	stacked := full && width < 70
	for _, r := range rows {
		if g := settingGroup(r.Name); g != seen {
			seen = g
			cells = append(cells, []line{toned(strong, g)})
		}
		value := toned(quiet, cutText(r.now(), 24))
		if r.changed() {
			value = toned(accent, cutText(r.now(), 24))
		}
		about := toned(quiet, settingAboutLine(r.Setting))
		if !full {
			short, _, _ := strings.Cut(firstSentence(settingAboutLine(r.Setting)), ";")
			about = toned(quiet, strings.TrimSuffix(short, ".")).cut(max(width-size-valued-6, 24))
		}
		if stacked {
			cells = append(cells, []line{text("  " + r.Name), value})
			for _, l := range about.wrap(width - 4) {
				cells = append(cells, []line{append(text("    "), l...)})
			}
			continue
		}
		cells = append(cells, []line{text("  " + r.Name), value, about})
	}
	out := fitGrid([]column{{min: 20}, {min: 8}, {min: 24, drop: 1, wraps: full}}, cells, width)
	out = append(out, nil)
	if slices.ContainsFunc(rows, settingRow.changed) {
		out = append(out, toned(quiet, "A value in ").say(accent, "this colour").say(quiet, " is not the one pluxy starts with.").cut(width))
	}
	return append(append(out, hint("One setting: ", "pluxy settings <name or word>").cut(width)), hint("Change it: ", "pluxy settings set <name>=<value>").cut(width))
}

func oneSettingLines(r settingRow, width int) []line {
	out := append(toned(strong, r.Name).say(plainTone, "  ").say(accent, r.now()).wrap(width), toned(plainTone, settingAboutLine(r.Setting)).wrap(width)...)
	out = append(out, nil)
	facts := [][2]string{{"Can be", strings.Join(r.Values, ", ")}}
	switch {
	case r.Type == "boolean":
		facts[0][1] = "on, off"
	case r.Unit == "ms":
		facts[0][1] = "a time, such as 30s or 5m"
	case r.Type == "list" && len(r.Values) == 0:
		facts[0][1] = "one or more, with commas between"
	case r.Unit != "" && len(r.Values) == 0:
		facts[0][1] = "a number of " + r.Unit
	}
	if r.changed() {
		facts = append(facts, [2]string{"Starts as", settingWords(r.Setting, r.Default)})
	}
	if lines := factLines(facts, width); len(lines) > 0 {
		out = append(append(out, lines...), nil)
	}
	out = append(out, hint("Change it: ", "pluxy settings set "+r.Name+"=<value>").cut(width))
	if r.changed() {
		out = append(out, hint("Put it back: ", "pluxy settings set "+r.Name+"=null").cut(width))
	}
	return out
}

func friendlyValue(s *management.Setting, text string) (json.RawMessage, bool) {
	if s == nil {
		return nil, false
	}
	switch said := strings.ToLower(strings.TrimSpace(text)); {
	case s.Type == "boolean" && slices.Contains([]string{"on", "yes"}, said):
		return json.RawMessage("true"), true
	case s.Type == "boolean" && slices.Contains([]string{"off", "no"}, said):
		return json.RawMessage("false"), true
	case s.Unit == "ms" && said != "":
		if days, ok := strings.CutSuffix(said, "d"); ok {
			if n, err := strconv.ParseInt(days, 10, 32); err == nil && n >= 0 {
				return json.RawMessage(strconv.FormatInt(n*24*60*60*1000, 10)), true
			}
		}
		if _, err := strconv.ParseFloat(said, 64); err == nil {
			return nil, false
		}
		if d, err := time.ParseDuration(said); err == nil && d >= 0 {
			return json.RawMessage(strconv.FormatInt(d.Milliseconds(), 10)), true
		}
	}
	return nil, false
}
