package main

import (
	"cmp"
	"slices"
	"strconv"
	"time"

	"github.com/stdotwork/pluxy/internal/accountview"
	"github.com/stdotwork/pluxy/internal/route"
)

func routeAccount(name, id, provider string) line {
	return line{swatch(slotOf("provider", provider), "● "), {text: cmp.Or(name, id)}}
}

func drawRouteOrder(x *invocation, order []route.PlanStep, strategy string, chain bool) {
	now := time.Now()
	sameModel := !slices.ContainsFunc(order, func(s route.PlanStep) bool { return routeModel(s) != x.args[0] })
	step := ""
	if chain {
		step = "Step"
	}
	rows := make([][]line, 0, len(order))
	for i, s := range order {
		row := []line{toned(accent, strconv.Itoa(i+1)), nil, routeAccount(s.Name, s.ID, s.Provider), text(pickText(order, s, strategy)), nil, nil, nil}
		if i == 0 {
			row[2][1].tone = strong
		}
		if chain {
			row[1] = text(strconv.Itoa(s.Step))
		}
		if q := s.Quota; q != nil {
			row[4] = meter(accountview.WholeLeft(q.LeftPercent), 8).with(span{text: " " + routeQuota(q)})
			if q.ResetsAt != nil && q.ResetsAt.After(now) {
				row[4] = row[4].say(quiet, ", resets in "+shortSpan(q.ResetsAt.Sub(now)))
			}
		}
		if !sameModel {
			row[5] = toned(quiet, routeModel(s))
		}
		if s.Check || s.Extension != nil {
			row[6] = toned(warn, routeNote(s))
		}
		rows = append(rows, row)
	}
	x.grid([]column{{head: "Try", right: true}, {head: step}, {head: "Account", min: 12}, {head: "Why", min: 10}, {head: "Left", drop: 1}, {head: "Model", min: 14, drop: 2}, {head: "Note", min: 14, wraps: true}}, rows)
}

func drawRouteLeftOut(x *invocation, left []route.PlanLeftOut, chain bool) {
	now := time.Now()
	var rows [][]line
	notNamed := 0
	for _, l := range left {
		if l.Reason == route.MissNotOffered {
			continue
		}
		if l.Reason == route.LeftNotPinned {
			notNamed++
			continue
		}
		reason := leftOutWord(l)
		detail := ""
		switch {
		case l.Until != nil && l.Until.After(now):
			detail = "back " + clock(*l.Until, now) + ", in " + shortSpan(l.Until.Sub(now))
		case l.Why != reason:
			detail = l.Why
		}
		step := ""
		if chain {
			step = strconv.Itoa(l.Step)
		}
		tones := map[string]tone{route.HealthBanned: bad, route.HealthNeedsLogin: bad, route.HealthExhausted: warn, route.HealthCooling: warn}
		rows = append(rows, []line{text(step), routeAccount(l.Name, l.ID, l.Provider), toned(tones[cmp.Or(l.Reason, l.State)], reason), toned(quiet, detail)})
	}
	if notNamed > 0 {
		x.printf("\n%s left out, because the request names another\n", countOf(notNamed, "account is", "accounts are"))
	}
	if len(rows) == 0 {
		return
	}
	step := ""
	if chain {
		step = "Step"
	}
	x.printf("\n")
	x.grid([]column{{head: step}, {head: "Left out", min: 12}, {head: "Because", min: 12}, {min: 24, wraps: true}}, rows)
	x.printf("\n")
}

func (x *invocation) said(names map[string]string, id string) string {
	if x.screen().drawn() {
		return cmp.Or(names[id], id)
	}
	return id
}
