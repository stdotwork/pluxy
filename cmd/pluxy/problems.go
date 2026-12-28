package main

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/stdotwork/pluxy/management"
)

type problem struct {
	tone  tone
	title string
	why   string
	fix   []string
	about string
	safe  bool
	ask   string
	looks bool
}

func (p problem) command() string {
	if len(p.fix) == 0 {
		return ""
	}
	out := "pluxy"
	for _, a := range p.fix {
		out += " " + quoteArg(a)
	}
	return out
}

func (o *overview) problems() []problem {
	var out []problem
	add := func(p problem) { out = append(out, p) }
	s := o.status
	if s.SafeMode {
		add(problem{tone: bad, title: "Safe mode is on", why: "No provider can answer requests. To leave safe mode, stop pluxy and start it again without -safe-mode. If a service starts pluxy, remove the flag from its command first."})
	}
	if s.Desired.Error != "" {
		add(problem{tone: bad, title: "The settings file has a mistake", why: s.Desired.Error + ". pluxy keeps using the settings from before.", fix: []string{"config", "history"}, about: "shows the versions to go back to"})
	}
	for _, r := range s.LinkRequests {
		add(linkProblem(r))
	}
	out = append(out, o.accountProblems()...)
	for _, n := range s.Notices {
		add(problem{tone: warn, title: strings.TrimPrefix(n, "warning: ")})
	}
	for _, e := range s.Extensions {
		if e.Failing() {
			why := "It stopped, so its accounts cannot serve."
			if e.LastError != "" {
				why = "It stopped: " + e.LastError
			}
			add(problem{tone: bad, title: providerTitle(e.ID) + " is not running", why: why, fix: []string{"ext", "enable", e.ID}, about: "starts it again", safe: true})
		}
	}
	if st := s.Strategy; st != nil && !st.Installed {
		add(problem{tone: warn, title: "The routing strategy " + st.Name + " is missing", why: "Requests are routed with " + st.Default + " instead.", fix: []string{"strategy", "list"}, about: "shows the ones you can choose"})
	}
	if s.ListenAfterRestart != "" {
		add(problem{tone: warn, title: "A new address waits for a restart", why: "pluxy answers at " + s.ListenAfterRestart + " after it.", fix: []string{"restart"}})
	}
	if h := o.link; h != nil && h.Home != nil && h.Connection == management.ConnectionOffline {
		add(problem{tone: warn, title: "Your home " + h.Home.Name + " is out of reach", why: cmpOr(h.LastError, "Accounts it lends work only until their sign-in runs out."), fix: []string{"link", "status"}, about: "shows what it tried"})
	}
	if s.FirstRun || len(o.accounts) == 0 {
		why := "It has no account to send requests to."
		if len(o.accounts) > 0 {
			why = "pluxy setup walks through what is left."
		}
		add(problem{tone: warn, title: "pluxy is not set up yet", why: why, fix: []string{"setup"}})
	}
	return out
}

func (o *overview) accountProblems() []problem {
	groups := map[string][]management.Account{}
	var order []string
	for _, a := range o.accounts {
		if a.Disabled || a.Health.State == management.HealthOK || a.Health.State == "" || a.Health.State == management.HealthCooling || a.Health.State == management.HealthExhausted || a.Moving != nil {
			continue
		}
		key := a.Extension + " " + a.Health.State + " " + a.Health.Action
		if groups[key] == nil {
			order = append(order, key)
		}
		groups[key] = append(groups[key], a)
	}
	var out []problem
	for _, key := range order {
		each := groups[key]
		p := accountProblem(each[0], handle(o.handles, each[0].ID))
		if len(each) > 1 {
			var names []string
			for _, a := range each {
				names = append(names, shownName(a))
			}
			_, state := accountState(each[0], o.at)
			p.title = fmt.Sprintf("%d %s accounts: %s", len(each), providerTitle(each[0].Extension), state)
			p.why = joinNames(names) + ". " + p.why
			if p.command() != "" {
				p.about = strings.TrimSpace(p.about + " (then the others)")
			}
		}
		out = append(out, p)
	}
	return append(out, o.outProblems()...)
}

func accountProblem(a management.Account, name string) problem {
	provider := providerTitle(a.Extension)
	p := problem{tone: bad, title: provider + " account " + shownName(a) + " ", why: sentence(a.Health.Why)}
	switch a.Health.Action {
	case management.ActionSignIn:
		p.title += "needs you to sign in again"
		if p.why == "" {
			p.why = provider + " ended its sign-in."
		}
		p.fix = []string{"account", "login", name}
	case management.ActionNewKey:
		p.title += "needs a new key"
		p.why = cmp.Or(p.why, provider+" no longer accepts its key.")
		p.fix = []string{"account", "login", name}
	case management.ActionEditConfig:
		p.title += "needs a new key"
		p.why = provider + " refused its key, which is in the settings file. Change it there."
	case management.ActionCheckProvider:
		p.title += "was closed or held by the provider"
		p.why = cmp.Or(p.why, "Put it right with "+provider+" first.")
		p.fix, p.about = []string{"account", "enable", name}, "tries it again after that"
	case management.ActionInstallExtension:
		p.title += "has no provider here"
		p.why = "This computer does not have the " + provider + " provider."
		p.fix, p.safe = []string{"ext", "install", a.Extension}, true
	case management.ActionEnableExtension:
		p.title += "has its provider turned off"
		p.why = "Nothing reaches it while " + provider + " is off."
		p.fix = []string{"ext", "enable", a.Extension}
	case management.ActionCheckExtension:
		p.title += "has a provider that does not run"
		p.fix, p.about = []string{"ext", "list"}, "shows why"
	case management.ActionCheckHome:
		p.tone = warn
		p.title += "waits for your home"
		p.fix, p.about = []string{"link", "status"}, "shows whether your home is online"
	default:
		_, state := accountState(a, time.Now())
		p.title += "cannot serve: " + state
		p.fix, p.about = []string{"account", "show", name}, "shows what pluxy knows"
	}
	return p
}

func sentence(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	if first := []rune(s); !strings.HasPrefix(s, "pluxy") {
		s = strings.ToUpper(string(first[0])) + string(first[1:])
	}
	if strings.ContainsAny(s[len(s)-1:], ".!?") {
		return s
	}
	return s + "."
}

func (o *overview) outProblems() []problem {
	var out []problem
	for _, g := range o.outages {
		p := problem{tone: bad, title: providerTitle(g.Provider) + " is failing", why: fmt.Sprintf("%s failed since %s. pluxy tries it again at %s.",
			countOf(g.FailedRequests, "request", "requests"), clock(g.Since, o.at), clock(g.NextTry, o.at))}
		switch {
		case g.StandIn != "":
			p.tone, p.why = warn, "Until it recovers, "+g.StandIn+" answers instead."
		case len(g.StandIns) > 0:
			p.fix, p.about = []string{"outage", "stand-in", g.Provider, g.StandIns[0].Model}, "lets "+g.StandIns[0].Model+" answer until it recovers"
		}
		out = append(out, p)
	}
	byProvider := map[string][]management.Account{}
	var order []string
	for _, a := range o.accounts {
		if a.Disabled || a.QuotaOnly || a.Extension == "" {
			continue
		}
		if byProvider[a.Extension] == nil {
			order = append(order, a.Extension)
		}
		byProvider[a.Extension] = append(byProvider[a.Extension], a)
	}
providers:
	for _, provider := range order {
		if slices.ContainsFunc(o.outages, func(g management.Outage) bool { return g.Provider == provider }) {
			continue
		}
		accounts := byProvider[provider]
		var exhausted []string
		var back time.Time
		for _, a := range accounts {
			switch a.Health.State {
			case management.HealthOK, "", management.HealthCooling:
				continue providers
			case management.HealthExhausted:
				exhausted = append(exhausted, shownName(a))
				if t := a.Health.Until; t != nil && (back.IsZero() || t.Before(back)) {
					back = *t
				}
			}
		}
		if len(exhausted) == 0 {
			continue
		}
		p := problem{tone: warn, title: providerTitle(provider) + " has no available accounts"}
		firstBack := "The first"
		switch {
		case len(exhausted) == len(accounts):
			p.title = providerTitle(provider) + " is used up"
			p.why = "Every account has used up its limit."
			p.fix, p.about = []string{"account", "add", provider}, "adds another account"
		case len(exhausted) == 1:
			p.why = exhausted[0] + " has used up its limit."
			firstBack = "It"
		default:
			p.why = joinNames(exhausted) + " have used up their limits."
		}
		if back.After(o.at) {
			p.why += " " + firstBack + " is back " + clock(back, o.at) + ", in " + shortSpan(back.Sub(o.at)) + "."
		}
		out = append(out, p)
	}
	return out
}

func problemLines(problems []problem, width int) []line {
	var out []line
	for _, p := range problems {
		mark := "✗ "
		if p.tone == warn {
			mark = "! "
		}
		for i, l := range toned(strong, p.title).wrap(width - 2) {
			if i > 0 {
				mark = "  "
			}
			out = append(out, append(toned(p.tone, mark), l...))
		}
		for _, l := range toned(plainTone, p.why).wrap(width - 2) {
			if p.why != "" {
				out = append(out, append(text("  "), l...))
			}
		}
		if c := p.command(); c != "" {
			fix := append(toned(quiet, "  → "), toned(accent, c).wrap(width - 4)[0]...)
			for _, l := range toned(accent, c).wrap(width - 4)[1:] {
				out, fix = append(out, fix), append(text("    "), l...)
			}
			if p.about != "" && fix.width()+2+textWidth(p.about) <= width {
				fix = fix.say(quiet, "  "+p.about)
			} else if p.about != "" {
				out, fix = append(out, fix), nil
				for _, l := range toned(quiet, p.about).wrap(width - 4) {
					out = append(out, append(text("    "), l...))
				}
			}
			if fix != nil {
				out = append(out, fix)
			}
		}
	}
	return out
}
