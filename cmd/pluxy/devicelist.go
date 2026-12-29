package main

import (
	"fmt"

	"github.com/stdotwork/pluxy/management"
)

func reportTiming(d management.Device) string {
	switch {
	case d.Status == nil:
		return "no report"
	case !d.Online:
		return "before disconnect"
	case d.Status.Current != nil:
		if !*d.Status.Current {
			return "before reconnect"
		}
		return ""
	case d.Since == nil || d.Since.IsZero() || d.Status.ReportedAt.IsZero():
		return "timing unknown"
	case d.Status.ReportedAt.Before(*d.Since):
		return "before reconnect"
	}
	return ""
}

func reportedRouting(d management.Device) (summary, detail string) {
	if reportTiming(d) != "" {
		return "", ""
	}
	switch d.Status.RoutingState {
	case management.RoutingFailed:
		summary, detail = "routing failed", "Home routing failed to apply."
	case management.RoutingRejected:
		summary, detail = "routing rejected", "The computer rejected home routing."
	case management.RoutingIncompatible:
		summary, detail = "routing mismatch", "Home routing used an unsupported format. Compare pluxy versions."
	case management.RoutingApplied:
		return "", "Home routing reported as applied."
	case management.RoutingApplying:
		return "", "The computer was applying home routing."
	default:
		return "", ""
	}
	return summary, detail + " Run pluxy link status on that computer."
}

func packageProblem(p management.DevicePackage) bool {
	return p.Error != "" || p.State == "crashed" || p.State == "quarantined" || p.State == "failed"
}

func deviceReport(d management.Device) line {
	if when := reportTiming(d); when != "" {
		return toned(quiet, when)
	}
	if summary, _ := reportedRouting(d); summary != "" {
		return toned(warn, summary)
	}
	s := d.Status
	issues := 0
	for _, a := range s.Accounts {
		if a.Disabled {
			continue
		}
		switch a.State {
		case management.HealthOK, "ready", management.HealthCooling, management.HealthExhausted:
		default:
			issues++
		}
	}
	for _, p := range s.Packages {
		if packageProblem(p) {
			issues++
		}
	}
	for _, tool := range s.Tools {
		if tool.State == management.ClientStateNeedsUpdate {
			issues++
		}
	}
	if issues != 0 {
		return toned(warn, plural(int64(issues), "issue"))
	}
	total := len(s.Accounts) + s.MoreAccounts
	if total == 0 {
		return toned(warn, "no accounts")
	}
	return text(plural(int64(total), "account"))
}

func (o *overview) homeAccess(d management.Device) string {
	if d.LimitedTo == nil {
		return "all"
	}
	if len(*d.LimitedTo) == 0 {
		return "none"
	}
	return "only " + o.accountNames(*d.LimitedTo)
}

func deviceName(d management.Device, width int) line {
	if width < 48 {
		return text(d.Name)
	}
	return line{swatch(slotOf("computer", d.ID), "● "), {text: d.Name}}
}

func (o *overview) deviceConnection(d management.Device, width int) line {
	if d.Online {
		return toned(good, "online")
	}
	state := toned(quiet, "offline")
	if d.LastSeen != nil && width >= 48 {
		state = state.say(quiet, " "+shortSpan(o.at.Sub(*d.LastSeen)))
	}
	return state
}

func (o *overview) deviceLines(r management.DevicesReply, width int) []line {
	var out []line
	for _, q := range r.Requests {
		out = append(out, problemLines([]problem{linkProblem(q)}, width)...)
		out = append(out, nil)
	}
	if hint := approvalGroupHint(r); hint != "" {
		out = append(out, text(hint).wrap(width)...)
		out = append(out, nil)
	}
	if len(r.Devices) == 0 {
		out = append(out, toned(plainTone, "No other computer is linked to this pluxy. A linked computer uses the accounts here.").wrap(width)...)
	} else {
		cols := []column{
			{head: "Computer", min: 12}, {head: "Now", min: 14}, {head: "Last report"},
			{head: "Home access", min: 13, wraps: true, drop: 1}, {head: "Today", right: true, drop: 2},
			{head: "System", drop: 3}, {head: "pluxy", drop: 4}, {head: "Address", drop: 5},
		}
		var rows [][]line
		var notes []problem
		for _, d := range r.Devices {
			now := o.deviceConnection(d, width)
			today := ""
			if d.Requests != nil {
				today = countOf(int(d.Requests.Today), "request", "requests")
			}
			rows = append(rows, []line{deviceName(d, width), now, deviceReport(d), text(o.homeAccess(d)), text(today), toned(quiet, osName(d.OS)), toned(quiet, d.Version), toned(quiet, d.Address)})
			if len(d.MissingProviders) > 0 {
				var titles []string
				for _, p := range d.MissingProviders {
					titles = append(titles, providerTitle(p))
				}
				notes = append(notes, problem{tone: warn, title: d.Name + " does not run " + joinNames(titles), why: "It cannot use those accounts until it does.", fix: []string{"device", "providers", d.Name}, about: "installs what is missing"})
			}
			if d.HeldBack != nil {
				notes = append(notes, problem{tone: warn, title: d.Name + " has a pluxy too old for limits", why: "It does not get " + heldBackText(*d.HeldBack) + ". Update pluxy on it."})
			}
		}
		out = append(out, fitGrid(cols, rows, width)...)
		if len(notes) > 0 {
			out = append(append(out, nil), problemLines(notes, width)...)
		}
	}
	var stays [][]line
	for _, a := range r.Accounts {
		if !a.Lent {
			stays = append(stays, []line{text(o.accountNames([]string{a.ID})), toned(quiet, a.Why)})
		}
	}
	if len(stays) > 0 && len(r.Devices) > 0 {
		out = append(append(out, nil), fitGrid([]column{{head: "Stays on this computer", min: 14}, {head: "Because", min: 20, wraps: true}}, stays, width)...)
	}
	for _, c := range r.Codes {
		out = append(append(out, nil), text(fmt.Sprintf("A join code links computers until %s: %d of %d joined.", clock(c.ExpiresAt, o.at), c.Joined, c.Computers)).
			say(quiet, " End it: ").say(accent, "pluxy device code revoke "+c.ID).wrap(width)...)
	}
	return append(append(out, nil), hint("Link another: ", "pluxy device add").say(quiet, "   One computer: ").say(accent, "pluxy device show <name>").wrap(width)...)
}

func approvalAccounts(q management.LinkRequest) string {
	if q.DeviceLimit == nil {
		return "keeps the home’s default account choice"
	}
	return accountAccess(q.LimitedTo)
}

func approvalEffect(q management.LinkRequest) string {
	effect := q.Name + " " + approvalAccounts(q) + "."
	if q.Replaces != "" {
		return "Approval unlinks " + q.Replaces + ". " + effect
	}
	return effect
}

func linkProblem(q management.LinkRequest) problem {
	return problem{tone: warn, title: q.Name + " asks to link to this pluxy", why: "Approve it only if it shows the words " + q.Match + ". " + approvalEffect(q),
		fix: []string{"device", "approve", q.Match}, ask: "Does " + q.Name + " show " + q.Match + " now?"}
}
