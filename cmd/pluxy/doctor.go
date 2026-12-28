package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os/exec"
	"slices"
	"strings"
	"time"

	"github.com/stdotwork/pluxy/internal/home"
	"github.com/stdotwork/pluxy/management"
)

func init() {
	commands = append(commands, command{words: "doctor", offline: true,
		routes:  []string{"GET /status", "GET /accounts", "GET /settings", "GET /update"},
		summary: "look for common faults, say what each one means, and offer to fix it; it also works while pluxy is not running",
		flags: func(fs *flag.FlagSet, o *opts) {
			fs.BoolVar(&o.yes, "yes", false, "run the fixes that need no answer from you, without asking")
		},
		run: runDoctor})
}

type finding struct {
	Area  string `json:"area"`
	State string `json:"state"`
	Says  string `json:"says"`
	Why   string `json:"why,omitempty"`
	Fix   string `json:"fix,omitempty"`
	p     problem
}

const (
	findingOK      = "ok"
	findingNote    = "note"
	findingProblem = "problem"
)

func fine(area, says string) finding { return finding{Area: area, State: findingOK, Says: says} }

func faulty(area string, p problem) finding {
	f := finding{Area: area, State: findingProblem, Says: p.title, Why: p.why, Fix: p.command(), p: p}
	if p.tone != bad {
		f.State = findingNote
	}
	return f
}

func runDoctor(x *invocation) error {
	found := x.examine()
	if x.json {
		b, err := json.Marshal(map[string]any{"findings": found})
		if err != nil {
			return err
		}
		if err := x.writeBody(b); err != nil {
			return err
		}
	} else {
		x.sayFindings(found)
		seen := map[string]bool{}
		for x.offerFixes(found, seen) {
			x.printf("\nLooking again.\n\n")
			x.findAgain()
			found = x.examine()
			x.sayFindings(found)
		}
	}
	if slices.ContainsFunc(found, func(f finding) bool { return f.State == findingProblem }) {
		return exitStatus(exitFailed)
	}
	return nil
}

func (x *invocation) findAgain() {
	if x.urlGiven {
		return
	}
	t, err := findCore(where{configFlag: x.configFlag, getenv: x.getenv, useApp: true})
	if err == nil {
		err = t.missingKey()
	}
	x.target, x.notRunning = t, err
	x.client = &management.Client{URL: t.url, Key: t.key, HTTP: t.http}
}

func (x *invocation) sayFindings(found []finding) {
	s := x.screen()
	width := cmpWidth(s.width)
	problems, notes := 0, 0
	for _, f := range found {
		switch f.State {
		case findingOK:
			for i, l := range text(f.Says).wrap(width - 2) {
				mark := toned(good, "✓ ")
				if i > 0 {
					mark = text("  ")
				}
				x.put(s, append(mark, l...))
			}
			continue
		case findingNote:
			notes++
		default:
			problems++
		}
		for _, l := range problemLines([]problem{f.p}, width) {
			x.put(s, l)
		}
	}
	x.printf("\n")
	switch {
	case problems == 0 && notes == 0:
		x.put(s, toned(strong, "Nothing is wrong."))
	case problems == 0:
		x.put(s, toned(strong, "Nothing is broken.").say(quiet, " "+countOf(notes, "thing", "things")+" to look at."))
	default:
		x.put(s, toned(strong, countOf(problems, "problem", "problems")+".").say(quiet, firstOfMany(problems)))
	}
}

func firstOfMany(problems int) string {
	if problems == 1 {
		return ""
	}
	return " Fix the first one first: it can be the cause of the others."
}

func cmpWidth(width int) int {
	if width < 1 {
		return 100
	}
	return width
}

func (x *invocation) offerFixes(found []finding, seen map[string]bool) bool {
	asks := x.prompts() && x.screen().drawn()
	if !asks && !x.opts.yes {
		return false
	}
	for _, f := range found {
		if f.State == findingOK || len(f.p.fix) == 0 || f.p.looks || seen[f.Fix] || x.opts.yes && !f.p.safe {
			continue
		}
		seen[f.Fix] = true
		if x.opts.yes {
			x.printf("\n$ %s\n", f.Fix)
		} else {
			question := f.p.ask
			if question == "" {
				question = "Run " + f.Fix + " now?"
			}
			x.printf("\n")
			said, err := x.asker()(question + " [y/N]: ")
			if err != nil {
				return false
			}
			if said = strings.ToLower(said); said != "y" && said != "yes" {
				continue
			}
		}
		if err := x.rerun(f.p.fix); err != nil && !errors.As(err, new(*exec.ExitError)) {
			x.eprintf("%v\n", err)
		}
		return true
	}
	return false
}

func (x *invocation) examine() []finding {
	found, runs := x.examineCore()
	if !runs {
		return found
	}
	o, err := x.loadOverview(time.Now())
	if err != nil {
		return append(found, faulty("core", problem{tone: bad, title: "pluxy does not say how it is", why: sentence(formatHumanError(nil, nil, x.target, err))}))
	}
	found = append(found, fine("core", "pluxy answers at "+x.client.URL+", version "+o.status.Version+"."))
	if !x.urlGiven {
		found = append(found, x.examineStart()...)
	}
	accountIssues := o.accountProblems()
	for _, p := range o.problems() {
		area := "core"
		if slices.ContainsFunc(accountIssues, func(a problem) bool { return a.title == p.title }) {
			area = "accounts"
		}
		found = append(found, faulty(area, p))
	}
	ready, on := 0, 0
	for _, a := range o.accounts {
		if o.status.SafeMode || a.Disabled {
			continue
		}
		on++
		if a.Health.State == management.HealthOK || a.Health.State == "" {
			ready++
		}
	}
	if ready > 0 {
		says := fmt.Sprintf("%d of the %d accounts that are on can take a request now.", ready, on)
		switch {
		case on == 1:
			says = "Your account can take a request now."
		case ready == on:
			says = fmt.Sprintf("All %d accounts that are on can take a request now.", on)
		}
		found = append(found, fine("accounts", says))
	} else if on > 0 && len(accountIssues) == 0 {
		found = append(found, faulty("accounts", problem{tone: bad, title: "No account can take a request now", fix: []string{"accounts"}, about: "shows when each is back", looks: true}))
	}
	found = append(found, x.examineTools()...)
	var u management.CoreUpdate
	if _, err := x.client.Call(x.ctx, http.MethodGet, "/update", nil, nil, &u); err == nil && u.Newer && u.Install.Updatable {
		found = append(found, faulty("update", problem{tone: warn, title: "pluxy " + u.Latest + " is out", why: "This is " + u.Version + ".", fix: []string{"update"}, about: "installs it and restarts"}))
	}
	return found
}

func (x *invocation) examineCore() (found []finding, runs bool) {
	broken := func(p problem) ([]finding, bool) {
		p.tone = bad
		return append(found, faulty("core", p)), false
	}
	if x.urlGiven {
		_, err := x.client.Status(x.ctx)
		switch {
		case err == nil:
			return found, true
		case management.IsUnreachable(err):
			why := "The address comes from " + x.target.urlFrom + "."
			if u, perr := url.Parse(x.client.URL); perr == nil {
				ctx, stop := context.WithTimeout(x.ctx, 3*time.Second)
				defer stop()
				if _, derr := net.DefaultResolver.LookupHost(ctx, u.Hostname()); derr != nil {
					why = "This computer cannot find the name " + u.Hostname() + ". " + why
				}
			}
			return broken(problem{title: "No pluxy answers at " + x.client.URL, why: why + " Check that it runs on that computer and lets others reach it."})
		}
		return broken(problem{title: "pluxy at " + x.client.URL + " refuses this computer", why: sentence(formatHumanError(nil, nil, x.target, err))})
	}
	path, _, err := serviceConfig(x)
	if err == nil && x.target.configFrom == fromApp {
		path = x.target.config
	}
	switch {
	case errors.As(x.notRunning, new(noConfigError)) || err != nil:
		return broken(problem{title: "pluxy is not set up on this computer yet", fix: []string{"setup"}, about: "starts it, adds accounts, connects your coding tools"})
	case x.notRunning != nil && !x.target.notStarted:
		return broken(problem{title: "pluxy cannot read its settings file", why: sentence(x.notRunning.Error()), fix: []string{"repair"}, about: "puts back the last settings that worked, and keeps this file beside them", safe: true})
	}
	found = append(found, fine("config", "The settings file is fine: "+path))
	if x.notRunning == nil {
		_, err := x.client.Status(x.ctx)
		if err == nil {
			return found, true
		}
		if !management.IsUnreachable(err) {
			return broken(problem{title: "Something at " + x.client.URL + " refuses pluxy's key", why: sentence(formatHumanError(nil, nil, x.target, err)), fix: []string{"repair"}, about: "moves pluxy to a free port if another program took its own"})
		}
	}
	if app, aerr := home.AppCoreConfig(x.getenv); aerr == nil && app == path {
		return broken(problem{title: "pluxy is not running", why: "Open the pluxy app: it runs pluxy for you."})
	}
	if listen := x.listenAddress(path); listen != "" {
		ln, err := net.Listen("tcp", listen)
		if err != nil {
			return broken(problem{title: "Another program uses pluxy's address", why: "pluxy cannot start at " + listen + " while it does.", fix: []string{"repair"}, about: "moves pluxy to the next free port"})
		}
		ln.Close()
	}
	why := "Nothing answers at its address."
	if x.target.notStarted {
		why = "It is stopped, or has not been started yet."
	}
	if last := x.lastFault(path); last != "" {
		why = "The last problem in its log: " + last
	}
	return broken(problem{title: "pluxy is not running", why: sentence(why), fix: []string{"start"}, about: "starts it in the background", safe: true})
}

func (x *invocation) examineStart() []finding {
	sd, err := openService(x)
	if err != nil {
		return nil
	}
	s, err := readServiceStatus(x, sd)
	if err != nil {
		return nil
	}
	switch {
	case !s.Installed || !s.Enabled:
		return []finding{faulty("start", problem{tone: warn, title: "pluxy does not start with this computer", why: "After a restart it stays off until someone starts it.", fix: []string{"service", "install"}, about: "starts it by itself from now on"})}
	case s.StartsAtBoot:
		return []finding{fine("start", "pluxy starts with this computer.")}
	}
	return []finding{fine("start", "pluxy starts when you sign in.")}
}

func (x *invocation) examineTools() []finding {
	var set struct {
		Stale []management.StaleClient `json:"stale_clients"`
	}
	if _, err := x.client.Call(x.ctx, http.MethodGet, "/settings", nil, nil, &set); err != nil || len(set.Stale) == 0 {
		return nil
	}
	var names []string
	for _, c := range set.Stale {
		names = append(names, cmpOr(c.Name, c.ID))
	}
	verb := " still use"
	if len(names) == 1 {
		verb += "s"
	}
	return []finding{faulty("tools", problem{tone: bad, title: joinNames(names) + verb + " an old address of pluxy", why: "Their requests do not arrive.", fix: []string{"tool", "connect", "--all"}, about: "points them here", safe: true})}
}
