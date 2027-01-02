package main

import (
	"cmp"
	"encoding/json"
	"slices"
	"strings"
	"time"

	"github.com/stdotwork/pluxy/internal/accountview"
	"github.com/stdotwork/pluxy/management"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

func limitLines(limits []protocol.QuotaLimit, now time.Time, width int) []line {
	var rows [][]line
	for _, l := range limits {
		left, ok := accountview.LeftPercent(l)
		row := []line{text("  " + quotaLabel(l)), nil, nil}
		if ok {
			row[1] = meter(left, 14).with(span{text: " " + quotaLeft(l)})
		} else {
			row[1] = toned(quiet, cmpOr(quotaAmount(l), "no share given"))
		}
		if at := time.Unix(l.ResetsAt, 0); l.ResetsAt > 0 && at.After(now) {
			row[2] = toned(quiet, "resets "+clock(at, now)+", in "+shortSpan(at.Sub(now)))
		}
		rows = append(rows, row)
	}
	if len(rows) == 0 {
		return nil
	}
	return fitGrid([]column{{head: "Limits", min: 16}, {}, {drop: 1}}, rows, width)
}

func (o *overview) accountHead(id string) line {
	for _, a := range o.accounts {
		if a.ID == id {
			t, state := o.accountState(a)
			return line{swatch(slotOf("provider", a.Extension), "● "), {text: shownName(a), tone: strong}, {text: "  " + providerTitle(a.Extension), tone: quiet}, {text: "  " + state, tone: t}}
		}
	}
	return toned(strong, id)
}

func factLines(facts [][2]string, width int) []line {
	var rows [][]line
	for _, f := range facts {
		if f[1] != "" {
			rows = append(rows, []line{toned(quiet, f[0]), text(f[1])})
		}
	}
	return fitGrid([]column{{}, {min: 20, wraps: true}}, rows, width)
}

func (o *overview) quotaLines(id string, r management.QuotaReply, width int) []line {
	out := []line{o.accountHead(id).cut(width), nil}
	q := r.Quota
	if q == nil {
		return append(out, toned(quiet, "Its provider reports no limits."))
	}
	if limits := limitLines(q.Limits, o.at, width); limits != nil {
		out = append(append(out, limits...), nil)
	} else {
		out = append(out, toned(quiet, "Its provider reports no limits."), nil)
	}
	for _, l := range q.Limits {
		if l.Note != "" {
			out = append(out, toned(plainTone, quotaLabel(l)+": "+l.Note).wrap(width)...)
		}
	}
	facts := [][2]string{{"Plan", q.Plan}}
	if q.PlanEndsAt > 0 {
		facts = append(facts, [2]string{"Paid until", clock(time.Unix(q.PlanEndsAt, 0), o.at)})
	}
	if !r.FetchedAt.IsZero() {
		facts = append(facts, [2]string{"Read", shortSpan(o.at.Sub(r.FetchedAt)) + " ago"})
	}
	out = append(out, factLines(facts, width)...)
	if len(q.Resets) == 0 {
		return out
	}
	var rows [][]line
	for _, reset := range q.Resets {
		ends := ""
		if reset.ExpiresAt > 0 {
			ends = "until " + clock(time.Unix(reset.ExpiresAt, 0), o.at)
		}
		use := toned(accent, "pluxy account use-reset "+quoteArg(handle(o.handles, id))+" "+quoteArg(reset.ID))
		if !reset.Usable {
			use = toned(quiet, "not usable now: "+cmpOr(reset.Reason, "no reason given"))
		}
		rows = append(rows, []line{text("  " + resetName(reset)), text(itoa(max(reset.Left, 1)) + " left"), toned(quiet, ends), use})
	}
	return append(append(out, nil), fitGrid([]column{{head: "Resets you can use", min: 10}, {}, {drop: 1}, {min: 14, wraps: true}}, rows, width)...)
}

func (o *overview) accountModelLines(id string, r management.AccountModelsReply, width int) []line {
	out := []line{o.accountHead(id).cut(width), nil}
	if len(r.Models) == 0 {
		return append(out, hint("It serves no model now. Ask its provider again: ", "pluxy model refresh --account "+quoteArg(handle(o.handles, id))).wrap(width)...)
	}
	var rows [][]line
	for _, m := range r.Models {
		size := func(tokens int) line {
			if tokens == 0 {
				return nil
			}
			return toned(quiet, shortCount(int64(tokens)))
		}
		other := slices.DeleteFunc(slices.Clone(m.Names), func(n string) bool { return n == m.ID })
		row := []line{text(m.ID), size(cmp.Or(m.ContextLength, m.InputTokenLimit)), size(cmp.Or(m.MaxCompletionTokens, m.OutputTokenLimit)), text(strings.Join(other, ", ")), nil}
		if m.Excluded {
			row[4] = toned(warn, "left out")
		}
		rows = append(rows, row)
	}
	out = append(out, fitGrid([]column{{head: "Model", min: 18}, {head: "Reads", right: true, drop: 1}, {head: "Writes", right: true, drop: 1}, {head: "Also asked for as", min: 14, wraps: true}, {}}, rows, width)...)
	if r.From != "" {
		out = append(append(out, nil), toned(quiet, "The list comes from "+r.From+".").wrap(width)...)
	}
	return out
}

func reportTime(d management.Device) string {
	when := reportTiming(d)
	if d.Status == nil || d.Status.ReportedAt.IsZero() {
		return cmp.Or(when, "time unknown")
	}
	at := d.Status.ReportedAt.Local().Format(time.DateTime)
	if when != "" {
		return at + " (" + when + ")"
	}
	return at
}

func deviceAccountState(a management.DeviceAccount, now time.Time) (tone, string) {
	if a.Disabled {
		return quiet, "off"
	}
	switch a.State {
	case management.HealthOK, "ready", "active":
		if a.QuotaOnly == nil {
			return quiet, "health OK"
		}
		if *a.QuotaOnly {
			return quiet, "quota only"
		}
		return good, "ready"
	case "":
		return quiet, "unknown"
	}
	return accountState(management.Account{Health: management.Health{State: a.State}}, now)
}

func (o *overview) deviceDetail(d management.Device, width int) []line {
	now := o.deviceConnection(d, width)
	head := line{swatch(slotOf("computer", d.ID), "● "), {text: d.Name, tone: strong}, {text: "  "}}
	out := append(append(head, now...).wrap(width), nil, toned(strong, "Saved at home"))
	accounts := "all, including future accounts"
	if d.LimitedTo != nil {
		accounts = homeAccess(d, o.deviceAccountNames())
	}
	access := [][2]string{
		{"Group", d.Group},
		{"Accounts", accounts},
		{"Tool keys", deviceChoice(d.ClientKeyIDs, "keys")},
	}
	out = append(out, factLines(access, width)...)
	if d.Group != "" {
		out = append(out, toned(quiet, "With pluxy device accounts, this computer leaves the group and keeps its tool key choices.").wrap(width)...)
	}
	out = append(out, nil)
	if len(d.MissingProviders) > 0 {
		var titles []string
		for _, p := range d.MissingProviders {
			titles = append(titles, providerTitle(p))
		}
		out = append(append(out, problemLines([]problem{{tone: warn, title: "It does not run " + joinNames(titles), why: "It cannot use those accounts until it does.", fix: []string{"device", "providers", d.Name}, about: "installs what is missing"}}, width)...), nil)
	}
	if s := d.Status; s == nil {
		out = append(append(out, toned(quiet, "It has not said which accounts it runs since this pluxy started.").wrap(width)...), nil)
	} else {
		out = append(out, toned(strong, "Last report  ").say(plainTone, reportTime(d)).wrap(width)...)
		if r := reportedRouting(d); r.detail != "" {
			out = append(out, toned(r.tone, r.detail).wrap(width)...)
		}
		var rows [][]line
		accounts := slices.Clone(s.Accounts)
		slices.SortStableFunc(accounts, func(a, b management.DeviceAccount) int {
			return cmp.Compare(providerTitle(a.Extension), providerTitle(b.Extension))
		})
		for _, a := range accounts {
			t, state := deviceAccountState(a, o.at)
			from := "that computer"
			if a.Source == "home" {
				from = "here"
			}
			rows = append(rows, []line{{swatch(slotOf("provider", a.Extension), "● "), {text: cmp.Or(a.Label, a.Name, a.ID)}}, toned(t, state), toned(quiet, "from "+from), toned(quiet, a.Reason)})
		}
		if len(rows) > 0 {
			out = append(out, fitGrid([]column{{head: "Accounts", min: 10}, {}, {drop: 1}, {min: 10, wraps: true}}, rows, width)...)
		} else if s.MoreAccounts == 0 {
			out = append(out, text("No accounts reported."))
		}
		if s.MoreAccounts > 0 {
			out = append(out, toned(quiet, plural(int64(s.MoreAccounts), "account")+" omitted"))
		}
		for _, tool := range s.Tools {
			t := quiet
			if tool.State == management.ClientStateNeedsUpdate {
				t = warn
			}
			out = append(out, text(cmp.Or(tool.Name, tool.ID)+"  ").say(t, tool.State).wrap(width)...)
		}
		out = append(out, nil)
		var broken []problem
		for _, p := range s.Packages {
			if packageProblem(p) {
				broken = append(broken, problem{tone: bad, title: providerTitle(p.ID) + "  " + p.State, why: sentence(p.Error)})
			}
		}
		if s.MorePackages > 0 {
			out = append(out, toned(quiet, plural(int64(s.MorePackages), "package")+" omitted"))
		}
		if len(broken) > 0 {
			out = append(append(out, problemLines(broken, width)...), nil)
		}
	}
	facts := [][2]string{{"System", osName(d.OS)}, {"pluxy", d.Version}, {"Address", d.Address}}
	if d.Requests != nil {
		facts = append(facts, [2]string{"Today", countOf(int(d.Requests.Today), "request", "requests")})
	}
	if d.LinkedAt != (time.Time{}) {
		linked := clock(d.LinkedAt, o.at)
		if d.Code != "" {
			linked += ", with join code " + d.Code
		}
		facts = append(facts, [2]string{"Linked", linked})
	}
	facts = append(facts, [2]string{"ID", d.ID})
	out = append(append(out, factLines(facts, width)...), nil)
	if d.Group != "" {
		out = append(out, hint("Whole group   ", "pluxy device group --help").wrap(width)...)
	}
	out = append(out, hint("One computer  ", "pluxy device accounts --help").wrap(width)...)
	return append(out, hint("More          ", "pluxy device --help").wrap(width)...)
}

func (o *overview) linkLines(s management.LinkStatus, width int) []line {
	var out []line
	say := func(t tone, s string) { out = append(out, toned(t, s).wrap(width)...) }
	home := "your home"
	if s.Home != nil {
		home = cmp.Or(s.Home.Name, s.Home.Address, home)
	}
	switch s.State {
	case management.LinkLinked:
		head := toned(strong, "Linked to "+home)
		since := ""
		if s.Since != nil {
			since = " for " + shortSpan(o.at.Sub(*s.Since))
		}
		if s.Connection == management.ConnectionOnline {
			head = head.say(good, "  online"+since)
		} else {
			head = head.say(warn, "  "+s.Connection+since)
		}
		out = append(append(out, head.wrap(width)...), nil)
		var todo []problem
		if s.Connection != management.ConnectionOnline {
			todo = append(todo, problem{tone: warn, title: home + " does not answer", why: cmpOr(sentence(s.LastError), "pluxy keeps trying.") + " If it has a new address, link to that one.", fix: []string{"link", "<address>"}})
		}
		if len(s.Providers) > 0 {
			var titles []string
			for _, p := range s.Providers {
				titles = append(titles, cmpOr(p.Title, providerTitle(p.ID)))
			}
			todo = append(todo, problem{tone: warn, title: "This computer does not run " + joinNames(titles), why: "It cannot use those accounts of " + home + " until it does.", fix: []string{"link", "providers"}, about: "installs what is missing"})
		}
		for _, a := range s.AccountsHere {
			if a.NotMoved != "" {
				todo = append(todo, problem{tone: warn, title: cmpOr(a.Name, a.ID) + " did not move to " + home, why: sentence(a.NotMoved)})
			}
		}
		if len(todo) > 0 {
			out = append(append(out, problemLines(todo, width)...), nil)
		}
		var only []string
		for _, a := range s.AccountsHere {
			if a.OnlyHere {
				only = append(only, cmpOr(a.Name, a.ID))
			}
		}
		facts := [][2]string{{"Home", s.Home.Address}, {"This computer", s.Name}, {"Stays here", joinNames(only)}}
		facts = append(facts, linkHealthFacts(s, func(t time.Time) string { return clock(t, o.at) })...)
		if s.LinkedAt != nil {
			facts = append(facts, [2]string{"Linked", clock(*s.LinkedAt, o.at)})
		}
		out = append(out, factLines(facts, width)...)
		if len(s.Addresses) > 1 {
			var rows [][]line
			for _, a := range s.Addresses {
				state := toned(quiet, a.Error)
				if a.InUse {
					state = toned(good, "in use")
				}
				kind := ""
				if a.Kind != "" {
					kind = addressKindName(a.Kind)
				}
				rows = append(rows, []line{text("  " + a.URL), toned(quiet, kind), state})
			}
			out = append(append(out, nil), fitGrid([]column{{head: "Its addresses", min: 20}, {drop: 1}, {min: 14, wraps: true}}, rows, width)...)
		}
		if s.Connection == management.ConnectionOffline && s.SwitchWithCode && s.SwitchRevision != "" {
			out = append(out, nil)
			out = append(out, hint("If another computer took over: ", "pluxy link switch -").wrap(width)...)
		}
		return append(append(out, nil), hint("", "pluxy accounts", "pluxy unlink"))
	case management.LinkWaiting:
		out = append(out, problemLines([]problem{{tone: warn, title: "Waiting for " + home + " to approve this computer", why: "On " + home + ", approve it when it shows the words " + s.Match + ".", fix: []string{"device", "approve", s.Match}, about: "run this on " + home}}, width)...)
		if s.ExpiresAt != nil {
			say(quiet, "  It can be approved until "+clock(*s.ExpiresAt, o.at)+".")
		}
		return append(append(out, nil), hint("Stop waiting: ", "pluxy unlink"))
	}
	if a := s.Attempt; a != nil && a.EndedAt == nil {
		say(plainTone, "Linking since "+clock(a.StartedAt, o.at)+": the home has not answered yet.")
		return append(out, hint("Look again: ", "pluxy link status"))
	}
	if a := s.Attempt; a != nil {
		out = append(append(out, problemLines([]problem{{tone: bad, title: "Linking failed at " + clock(*a.EndedAt, o.at), why: sentence(a.Error)}}, width)...), nil)
	}
	say(plainTone, "This computer is not linked to a home: it uses only its own accounts.")
	if e := s.Ended; e != nil {
		if e.Home != nil {
			home = cmpOr(e.Home.Name, home)
		}
		when := clock(e.At, o.at)
		switch e.Why {
		case management.EndedUnlinkedByHome:
			if e.MovedTo != "" {
				say(quiet, "Your home moved from "+home+" to "+e.MovedTo+", "+when+".")
				out = append(out, nil)
				say(plainTone, "Run pluxy device add on "+e.MovedTo+".")
				say(plainTone, "On this computer, run the pluxy link command it prints.")
				return out
			}
			say(quiet, home+" unlinked it, "+when+".")
			out = append(out, nil)
			for _, step := range afterHomeUnlink() {
				say(plainTone, step)
			}
			return out
		case management.EndedUnlinked:
			say(quiet, "It was unlinked from "+home+" here, "+when+".")
		case management.EndedDeclined:
			say(quiet, home+" declined it, "+when+".")
		default:
			say(quiet, "Linking to "+home+" ended, "+when+": "+e.Message)
		}
	}
	return append(append(out, nil), hint("Use another computer's accounts here: ", "pluxy link <code>").cut(width), hint("Let other computers use these: ", "pluxy device add").cut(width))
}

func networkWords(m management.NetworkMethod) (tone, string) {
	if m.Share != nil {
		switch m.Share.State {
		case management.ShareOn:
			return good, "shares this pluxy"
		case management.ShareTrouble:
			return bad, "sharing does not work now"
		}
	}
	switch m.State {
	case management.LocalReachable:
		return good, "open to other computers"
	case management.LocalLoopback:
		return quiet, "only this computer"
	case management.TailscaleNotInstalled:
		return quiet, "not installed"
	case management.TailscaleRunning:
		return plainTone, "running, does not share this pluxy"
	}
	return warn, strings.ReplaceAll(m.State, "_", " ")
}

func adviceLines(t tone, p management.NetworkProblem, width int) []line {
	out := problemLines([]problem{{tone: t, title: sentence(p.Message)}}, width-2)
	if p.Fix != "" {
		for i, l := range toned(quiet, sentence(p.Fix)).wrap(width - 6) {
			lead := "    "
			if i == 0 {
				lead = "  → "
			}
			out = append(out, append(toned(quiet, lead), l...))
		}
	}
	for i := range out {
		out[i] = append(text("  "), out[i]...)
	}
	return out
}

func networkLines(s management.NetworkStatus, width int) []line {
	var out []line
	for i, m := range s.Methods {
		if i > 0 {
			out = append(out, nil)
		}
		t, state := networkWords(m)
		out = append(out, toned(strong, m.Label).say(t, "  "+state).cut(width))
		for _, a := range m.Addresses {
			out = append(out, text("  ").say(accent, a.URL).cut(width))
		}
		if m.Share != nil && m.Share.State != management.ShareOff && m.Share.URL != "" {
			out = append(out, text("  ").say(accent, m.Share.URL).cut(width))
			if m.Share.Problem != nil {
				out = append(out, adviceLines(bad, *m.Share.Problem, width)...)
			}
		}
		if m.Problem != nil && m.State != management.TailscaleNotInstalled {
			out = append(out, adviceLines(warn, *m.Problem, width)...)
		}
		for _, n := range m.Notes {
			out = append(out, adviceLines(warn, n, width)...)
		}
		if m.ID == management.NetworkTailscale && m.State == management.TailscaleRunning && (m.Share == nil || m.Share.State == management.ShareOff) {
			out = append(out, hint("  Reach it from your tailnet: ", "pluxy network share tailscale").wrap(width)...)
		}
		if m.ID == management.NetworkTailscale {
			var d management.TailscaleDetail
			if json.Unmarshal(m.Detail, &d) == nil && len(d.Serve) > 0 {
				var rows [][]line
				for _, r := range d.Serve {
					rows = append(rows, []line{text("  " + r.Scheme + " " + itoa(r.Port) + " " + r.Path), text(r.Target)})
				}
				out = append(append(out, nil), fitGrid([]column{{head: "  Tailscale serves", min: 16}, {head: "To", min: 16}}, rows, width)...)
			}
		}
		if len(m.Peers) > 0 {
			var rows [][]line
			for _, p := range m.Peers {
				now := toned(good, "online")
				if !p.Online {
					now = toned(quiet, "offline")
				}
				rows = append(rows, []line{text("  " + p.Name), now, toned(quiet, osName(p.OS)), toned(quiet, strings.Join(p.Addresses, ", "))})
			}
			out = append(append(out, nil), fitGrid([]column{{head: "  Computers it sees", min: 16}, {}, {drop: 1}, {drop: 2, min: 16}}, rows, width)...)
		}
	}
	return out
}

func (o *overview) pinLines(pins []management.SessionPin, width int) []line {
	if len(pins) == 0 {
		return append(toned(plainTone, "No session is pinned: each request goes to the account whose turn it is.").wrap(width), hint("Keep one on an account: ", "pluxy session pin <session> <account>").wrap(width)...)
	}
	var rows [][]line
	for _, p := range pins {
		rows = append(rows, []line{text(p.Session), text(o.accountNames([]string{p.ID})), toned(quiet, "until "+clock(p.Expires, o.at)+" if it is quiet")})
	}
	out := append(fitGrid([]column{{head: "Session", min: 16}, {head: "Stays on", min: 12}, {head: "Pinned", drop: 1}}, rows, width), nil)
	return append(out, hint("Let one go: ", "pluxy session unpin <session>").cut(width))
}

func (o *overview) outageLines(r management.OutagesReply, width int) []line {
	if len(r.Outages) == 0 {
		return []line{toned(good, "✓ ").say(plainTone, "Every provider answers.")}
	}
	var list []problem
	for _, p := range r.Outages {
		name := providerTitle(p.Provider)
		why := countOf(p.FailedRequests, "request", "requests") + " failed. pluxy tries it again at " + clock(p.NextTry, o.at) + "."
		it := problem{tone: bad, title: name + " has been failing since " + clock(p.Since, o.at), why: why}
		switch {
		case p.StandIn != "":
			it.why += " " + p.StandIn + " answers for it until then."
			it.fix, it.about = []string{"outage", "end", p.Provider}, "sends requests to "+name+" again now"
		case len(p.StandIns) > 0:
			it.fix, it.about = []string{"outage", "stand-in", p.Provider, p.StandIns[0].Model}, "lets another model answer until it recovers"
			if p.StandIns[0].CostsPerUse {
				it.about += "; that costs money per request"
			}
		}
		list = append(list, it)
	}
	return problemLines(list, width)
}

func strategyLines(r management.StrategiesReply, width int) []line {
	var rows [][]line
	for _, s := range r.Strategies {
		mark := text("  ")
		if s.ID == r.InUse {
			mark = toned(good, "● ")
		}
		rows = append(rows, []line{mark.say(strong, s.Title), toned(accent, s.ID), toned(quiet, s.Summary)})
	}
	out := append(fitGrid([]column{{head: "How requests are shared", min: 16}, {head: "Its name"}, {min: 24, wraps: true}}, rows, width), nil)
	if r.InUse != r.Selected {
		out = append(append(out, problemLines([]problem{{tone: warn, title: r.Selected + " is not installed or is turned off", why: "Requests are shared with " + r.InUse + " until it is back."}}, width)...), nil)
	}
	return append(out, hint("Use another: ", "pluxy settings set routing.strategy=<name>").cut(width))
}

func (o *overview) chainLines(chains []management.Chain, width int) []line {
	if len(chains) == 0 {
		out := toned(plainTone, "No chains. A chain is a name that tries one model after another, so work goes on when the first has nothing left.").wrap(width)
		return append(append(out, nil), hint("Make one: ", "pluxy chain set <name> <model> <model>").cut(width))
	}
	var out []line
	for _, c := range chains {
		out = append(out, toned(strong, c.Name).cut(width))
		var rows [][]line
		for i, s := range c.Steps {
			var limits []string
			if s.Provider != "" {
				limits = append(limits, "from "+providerTitle(s.Provider))
			}
			if len(s.Accounts) > 0 {
				limits = append(limits, "with "+o.accountNames(s.Accounts))
			}
			if s.Kind != "" {
				limits = append(limits, accountview.Access(s.Kind)+" only")
			}
			rows = append(rows, []line{toned(quiet, "  "+itoa(i+1)), text(s.Model), toned(quiet, strings.Join(limits, ", "))})
		}
		out = append(append(out, fitGrid([]column{{}, {min: 16}, {min: 14, wraps: true}}, rows, width)...), nil)
	}
	return append(out, hint("See who would answer: ", "pluxy route <name>").cut(width))
}

func otherKeyLines(keys []management.ClientKey, none, group string, width int) []line {
	if len(keys) == 0 {
		return append(append(toned(plainTone, none).wrap(width), nil), hint("Make one: ", group+" add --label <name>").cut(width))
	}
	var rows [][]line
	for _, k := range keys {
		can := "only reads"
		if k.AllowPause {
			can = "reads, and can pause accounts"
		}
		rows = append(rows, []line{text(cmpOr(k.Label, "no name")), toned(quiet, k.Masked), text(can), toned(quiet, k.ID)})
	}
	out := append(fitGrid([]column{{head: "Key", min: 12}, {head: "Value", drop: 1}, {head: "Can", min: 10}, {head: "ID", drop: 2}}, rows, width), nil)
	return append(out, hint("The whole key: ", group+" show <name>").cut(width))
}
