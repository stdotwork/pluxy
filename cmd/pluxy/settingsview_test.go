package main

import (
	"bytes"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/management"
)

func TestSettingsTakePlainWords(t *testing.T) {
	wait := &management.Setting{Name: "routing.max_wait_ms", Type: "integer", Unit: "ms"}
	file := &management.Setting{Name: "logs.to_file", Type: "boolean"}
	days := &management.Setting{Name: "usage.keep_days", Type: "integer", Unit: "days"}
	word := &management.Setting{Name: "drop_policy", Type: "string"}
	for _, c := range []struct {
		s          *management.Setting
		said, want string
	}{
		{wait, "30s", "30000"}, {wait, "1.5h", "5400000"}, {wait, "2d", "172800000"}, {wait, "250", "250"}, {wait, "0", "0"}, {wait, "null", "null"}, {wait, "-5s", `"-5s"`}, {wait, "soon", `"soon"`},
		{file, "on", "true"}, {file, "Off", "false"}, {file, "yes", "true"}, {file, "true", "true"},
		{days, "30d", `"30d"`}, {word, "on", `"on"`}, {nil, "on", `"on"`},
	} {
		if got := string(settingJSON(c.s, c.said)); got != c.want {
			t.Errorf("%v=%s sends %s, want %s", c.s, c.said, got, c.want)
		}
	}
	for raw, want := range map[string]string{"0": "0", "250": "250ms", "1500": "1.5s", "90000": "1m 30s", "3600000": "1h", "null": "not set"} {
		if got := settingWords(*wait, json.RawMessage(raw)); got != want {
			t.Errorf("%s ms reads %q, want %q", raw, got, want)
		}
	}
}

func TestSettingsAreFoundByWordAndFitTheTerminal(t *testing.T) {
	row := func(name, kind, about, value, normal string) settingRow {
		return settingRow{Setting: management.Setting{Name: name, Type: kind, About: about, Default: json.RawMessage(normal)}, Value: json.RawMessage(value), set: true}
	}
	rows := []settingRow{
		row("routing.request_retry", "integer", "Extra rounds over every account when all of them fail.", "2", "null"),
		row("logs.to_file", "boolean", "Also writes core's log to logs/main.log.", "false", "false"),
		row("listen", "string", "The address pluxy serves on.", `"127.0.0.1:7589"`, "null"),
	}
	if got := settingsAbout(rows, "account FAIL"); len(got) != 1 || got[0].Name != "routing.request_retry" {
		t.Errorf("a word finds %v", got)
	}
	if got := settingsAbout(rows, "nonsense"); len(got) != 0 {
		t.Errorf("nonsense finds %v", got)
	}
	for _, width := range []int{40, 100} {
		all, one := settingLines(rows, width), settingLines(rows[:1], width)
		for _, l := range append(all, one...) {
			if l.width() > width {
				t.Errorf("at %d: %q is %d wide", width, l.plain(), l.width())
			}
		}
		if s := plainLines(all); !strings.Contains(s, "logs.to_file") || !strings.Contains(s, "off") || !strings.Contains(s, "Also writes") {
			t.Errorf("at %d:\n%s", width, s)
		}
		if s := plainLines(one); !strings.Contains(s, "Put it back") {
			t.Errorf("a changed setting at %d does not say how to go back:\n%s", width, s)
		}
	}
	if rows[1].changed() || rows[2].changed() || !rows[0].changed() {
		t.Errorf("changed: %v %v %v, want only the first", rows[0].changed(), rows[1].changed(), rows[2].changed())
	}
}

func TestABareGroupShowsItsListOnATerminal(t *testing.T) {
	var out bytes.Buffer
	if got := listOfGroup("key", nil, &out); got != nil {
		t.Errorf("piped, pluxy key runs %v instead of its help", got)
	}
	if got := listOfGroup("settings", []string{"retry"}, &out); !slices.Equal(got, []string{"settings", "list", "retry"}) {
		t.Errorf("pluxy settings retry runs %v", got)
	}
	onTerminal(t, 80)
	for group, want := range map[string]int{"key": 2, "key quota": 3, "settings": 2, "home": 0, "config": 0} {
		if got := listOfGroup(group, nil, &out); len(got) != want {
			t.Errorf("on a terminal pluxy %s runs %v", group, got)
		}
	}
	if got := listOfGroup("key", []string{"--help"}, &out); got != nil {
		t.Errorf("pluxy key --help runs %v", got)
	}
}
