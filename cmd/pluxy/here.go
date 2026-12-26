package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/stdotwork/pluxy/management"
)

const hereWait = 5 * time.Second

func runHere(stdout, stderr io.Writer, getenv func(string) string) int {
	t, err := findCore(where{getenv: getenv, useApp: true})
	switch {
	case errors.As(err, new(noConfigError)):
		greet(stdout, getenv)
		return exitOK
	case err == nil && t.notStarted:
		notRunningHere(stdout, getenv, t)
		return exitUnreachable
	case err == nil && t.missingKey() == nil:
		ctx, stop := context.WithTimeout(context.Background(), hereWait)
		defer stop()
		client := &management.Client{URL: t.url, Key: t.key, HTTP: t.http}
		if _, err := client.Call(ctx, http.MethodGet, "/status", nil, nil, nil); management.IsUnreachable(err) {
			notRunningHere(stdout, getenv, t)
			return exitUnreachable
		}
	}
	return runCLI([]string{"status", "--watch"}, stdout, stderr, getenv)
}

type commandRow struct{ command, does string }

func commandLines(rows []commandRow, width int) []line {
	wide := 0
	for _, r := range rows {
		wide = max(wide, textWidth(r.command))
	}
	return commandRowLines(rows, wide, width)
}

func commandRowLines(rows []commandRow, wide, width int) []line {
	var out []line
	for _, r := range rows {
		name := toned(accent, "  "+r.command)
		if textWidth(r.command) > wide {
			out, name = append(out, name.cut(width)), nil
		}
		for _, l := range text(r.does).wrap(max(20, width-wide-5)) {
			out = append(out, append(name.say(plainTone, strings.Repeat(" ", wide+5-name.width())), l...))
			name = nil
		}
	}
	return out
}

func greet(w io.Writer, getenv func(string) string) {
	s := screenOf(w, getenv)
	if !s.drawn() {
		welcome(w)
		return
	}
	lines := append(line{{text: "pluxy", tone: strong}, {text: " puts your AI accounts behind one local address, for your coding tools and apps."}}.wrap(s.width), nil)
	lines = append(lines, commandLines([]commandRow{
		{"pluxy setup", "start here: it starts pluxy, adds your accounts and connects your coding tools"},
		{"pluxy serve", "or run it in this terminal until Ctrl-C"},
		{"pluxy help", "every command"},
	}, s.width)...)
	for _, l := range lines {
		fmt.Fprintln(w, strings.TrimRight(s.render(l), " "))
	}
}

func notRunningHere(w io.Writer, getenv func(string) string, t target) {
	s := screenOf(w, getenv)
	say := func(l line) { fmt.Fprintln(w, strings.TrimRight(s.render(l), " ")) }
	switch t.urlFrom {
	case fromConfig, "":
		say(line{{text: "○ ", tone: bad}, {text: "pluxy is not running", tone: strong}})
	default:
		say(line{{text: "○ ", tone: bad}, {text: "No pluxy answers at " + t.url, tone: strong}, {text: "  the address in " + t.urlFrom, tone: quiet}})
		say(nil)
		say(line{{text: "Check that it runs on that computer, or take the address out to use the pluxy here."}})
		return
	}
	say(nil)
	if t.configFrom == fromApp {
		say(line{{text: "Open the pluxy app: it runs pluxy for you."}})
		return
	}
	for _, l := range commandLines([]commandRow{
		{"pluxy start", "start it in the background"},
		{"pluxy setup", "start it, and see what is left to set up"},
		{"pluxy doctor", "find out why it stopped"},
		{"pluxy serve", "run it in this terminal until Ctrl-C"},
	}, s.width) {
		say(l)
	}
}
