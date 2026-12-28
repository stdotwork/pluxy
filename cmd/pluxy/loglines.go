package main

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/stdotwork/pluxy/internal/core"
	"github.com/stdotwork/pluxy/internal/logfile"
	"github.com/stdotwork/pluxy/internal/server"
	"github.com/stdotwork/pluxy/internal/service"
	"github.com/stdotwork/pluxy/management"
)

const (
	logOnTerminal = 50
	logEvery      = time.Second
	offlineLines  = 1000
)

func runLogLines(x *invocation) error {
	if x.opts.limit < 0 {
		return usageError{"--limit must be 0 or greater (0 uses core's default of 1000)"}
	}
	if x.opts.follow && x.json {
		return usageError{"--follow prints text: leave out --json, or read on with --after and the reply's latest-timestamp"}
	}
	s := x.screen()
	show := &logView{x: x, s: s}
	limit := x.opts.limit
	if limit == 0 && s.drawn() {
		limit = logOnTerminal
	}
	q := url.Values{}
	if x.opts.after != "" {
		q.Set("after", x.opts.after)
	}
	if limit > 0 && !x.opts.trouble {
		q.Set("limit", strconv.Itoa(limit))
	}
	var l management.LogLines
	err := x.notRunning
	if err == nil && x.json && x.opts.trouble {
		if _, err := x.client.Call(x.ctx, http.MethodGet, "/logs", q, nil, &l); err != nil {
			return err
		}
		l.Lines = show.problemLines(l.Lines, limit)
		l.Count = len(l.Lines)
		return json.NewEncoder(x.stdout).Encode(l)
	}
	if err == nil {
		err = x.call(http.MethodGet, "/logs", q, nil, &l, func() { show.lines(l.Lines, limit) })
	}
	if x.json || err != nil && x.urlGiven {
		return err
	}
	if err != nil {
		var refused *management.APIError
		off := errors.As(err, &refused) && refused.Code == "logging_off"
		if !off && x.notRunning == nil && !management.IsUnreachable(err) {
			return err
		}
		return x.offlineLog(show, cmp.Or(limit, offlineLines), off, err)
	}
	for x.opts.follow {
		select {
		case <-x.ctx.Done():
			return x.ctx.Err()
		case <-time.After(logEvery):
		}
		q = url.Values{"after": {strconv.FormatFloat(l.Latest, 'f', -1, 64)}}
		var more management.LogLines
		if _, err := x.client.Call(x.ctx, http.MethodGet, "/logs", q, nil, &more); err != nil {
			if x.ctx.Err() != nil {
				return x.ctx.Err()
			}
			return err
		}
		if len(more.Lines) > 0 {
			show.lines(more.Lines, 0)
			l.Latest = more.Latest
		}
	}
	return nil
}

func (x *invocation) logPath() string {
	config := x.target.config
	if config == "" {
		p, _, err := serviceConfig(x)
		if err != nil {
			return ""
		}
		config = p
	}
	newest, at := "", time.Time{}
	for _, name := range []string{logfile.Main, service.ProcessFile, service.OutputFile} {
		p := filepath.Join(core.LogsDir(config), name)
		if st, err := os.Stat(p); err == nil && st.Size() > 0 && st.ModTime().After(at) {
			newest, at = p, st.ModTime()
		}
	}
	return newest
}

func (x *invocation) offlineLog(show *logView, limit int, runs bool, cause error) error {
	p := x.logPath()
	if p == "" {
		return cause
	}
	if runs {
		x.eprintf("pluxy keeps no full log: pluxy settings set logs.to_file=true turns it on. What it printed, from %s:\n", x.errCell(p))
	} else {
		x.eprintf("pluxy is not running. The last lines of %s:\n", x.errCell(p))
	}
	lines := strings.Split(service.LastLines(p, offlineLines), "\n")
	if !x.opts.trouble && len(lines) > limit {
		lines = lines[len(lines)-limit:]
	}
	show.lines(lines, limit)
	if x.opts.follow {
		return cause
	}
	return nil
}

func (x *invocation) lastFault(config string) string {
	x.target.config = config
	p := x.logPath()
	if p == "" {
		return ""
	}
	lines := strings.Split(service.LastLines(p, 40), "\n")
	for _, l := range slices.Backward(lines) {
		if e := readLogLine(l); e.level == "error" || e.level == "fatal" || e.level == "" && faultPattern.MatchString(l) {
			return strings.TrimPrefix(e.text, "pluxy: ")
		}
	}
	return ""
}

func (x *invocation) listenAddress(config string) string {
	cfg, err := server.LoadConfig(config)
	if err != nil {
		return ""
	}
	return cfg.Listen
}

var faultPattern = regexp.MustCompile(`(?i)\b(cannot|could not|failed|error|denied|in use|panic|no space)\b`)

var requestPattern = regexp.MustCompile(`^(\d{3}) \| (\S+) \| (\S+) \| (\w+ \S+) \| (\S+) \|?(.*)$`)

type logEntry struct{ day, at, level, text string }

var logPattern = regexp.MustCompile(`^\[(\d{4}-\d\d-\d\d) (\d\d:\d\d:\d\d)[.\d]*\] \[(\w+) *\] (.*)$`)

func readLogLine(l string) logEntry {
	m := logPattern.FindStringSubmatch(l)
	if m == nil {
		return logEntry{text: l}
	}
	said := strings.TrimPrefix(strings.TrimPrefix(m[4], "error: "), "warning: ")
	if r := requestPattern.FindStringSubmatch(said); r != nil {
		said = r[1] + "  " + r[4]
		detail := strings.TrimPrefix(r[6], " - | ")
		for _, part := range []string{r[2], strings.Trim(detail, " -"), r[5]} {
			if part != "" {
				said += " · " + part
			}
		}
	}
	return logEntry{m[1], m[2], m[3], said}
}

type logView struct {
	x    *invocation
	s    screen
	day  string
	keep bool
}

func (v *logView) problemLines(lines []string, limit int) []string {
	lines = slices.DeleteFunc(slices.Clone(lines), func(l string) bool {
		e := readLogLine(l)
		if e.level == "" {
			return !v.keep
		}
		v.keep = e.level != "info" && e.level != "debug"
		return !v.keep
	})
	if limit > 0 && len(lines) > limit {
		lines = lines[len(lines)-limit:]
	}
	return lines
}

func (v *logView) lines(lines []string, limit int) {
	if v.x.opts.trouble {
		lines = v.problemLines(lines, limit)
	}
	for _, l := range lines {
		if !v.s.drawn() {
			if stdoutIsTerminal(v.x.stdout) {
				l = escapeLogLine(l)
			}
			fmt.Fprintf(v.x.stdout, "%s\n", l)
			continue
		}
		v.draw(readLogLine(l))
	}
}

func escapeLogLine(l string) string {
	var b strings.Builder
	w := &escapeWriter{w: &b}
	_, _ = io.WriteString(w, l)
	_ = w.flush()
	return b.String()
}

func (v *logView) draw(e logEntry) {
	if e.day != "" && e.day != v.day {
		v.day = e.day
		title := e.day
		if at, err := time.Parse(time.DateOnly, e.day); err == nil {
			title = at.Format("Monday 2 January")
		}
		v.x.put(v.s, toned(strong, title))
	}
	mark, t := "  ", plainTone
	switch e.level {
	case "error", "fatal", "panic":
		mark, t = "✗ ", bad
	case "warn", "warning":
		mark, t = "! ", warn
	case "debug":
		t = quiet
	}
	if e.level == "" {
		for _, l := range text(e.text).wrap(v.s.width) {
			v.x.put(v.s, l)
		}
		return
	}
	head := toned(quiet, fmt.Sprintf("%-8s ", e.at)).say(t, mark)
	for i, l := range toned(t, e.text).wrap(max(20, v.s.width-11)) {
		if i > 0 {
			head = text(strings.Repeat(" ", 11))
		}
		v.x.put(v.s, append(head, l...))
	}
}
