package main

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/stdotwork/pluxy/internal/panel"
	"github.com/stdotwork/pluxy/management"
)

const (
	liveEvery    = 2 * time.Second
	liveSaysFor  = 6 * time.Second
	liveKeyWait  = 50 * time.Millisecond
	liveKeyBytes = 64
)

func (x *invocation) showOverview(s screen) error {
	o, err := x.loadOverview(time.Now())
	if err != nil {
		return err
	}
	for _, l := range o.lines(s.width, x.client.URL) {
		x.printf("%s\n", strings.TrimRight(s.render(l), " "))
	}
	return nil
}

func (o *overview) lines(width int, url string) []line {
	out := o.heading(url, width, false)
	if p := o.problems(); len(p) > 0 {
		out = append(append(out, problemLines(p, width)...), nil)
	}
	if len(o.accounts) > 0 {
		out = append(append(out, o.accountLines(width, "")...), nil)
	}
	out = append(append(out, o.runningLines(width)...), nil)
	if l := o.usageLine(); l != nil {
		out = append(out, l.cut(width))
	}
	return out
}

type live struct {
	x         *invocation
	mu        sync.Mutex
	seen      *overview
	lost      error
	lostAt    time.Time
	said      line
	saidAt    time.Time
	chosen    string
	open      bool
	helping   bool
	devices   bool
	deviceID  string
	inDetail  bool
	offset    int
	canScroll bool
	checked   time.Time
	loading   bool
	manual    bool
	reading   bool
	wake      chan struct{}
	drawn     []string
	lastSize  screen
	fixing    *problem
}

func (v *live) poke() {
	select {
	case v.wake <- struct{}{}:
	default:
	}
}

func (v *live) say(t tone, format string, a ...any) {
	v.mu.Lock()
	v.said, v.saidAt = toned(t, fmt.Sprintf(format, a...)), time.Now()
	v.mu.Unlock()
	v.poke()
}

func (v *live) load() {
	v.mu.Lock()
	if v.loading {
		v.mu.Unlock()
		return
	}
	v.loading = true
	v.mu.Unlock()
	go func() {
		o, err := v.x.loadOverview(time.Now())
		v.mu.Lock()
		v.loading, v.manual = false, false
		switch {
		case err == nil:
			v.seen, v.lost, v.checked = o, nil, time.Now()
		case v.lost == nil:
			v.lost, v.lostAt = err, time.Now()
		default:
			v.lost = err
		}
		v.mu.Unlock()
		v.poke()
	}()
}

func readKeys(in io.Reader, keys chan<- string, more <-chan struct{}) {
	defer close(keys)
	buf := make([]byte, liveKeyBytes)
	for {
		n, err := in.Read(buf)
		if n > 0 {
			keys <- string(buf[:n])
			if _, ok := <-more; !ok {
				return
			}
		}
		if err != nil {
			return
		}
	}
}

type liveKeys struct {
	pending string
	timeout <-chan time.Time
}

func (k *liveKeys) split(chunk string) []string {
	rest := k.pending + chunk
	*k = liveKeys{}
	var pressed []string
	for rest != "" {
		if rest == "\x1b" {
			break
		}
		key := rest[:1]
		if strings.HasPrefix(rest, "\x1b[") || strings.HasPrefix(rest, "\x1bO") {
			end := 2
			for end < len(rest) && rest[end] >= ' ' && rest[end] < '@' {
				end++
			}
			if end == len(rest) {
				break
			}
			if rest[end] < '@' || rest[end] > '~' {
				rest = rest[end:]
				continue
			}
			key = rest[:end+1]
		} else if key == "\x1b" && rest[1] >= ' ' {
			key = rest[:2]
		}
		pressed = append(pressed, key)
		rest = rest[len(key):]
	}
	if rest != "" && len(rest) <= liveKeyBytes {
		k.pending = rest
		k.timeout = time.After(liveKeyWait)
	}
	return pressed
}

func (k *liveKeys) expire() bool {
	escape := k.pending == "\x1b"
	*k = liveKeys{}
	return escape
}

func (x *invocation) canGoLive() (in, out *os.File, ok bool) {
	in, isFile := x.stdin.(*os.File)
	out, isOut := x.stdout.(*os.File)
	s := x.screen()
	return in, out, isFile && isOut && x.tty && s.drawn() && s.height >= 8 && x.getenv("TERM") != "dumb"
}

const (
	enterScreen = "\x1b[?1049h\x1b[?25l\x1b[?7l"
	leaveScreen = "\x1b[?7h\x1b[?25h\x1b[?1049l"
)

func (x *invocation) watch() error {
	in, out, ok := x.canGoLive()
	if !ok {
		return usageError{"the live view needs a terminal: run pluxy status there without --watch, or add --json for a script"}
	}
	first, err := x.loadOverview(time.Now())
	if err != nil {
		return err
	}
	restore, err := terminalKeys(in, out)
	if err != nil {
		return x.showOverview(x.screen())
	}
	x.printf("%s", enterScreen)
	leave := func() {
		x.printf("%s", leaveScreen)
		restore()
	}
	defer func() { leave() }()
	v := &live{x: x, seen: first, checked: time.Now(), wake: make(chan struct{}, 1)}
	var input liveKeys
	keys, more := make(chan string), make(chan struct{})
	defer close(more)
	go readKeys(in, keys, more)
	resized := make(chan os.Signal, 1)
	onResize(resized)
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	loadAt := time.Now().Add(liveEvery)
	for {
		v.draw()
		select {
		case <-x.ctx.Done():
			return nil
		case <-v.wake:
		case <-resized:
		case now := <-tick.C:
			if !now.Before(loadAt) {
				loadAt = now.Add(liveEvery)
				v.load()
			}
		case <-input.timeout:
			if input.expire() && v.press("\x1b") {
				return nil
			}
		case chunk, open := <-keys:
			if !open || slices.ContainsFunc(input.split(chunk), v.press) {
				return nil
			}
			if p := v.fixing; p != nil {
				v.fixing = nil
				leave()
				x.runFix(*p)
				if restore, err = terminalKeys(in, out); err != nil {
					restore = func() {}
					return err
				}
				x.printf("%s", enterScreen)
				v.lastSize = screen{}
				v.load()
			}
			more <- struct{}{}
		}
	}
}

func (v *live) press(key string) (quit bool) {
	v.mu.Lock()
	wasHelping := v.helping
	v.helping = false
	if key == "d" || key == "D" {
		v.devices = !v.devices && v.lost == nil && v.seen.hasDevices()
		v.deviceID, v.inDetail, v.offset = "", false, 0
		if v.devices && len(v.seen.devices) > 0 {
			v.deviceID = v.seen.devices[0].ID
		}
		v.mu.Unlock()
		return false
	}
	if v.devices {
		if key == "r" || key == "R" {
			v.manual = true
			v.mu.Unlock()
			v.load()
			return false
		}
		defer v.mu.Unlock()
		return v.deviceKey(key)
	}
	v.mu.Unlock()
	switch key {
	case "q", "Q", "\x03", "\x04":
		return true
	case "\x1b":
		v.mu.Lock()
		quit = !v.open && !wasHelping && v.chosen == ""
		if v.open {
			v.open = false
		} else {
			v.chosen = ""
		}
		v.mu.Unlock()
		return quit
	case "\x1b[A", "\x1bOA", "k":
		v.move(-1)
	case "\x1b[B", "\x1bOB", "j", "\t":
		v.move(1)
	case "\r", "\n":
		v.mu.Lock()
		if v.chosen != "" {
			v.open = !v.open
		}
		v.mu.Unlock()
	case " ":
		if a, ok := v.account(); ok {
			go v.toggle(a)
		} else {
			v.say(quiet, "Choose an account with the arrow keys first.")
		}
	case "r", "R":
		go v.refresh()
	case "f", "F":
		v.fixing = v.fixable()
	case "o", "O":
		go v.openPanel()
	case "?", "h":
		v.mu.Lock()
		v.helping = !wasHelping
		v.mu.Unlock()
	}
	return false
}

func (v *live) move(by int) {
	v.mu.Lock()
	defer v.mu.Unlock()
	all := v.seen.accounts
	if len(all) == 0 {
		return
	}
	at := slices.IndexFunc(all, func(a management.Account) bool { return a.ID == v.chosen })
	switch {
	case at < 0 && by > 0:
		at = 0
	case at < 0:
		at = len(all) - 1
	default:
		at = (at + by + len(all)) % len(all)
	}
	v.chosen = all[at].ID
}

func (v *live) account() (management.Account, bool) {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.seen.account(v.chosen)
}

func (o *overview) account(id string) (management.Account, bool) {
	for _, a := range o.accounts {
		if a.ID == id {
			return a, true
		}
	}
	return management.Account{}, false
}

func (v *live) fixable() *problem {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.fixNow()
}

func (v *live) fixNow() *problem {
	if v.lost == nil {
		return v.seen.fixable(v.chosen)
	}
	if p := v.stopped(); p.command() != "" {
		return &p
	}
	return nil
}

func (v *live) stopped() problem {
	p := problem{tone: bad, title: "pluxy stopped answering at " + clock(v.lostAt, v.seen.at), why: "Below is what it said last. This page goes on by itself once pluxy is back."}
	if !v.x.urlGiven && v.x.coreDown(v.lost) {
		p.fix, p.about = []string{"start"}, "starts it again"
	}
	return p
}

func (o *overview) fixable(chosen string) *problem {
	all := o.problems()
	if a, ok := o.account(chosen); ok {
		if t, _ := accountState(a, o.at); t == bad && !a.Disabled {
			p := accountProblem(a, a.ID)
			all = append([]problem{p}, all...)
		}
	}
	for _, p := range all {
		if p.command() != "" {
			return &p
		}
	}
	return nil
}

func (x *invocation) runFix(p problem) {
	s := x.screen()
	x.printf("%s\n%s\n\n", s.render(toned(strong, p.title)), s.render(toned(quiet, "$ ").say(accent, p.command())))
	if p.ask == "" || confirm(x.stdin, x.stderr, p.ask+" [y/N]: ") {
		if err := x.rerun(p.fix); err != nil && !errors.As(err, new(*exec.ExitError)) {
			x.eprintf("%s\n", err)
		}
	}
	x.printf("\n%s", s.render(toned(quiet, "Press Enter to go back.")))
	_, _ = bufio.NewReader(x.stdin).ReadString('\n')
}

func (x *invocation) rerun(args []string) error {
	program, err := executable()
	if err != nil {
		return err
	}
	if x.configFlag != "" {
		args = append(slices.Clone(args), "--config", x.configFlag)
	}
	child := exec.Command(program, args...)
	child.Stdin, child.Stdout, child.Stderr = x.stdin, x.stdout, x.stderr
	if x.urlGiven {
		child.Env = append(os.Environ(), "PLUXY_URL="+x.target.url, "PLUXY_MANAGEMENT_KEY="+x.target.key)
	}
	return child.Run()
}

func (v *live) toggle(a management.Account) {
	off := !a.Disabled
	if _, err := v.x.client.Call(v.x.ctx, http.MethodPatch, accountPath(a.ID), nil, management.AccountPatch{Disabled: &off, PauseRevision: a.PauseRevision}, nil); err != nil {
		v.say(bad, "%s", sentence(err.Error()))
		return
	}
	if off {
		v.say(good, "%s is off. pluxy sends it no requests. Space turns it on again.", shownName(a))
	} else {
		v.say(good, "%s is on.", shownName(a))
	}
	v.load()
}

func (v *live) refresh() {
	v.mu.Lock()
	if v.reading {
		v.mu.Unlock()
		return
	}
	v.reading = true
	accounts := v.seen.accounts
	v.mu.Unlock()
	v.say(quiet, "Asking the providers what is left…")
	read, failed := v.x.readLimits(accounts)
	v.mu.Lock()
	v.reading = false
	v.mu.Unlock()
	if len(failed) > 0 {
		v.say(warn, "Read %s. No answer for %s.", countOf(read, "account", "accounts"), joinNames(failed))
	} else {
		v.say(good, "Read %s just now.", countOf(read, "account", "accounts"))
	}
	v.load()
}

func (v *live) openPanel() {
	page := strings.TrimSuffix(v.x.client.URL, "/") + panel.Prefix
	link, _, err := panelLink(v.x, page)
	switch {
	case err != nil:
		v.say(bad, "%s", sentence(err.Error()))
	case openInBrowser(v.x.getenv, link) != nil:
		v.say(warn, "No browser here. pluxy open prints a link to use.")
	default:
		v.say(good, "Opened the panel in your browser.")
	}
}

func (x *invocation) readLimits(accounts []management.Account) (read int, failed []string) {
	var wait sync.WaitGroup
	var mu sync.Mutex
	turn := make(chan struct{}, 6)
	for _, a := range accounts {
		if !readsLimits(a) {
			continue
		}
		wait.Go(func() {
			turn <- struct{}{}
			defer func() { <-turn }()
			_, err := x.client.Call(x.ctx, http.MethodGet, accountPath(a.ID)+"/quota", nil, nil, nil)
			mu.Lock()
			defer mu.Unlock()
			var refused *management.APIError
			switch {
			case err == nil:
				read++
			case errors.As(err, &refused) && refused.Status < http.StatusInternalServerError:
			default:
				failed = append(failed, shownName(a))
			}
		})
	}
	wait.Wait()
	slices.Sort(failed)
	return read, failed
}

func readsLimits(a management.Account) bool {
	switch a.Health.State {
	case management.HealthNeedsLogin, management.HealthBanned, management.HealthBroken, management.HealthNoProvider, management.HealthWaitingForHome:
		return false
	}
	return !a.Disabled && a.NoQuota == ""
}

func (v *live) draw() {
	s := v.x.screen()
	v.mu.Lock()
	defer v.mu.Unlock()
	if s.width != v.lastSize.width || s.height != v.lastSize.height {
		v.drawn, v.lastSize = nil, s
	}
	if s.height < 1 || s.width < 1 {
		return
	}
	now := time.Now()
	v.seen.at = now
	body := v.body(s)
	foot := v.foot(s, now)
	room := max(1, s.height-len(foot))
	if len(body) > room {
		more := len(body) - room + 1
		body = append(slices.Clone(body[:room-1]), toned(quiet, fmt.Sprintf("  … %s more: make the window taller", countOf(more, "line", "lines"))))
	}
	rows := make([]string, s.height)
	for i, l := range body {
		rows[i] = s.render(l.cut(s.width))
	}
	for i, l := range foot {
		if at := s.height - len(foot) + i; at >= 0 {
			rows[at] = s.render(l.cut(s.width))
		}
	}
	var b strings.Builder
	if v.drawn == nil {
		b.WriteString("\x1b[2J")
	}
	for i, r := range rows {
		if v.drawn == nil || v.drawn[i] != r {
			fmt.Fprintf(&b, "\x1b[%d;1H\x1b[2K%s", i+1, r)
		}
	}
	v.drawn = rows
	v.x.printf("%s", b.String())
}

func (v *live) foot(s screen, now time.Time) []line {
	if v.devices {
		return v.deviceFoot(s.width)
	}
	var keys line
	key := func(k, does string) {
		if len(keys) > 0 {
			keys = keys.say(quiet, "  ")
		}
		keys = keys.with(span{text: k, tone: strong}, span{text: " " + does, tone: quiet})
	}
	key("q", "quit")
	if v.fixNow() != nil {
		key("f", "fix")
	}
	key("r", "refresh limits")
	if v.chosen == "" {
		key("↑↓", "choose")
	} else {
		key("space", "on/off")
		key("enter", "details")
	}
	if keys.width()+len("  o panel  ? help") <= s.width {
		key("o", "panel")
	}
	key("?", "help")
	said := line(nil)
	if now.Sub(v.saidAt) < liveSaysFor {
		said = v.said
	}
	return []line{said, keys}
}

func (v *live) body(s screen) []line {
	o, width := v.seen, s.width
	if v.devices {
		return v.deviceBody(s)
	}
	out := o.heading(v.x.client.URL, width, true)
	if v.lost != nil {
		out = []line{toned(bad, "● ").say(strong, "pluxy does not answer").say(quiet, "  "+v.x.client.URL), nil}
	}
	if v.helping {
		return append(out, helpLines(width)...)
	}
	if a, ok := o.account(v.chosen); ok && v.open {
		return append(out, o.accountDetail(a, width)...)
	}
	problems := o.problems()
	if v.lost != nil {
		problems = []problem{v.stopped()}
	}
	if len(problems) > 0 {
		out = append(append(out, problemLines(problems, width)...), nil)
	}
	if len(o.accounts) > 0 {
		out = append(append(out, o.accountLines(width, v.chosen)...), nil)
	}
	out = append(append(out, o.runningLines(width)...), nil)
	if l := o.usageLine(); l != nil {
		out = append(out, l, nil)
	}
	if room := s.height - 2 - len(out); room >= 4 {
		out = append(out, o.recentLines(width, room-1)...)
	}
	return out
}

func helpLines(width int) []line {
	out := []line{toned(strong, "What you see")}
	for _, l := range []string{
		"The bars show how much of each limit is left, and the time beside them is when it starts again.",
		"Ready accounts take requests in turn. A used up account waits and comes back by itself.",
		"✗ needs you now, ! can wait. The command beside → puts it right.",
	} {
		for _, w := range text(l).wrap(width - 2) {
			out = append(out, append(text("  "), w...))
		}
	}
	out = append(out, nil, toned(strong, "Keys"))
	for _, k := range [][2]string{{"↑ ↓", "choose an account"}, {"enter", "everything about it"}, {"space", "turn it off or on"}, {"f", "run the first fix shown"}, {"r", "ask the providers what is left, now"}, {"d", "show devices when linked"}, {"o", "open the web panel, signed in"}, {"esc", "go back"}, {"q", "quit; pluxy keeps running"}} {
		out = append(out, line{{text: "  "}, {text: k[0] + strings.Repeat(" ", 8-textWidth(k[0])), tone: strong}, {text: k[1]}})
	}
	return append(out, nil, toned(strong, "Commands"), text("  pluxy help          every common command"), text("  pluxy doctor        finds what is wrong and offers to fix it"), text("  pluxy status        this once, without the live view"))
}

func (o *overview) recentLines(width, room int) []line {
	if o.recent == nil || len(o.recent.Events) == 0 || room < 2 {
		return nil
	}
	return firstLines(append([]line{toned(strong, "Latest requests")}, o.eventLines(o.recent.Events, width)...), room)
}

func firstLines(l []line, n int) []line { return l[:min(len(l), max(n, 0))] }
